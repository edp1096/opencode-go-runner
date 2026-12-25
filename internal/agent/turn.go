package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"opencode-go-runner/internal/workspace"
	"strings"
)

type toolCall = workspace.Call

type agentReply struct {
	Message json.RawMessage
	Calls   []toolCall
	Text    string
	Tokens  int
}

func (r Runner) agentTurn(ctx context.Context, j Job, hist []json.RawMessage, remaining int) (agentReply, error) {
	var zero agentReply
	if remaining <= 0 {
		return zero, fmt.Errorf("token budget exhausted")
	}
	if hist == nil {
		hist = []json.RawMessage{}
	}

	reqBody := struct {
		Model     string            `json:"model"`
		Messages  []json.RawMessage `json:"messages"`
		Stream    bool              `json:"stream"`
		Tools     []any             `json:"tools,omitempty"`
		MaxTokens int               `json:"max_tokens"`
	}{
		Model:     j.Model,
		Messages:  hist,
		Stream:    false,
		Tools:     agentTools(j),
		MaxTokens: min(remaining, 8192),
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return zero, err
	}

	resp, err := r.PostChat(ctx, j.Job, body)
	if err != nil {
		return zero, err
	}
	if resp == nil || resp.Body == nil {
		return zero, fmt.Errorf("empty agent response")
	}
	defer resp.Body.Close()

	const maxResponse = 16 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return zero, err
	}
	if len(data) > maxResponse {
		return zero, fmt.Errorf("agent response exceeds %d bytes", maxResponse)
	}

	var decoded struct {
		Choices []struct {
			Message      json.RawMessage `json:"message"`
			FinishReason string          `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return zero, err
	}
	if len(decoded.Choices) == 0 {
		return zero, fmt.Errorf("no choices returned")
	}

	choice := decoded.Choices[0]
	switch choice.FinishReason {
	case "", "stop", "tool_calls":
	default:
		return zero, fmt.Errorf("incomplete response (%s)", choice.FinishReason)
	}

	message := bytes.TrimSpace(choice.Message)
	if len(message) == 0 || bytes.Equal(message, []byte("null")) {
		return zero, fmt.Errorf("empty response message")
	}

	var assistant struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		ToolCalls []toolCall      `json:"tool_calls"`
	}
	if err := json.Unmarshal(message, &assistant); err != nil {
		return zero, err
	}
	if assistant.Role != "assistant" {
		return zero, fmt.Errorf("invalid assistant role %q", assistant.Role)
	}

	text, err := agentTurnAssistantText(assistant.Content)
	if err != nil {
		return zero, err
	}

	calls := assistant.ToolCalls
	seen := make(map[string]struct{}, len(calls))
	for i := range calls {
		if calls[i].ID == "" {
			return zero, fmt.Errorf("tool call %d: missing id", i+1)
		}
		if _, ok := seen[calls[i].ID]; ok {
			return zero, fmt.Errorf("duplicate tool call id %q", calls[i].ID)
		}
		seen[calls[i].ID] = struct{}{}
		if calls[i].Type != "" && calls[i].Type != "function" {
			return zero, fmt.Errorf("tool call %d: unsupported type %q", i+1, calls[i].Type)
		}
		if strings.TrimSpace(calls[i].Function.Name) == "" {
			return zero, fmt.Errorf("tool call %d: missing function name", i+1)
		}
	}

	if choice.FinishReason == "tool_calls" && len(calls) == 0 {
		return zero, fmt.Errorf("finish reason tool_calls without tool calls")
	}
	if strings.TrimSpace(text) == "" && len(calls) == 0 {
		return zero, fmt.Errorf("empty response")
	}

	tokens := decoded.Usage.TotalTokens
	if tokens <= 0 {
		tokens = (len(body) + len(choice.Message) + 2) / 3
		if tokens < 1 {
			tokens = 1
		}
	}
	return agentReply{
		Message: append(json.RawMessage(nil), choice.Message...),
		Calls:   calls,
		Text:    text,
		Tokens:  tokens,
	}, nil
}

func agentTurnAssistantText(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", fmt.Errorf("invalid assistant content: %w", err)
		}
		return s, nil
	case '[':
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(trimmed, &parts); err != nil {
			return "", fmt.Errorf("invalid assistant content: %w", err)
		}
		var b strings.Builder
		for _, part := range parts {
			if part.Type == "" || part.Type == "text" || part.Type == "output_text" {
				b.WriteString(part.Text)
			}
		}
		return b.String(), nil
	default:
		return "", fmt.Errorf("invalid assistant content")
	}
}
