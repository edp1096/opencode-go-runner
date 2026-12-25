package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"opencode-go-runner/internal/recovery"
)

func (r Runner) complete(ctx context.Context, j Job) (string, error) {
	messages := j.Messages
	var partial, carry string
	used := 0
	for step := 1; ; step++ {
		if step > 1 && (step > r.MaxSteps || used >= r.MaxTokens) {
			return "", errors.New("continuation budget exhausted")
		}
		if step > 1 {
			r.Progress.Emit(j.ID, "retrying")
		}
		if step > 1 {
			base := j.Messages[:len(j.Messages):len(j.Messages)]
			if carry != "" {
				messages = append(base, Message{Role: "assistant", Content: carry}, Message{Role: "user", Content: recovery.ContinuePrompt})
			} else {
				messages = append(base, Message{Role: "user", Content: recovery.RetryPrompt})
			}
		}
		body, err := json.Marshal(map[string]any{"model": j.Model, "messages": messages, "stream": false})
		if err != nil {
			return "", errors.New("invalid request")
		}
		r.Progress.Emit(j.ID, "model")
		resp, err := r.PostChat(ctx, j, body)
		if err != nil {
			if errors.Is(err, ErrContextLimit) && utf8.RuneCountInString(carry) > 1 {
				runes := []rune(carry)
				carry = string(runes[len(runes)/2:])
				continue
			}
			return "", err
		}
		var reply struct {
			Choices []struct {
				Message struct {
					Content      string            `json:"content"`
					ToolCalls    []json.RawMessage `json:"tool_calls"`
					FunctionCall json.RawMessage   `json:"function_call"`
				} `json:"message"`
				Finish string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				Total int `json:"total_tokens"`
			} `json:"usage"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&reply)
		resp.Body.Close()
		if err != nil {
			return "", err
		}
		if len(reply.Choices) == 0 {
			return "", errors.New("no choices returned")
		}
		choice := reply.Choices[0]
		if len(choice.Message.ToolCalls) > 0 {
			return "", errors.New("tool calls not supported")
		}
		if fc := strings.TrimSpace(string(choice.Message.FunctionCall)); fc != "" && fc != "null" {
			return "", errors.New("tool calls not supported")
		}
		content := choice.Message.Content
		used = recovery.Add(used, recovery.Usage(reply.Usage.Total, len(body), len(content)))
		if step > 1 && used > r.MaxTokens {
			return "", errors.New("continuation token limit reached")
		}
		switch choice.Finish {
		case "stop", "":
			if strings.TrimSpace(content) == "" {
				return "", errors.New("empty response")
			}
			return recovery.Join(partial, content), nil
		case "length":
			partial = recovery.Join(partial, content)
			carry = partial
		default:
			return "", fmt.Errorf("incomplete response (%s)", choice.Finish)
		}
	}
}
