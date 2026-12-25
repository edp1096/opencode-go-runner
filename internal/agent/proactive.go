package agent

import (
	"encoding/json"
	"strings"
)

func compactBefore(st *agentState, initial, high int) bool {
	if st == nil || high <= 0 || len(st.History) == 0 {
		return false
	}
	if initial < 0 {
		initial = 0
	}
	if initial > len(st.History) {
		initial = len(st.History)
	}

	total := 0
	for _, raw := range st.History {
		total += len(raw)
	}
	if total <= high {
		return false
	}

	target := high / 2
	marker := compactToolResultMarker

	latestStart := -1
	for i := len(st.History) - 1; i >= 0; i-- {
		fields, role, _, ok := compactMessage(st.History[i])
		if !ok || role != "assistant" {
			continue
		}
		if hasToolCalls(fields) {
			latestStart = i
			break
		}
	}
	if latestStart == -1 {
		return false
	}

	encodedMarker, err := json.Marshal(marker)
	if err != nil {
		return false
	}

	changed := false
	for i := initial; i < len(st.History); i++ {
		if total <= target {
			break
		}
		if i >= latestStart {
			break
		}

		raw := st.History[i]
		fields, role, content, ok := compactMessage(raw)
		if !ok || role != "tool" || len(content) <= len(marker) {
			continue
		}
		if strings.HasPrefix(content, "error:") || strings.Contains(content, "\nerror:") {
			continue
		}

		fields["content"] = encodedMarker

		next, err := json.Marshal(fields)
		if err != nil || len(next) >= len(raw) {
			continue
		}

		st.History[i] = json.RawMessage(next)
		total -= len(raw) - len(next)
		changed = true
	}

	return changed
}
