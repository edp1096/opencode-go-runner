package agent

import (
	"encoding/json"
	"testing"
)

func TestCompactHistoryKeepsPartialAndShrinksAssistant(t *testing.T) {
	system := json.RawMessage(`{"role":"system","content":"system"}`)
	user := json.RawMessage(`{"role":"user","content":"user"}`)
	assistant := json.RawMessage(`{"role":"assistant","content":"한글응답"}`)
	st := &agentState{Partial: "한글응답", History: []json.RawMessage{system, user, assistant}}

	if !compactHistory(st, 2) {
		t.Fatal("compactHistory returned false")
	}
	if string(st.History[0]) != string(system) || string(st.History[1]) != string(user) {
		t.Fatal("initial messages changed")
	}
	if st.Partial != "한글응답" {
		t.Fatalf("Partial = %q, want %q", st.Partial, "한글응답")
	}
	var got struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(st.History[2], &got); err != nil {
		t.Fatal(err)
	}
	if got.Content != "응답" {
		t.Fatalf("assistant content = %q, want %q", got.Content, "응답")
	}
}
