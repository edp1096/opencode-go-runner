package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompactBefore(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	big := strings.Repeat("x", 2048)
	history := []json.RawMessage{
		raw(`{"role":"user","content":"initial user"}`),
		raw(`{"role":"assistant","tool_calls":[{"id":"old1","type":"function","function":{"name":"read","arguments":"{}"}}]}`),
		raw(`{"role":"tool","tool_call_id":"old1","content":"` + big + `"}`),
		raw(`{"role":"assistant","tool_calls":[{"id":"new1","type":"function","function":{"name":"read","arguments":"{}"}}]}`),
		raw(`{"role":"tool","tool_call_id":"new1","content":"recent result"}`),
	}
	clone := func(in []json.RawMessage) []json.RawMessage {
		out := make([]json.RawMessage, len(in))
		for i := range in {
			out[i] = append(json.RawMessage(nil), in[i]...)
		}
		return out
	}
	original := clone(history)
	for _, high := range []int{0, 1 << 20} {
		st := &agentState{History: clone(history)}
		if compactBefore(st, 1, high) {
			t.Fatalf("compacted with high=%d", high)
		}
		if string(st.History[2]) != string(original[2]) {
			t.Fatalf("mutated with high=%d", high)
		}
	}
	st := &agentState{History: clone(history)}
	if !compactBefore(st, 1, 512) {
		t.Fatal("did not compact")
	}
	if len(st.History) != len(original) {
		t.Fatalf("history length = %d, want %d", len(st.History), len(original))
	}
	if string(st.History[0]) != string(original[0]) {
		t.Fatal("initial user changed")
	}
	if string(st.History[3]) != string(original[3]) || string(st.History[4]) != string(original[4]) {
		t.Fatal("latest turn changed")
	}
	if len(st.History[2]) >= len(original[2]) {
		t.Fatalf("old tool result did not shrink: %d >= %d", len(st.History[2]), len(original[2]))
	}
	if !strings.Contains(string(st.History[2]), `"old1"`) || !strings.Contains(string(st.History[4]), `"new1"`) {
		t.Fatal("tool call IDs lost")
	}
}
