package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"opencode-go-runner/internal/recovery"
	"opencode-go-runner/internal/workspace"
	"strings"
)

type toolCall = workspace.Call

type agentReply struct {
	Message        json.RawMessage
	Calls          []toolCall
	Text           string
	Tokens         int
	Truncated      bool
	TruncatedTools bool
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
		Model    string            `json:"model"`
		Messages []json.RawMessage `json:"messages"`
		Stream   bool              `json:"stream"`
		Tools    []any             `json:"tools,omitempty"`
	}{
		Model:    j.Model,
		Messages: hist,
		Stream:   false,
		Tools:    agentTools(j),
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
		tokens := recovery.Usage(decoded.Usage.TotalTokens, len(body), len(data))
		return agentReply{Tokens: tokens}, fmt.Errorf("no choices returned")
	}

	choice := decoded.Choices[0]
	tokens := recovery.Usage(decoded.Usage.TotalTokens, len(body), len(choice.Message))
	if choice.FinishReason == "length" {
		text, tools := agentTurnLength(choice.Message)
		return agentReply{
			Truncated:      true,
			TruncatedTools: tools,
			Text:           text,
			Tokens:         tokens,
		}, nil
	}
	switch choice.FinishReason {
	case "", "stop", "tool_calls":
	default:
		return agentReply{Tokens: tokens}, fmt.Errorf("incomplete response (%s)", choice.FinishReason)
	}

	message := bytes.TrimSpace(choice.Message)
	if len(message) == 0 || bytes.Equal(message, []byte("null")) {
		return agentReply{Tokens: tokens}, fmt.Errorf("empty response message")
	}

	var assistant struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		ToolCalls []toolCall      `json:"tool_calls"`
	}
	if err := json.Unmarshal(message, &assistant); err != nil {
		return agentReply{Tokens: tokens}, err
	}
	if assistant.Role != "assistant" {
		return agentReply{Tokens: tokens}, fmt.Errorf("invalid assistant role %q", assistant.Role)
	}

	text, err := agentTurnAssistantText(assistant.Content)
	if err != nil {
		return agentReply{Tokens: tokens}, err
	}

	calls := assistant.ToolCalls
	seen := make(map[string]struct{}, len(calls))
	for i := range calls {
		if calls[i].ID == "" {
			return agentReply{Tokens: tokens}, fmt.Errorf("tool call %d: missing id", i+1)
		}
		if _, ok := seen[calls[i].ID]; ok {
			return agentReply{Tokens: tokens}, fmt.Errorf("duplicate tool call id %q", calls[i].ID)
		}
		seen[calls[i].ID] = struct{}{}
		if calls[i].Type != "" && calls[i].Type != "function" {
			return agentReply{Tokens: tokens}, fmt.Errorf("tool call %d: unsupported type %q", i+1, calls[i].Type)
		}
		if strings.TrimSpace(calls[i].Function.Name) == "" {
			return agentReply{Tokens: tokens}, fmt.Errorf("tool call %d: missing function name", i+1)
		}
	}

	if choice.FinishReason == "tool_calls" && len(calls) == 0 {
		return agentReply{Tokens: tokens}, fmt.Errorf("finish reason tool_calls without tool calls")
	}
	if strings.TrimSpace(text) == "" && len(calls) == 0 {
		return agentReply{Tokens: tokens}, fmt.Errorf("empty response")
	}

	return agentReply{
		Message: append(json.RawMessage(nil), choice.Message...),
		Calls:   calls,
		Text:    text,
		Tokens:  tokens,
	}, nil
}

func agentTurnLength(raw json.RawMessage) (string, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(raw), &fields); err != nil {
		return "", false
	}
	for _, key := range []string{"tool_calls", "toolCalls", "function_call", "functionCall"} {
		if agentTurnHasValue(fields[key]) {
			return "", true
		}
	}
	content := fields["content"]
	if agentTurnContentTool(content) {
		return "", true
	}
	text, err := agentTurnAssistantText(content)
	if err != nil {
		return "", false
	}
	return text, false
}

func agentTurnContentTool(raw json.RawMessage) bool {
	var parts []struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return false
	}
	for _, part := range parts {
		t := strings.ToLower(part.Type)
		if strings.Contains(t, "tool") || strings.Contains(t, "function") {
			return true
		}
	}
	return false
}

func agentTurnHasValue(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	if trimmed[0] == '[' {
		var items []json.RawMessage
		return json.Unmarshal(trimmed, &items) != nil || len(items) > 0
	}
	if trimmed[0] == '{' {
		var fields map[string]json.RawMessage
		return json.Unmarshal(trimmed, &fields) != nil || len(fields) > 0
	}
	return true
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
