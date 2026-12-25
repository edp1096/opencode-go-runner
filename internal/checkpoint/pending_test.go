package checkpoint

import (
	"encoding/json"
	"testing"
)

const pendingMessage = `{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"read","arguments":"{}"}},{"id":"b","type":"function","function":{"name":"write","arguments":"{}"}}]}`
const resultA = `{"role":"tool","tool_call_id":"a","content":"one"}`
const resultB = `{"role":"tool","tool_call_id":"b","content":"two"}`
const resultX = `{"role":"tool","tool_call_id":"x","content":"wrong"}`

func pendingState(results ...json.RawMessage) *State {
	return &State{Pending: &Pending{Message: json.RawMessage(pendingMessage), Results: results}}
}

func TestValidateStatePending(t *testing.T) {
	tests := []struct {
		name    string
		state   *State
		wantErr bool
	}{
		{"id mismatch", pendingState(json.RawMessage(resultX)), true},
		{"too many results", pendingState(json.RawMessage(resultA), json.RawMessage(resultB), json.RawMessage(resultB)), true},
		{"done", &State{Done: true, Pending: pendingState().Pending}, true},
		{"wrong in-flight", &State{Pending: &Pending{
			Message:  json.RawMessage(pendingMessage),
			Results:  []json.RawMessage{json.RawMessage(resultA)},
			InFlight: "c",
		}}, true},
		{"valid prefix", pendingState(json.RawMessage(resultA)), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateState(tt.state)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateState() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
