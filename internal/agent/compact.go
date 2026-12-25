package agent

import (
	"encoding/json"
	"strings"
)

const (
	compactToolResultMarker   = "[tool result omitted after context limit; re-read if needed]"
	compactContinuationMarker = "[earlier continuation omitted]"
)

func compactHistory(st *agentState, initial int) bool {
	if st == nil || len(st.History) == 0 {
		return false
	}
	if initial < 0 {
		initial = 0
	}
	if initial > len(st.History) {
		initial = len(st.History)
	}

	// Keep the newest generated plain assistant fragment when a continuation is streaming.
	keepAssistant := -1
	if st.Partial != "" {
		for i := len(st.History) - 1; i >= initial; i-- {
			fields, role, content, ok := compactMessage(st.History[i])
			if !ok || role != "assistant" || content == "" || hasToolCalls(fields) {
				continue
			}
			keepAssistant = i
			break
		}
	}

	changed := false
	for i := initial; i < len(st.History); i++ {
		raw := st.History[i]
		fields, role, content, ok := compactMessage(raw)
		if !ok || (role == "assistant" && hasToolCalls(fields)) {
			continue
		}

		replacement := ""
		switch {
		case role == "tool" && len(content) > len(compactToolResultMarker):
			replacement = compactToolResultMarker
		case role == "assistant" && st.Partial != "" && content != "":
			if i == keepAssistant {
				runes := []rune(content)
				if len(runes) > 1 {
					replacement = string(runes[len(runes)/2:])
				}
			} else if len(content) > len(compactContinuationMarker) {
				replacement = compactContinuationMarker
			}
		}
		if replacement == "" || replacement == content {
			continue
		}

		encoded, err := json.Marshal(replacement)
		if err != nil {
			continue
		}
		fields["content"] = encoded
		next, err := json.Marshal(fields)
		if err != nil || len(next) >= len(raw) {
			continue
		}
		st.History[i] = json.RawMessage(next)
		changed = true
	}
	return changed
}

func hasToolCalls(fields map[string]json.RawMessage) bool {
	raw, ok := fields["tool_calls"]
	if !ok {
		return false
	}
	value := strings.TrimSpace(string(raw))
	return value != "" && value != "null" && value != "[]"
}

func compactMessage(raw json.RawMessage) (map[string]json.RawMessage, string, string, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, "", "", false
	}
	var role string
	if err := json.Unmarshal(fields["role"], &role); err != nil {
		return nil, "", "", false
	}
	var content string
	if value, ok := fields["content"]; ok {
		_ = json.Unmarshal(value, &content)
	}
	return fields, role, content, true
}
