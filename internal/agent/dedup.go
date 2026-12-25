package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

func previousTool(history []json.RawMessage, call toolCall) (json.RawMessage, error) {
	if call.ID == "" {
		return nil, nil
	}

	type savedMessage struct {
		Role       string            `json:"role"`
		ToolCalls  []json.RawMessage `json:"tool_calls"`
		ToolCallID string            `json:"tool_call_id"`
	}

	callIndex := -1
	for i, raw := range history {
		var msg savedMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			return nil, fmt.Errorf("decode history message %d: %w", i, err)
		}
		if msg.Role != "" && msg.Role != "assistant" {
			continue
		}
		for j, rawCall := range msg.ToolCalls {
			var prev toolCall
			if err := json.Unmarshal(rawCall, &prev); err != nil {
				return nil, fmt.Errorf("decode history tool call %d/%d: %w", i, j, err)
			}
			if prev.ID != call.ID {
				continue
			}
			if prev.Function.Name != call.Function.Name ||
				!toolArgumentsEqual(prev.Function.Arguments, call.Function.Arguments) {
				return nil, fmt.Errorf("tool call %q conflicts with saved history", call.ID)
			}
			if callIndex < 0 {
				callIndex = i
			}
		}
	}
	if callIndex < 0 {
		return nil, nil
	}

	for i := callIndex + 1; i < len(history); i++ {
		var msg savedMessage
		if err := json.Unmarshal(history[i], &msg); err != nil {
			return nil, fmt.Errorf("decode history message %d: %w", i, err)
		}
		if msg.ToolCallID != call.ID {
			continue
		}
		if msg.Role != "" && msg.Role != "tool" {
			continue
		}
		return history[i], nil
	}

	return nil, fmt.Errorf("tool call %q has no saved tool result", call.ID)
}

func toolArgumentsEqual(a, b string) bool {
	na, oka := normalizeToolArguments(a)
	nb, okb := normalizeToolArguments(b)
	if oka && okb {
		return na == nb
	}
	return a == b
}

func normalizeToolArguments(s string) (string, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", false
	}

	normalized, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	return string(normalized), true
}
