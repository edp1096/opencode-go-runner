package agent

import (
	"encoding/json"
	"testing"
)

func newToolCall(id, name, args string) toolCall {
	var c toolCall
	c.ID = id
	c.Function.Name = name
	c.Function.Arguments = args
	return c
}

func TestPreviousTool(t *testing.T) {
	hist := []json.RawMessage{
		json.RawMessage(`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\",\"n\":1}"}}]}`),
		json.RawMessage(`{"role":"tool","tool_call_id":"call_1","content":"cached"}`),
	}

	got, err := previousTool(hist, newToolCall("call_1", "read", `{"n":1,"path":"a"}`))
	if err != nil || string(got) != string(hist[1]) {
		t.Fatalf("cached result = %q, %v; want %q", got, err, hist[1])
	}

	got, err = previousTool(hist, newToolCall("call_1", "read", `{"path":"b","n":1}`))
	if err == nil {
		t.Fatalf("conflict returned %q, nil; want error", got)
	}

	got, err = previousTool(nil, newToolCall("call_1", "read", `{}`))
	if err != nil || got != nil {
		t.Fatalf("missing history = %q, %v; want nil, nil", got, err)
	}

	got, err = previousTool(hist, newToolCall("call_2", "read", `{}`))
	if err != nil || got != nil {
		t.Fatalf("new id = %q, %v; want nil, nil", got, err)
	}
}
