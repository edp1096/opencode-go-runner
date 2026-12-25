package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/provider"
)

func agentTurnTestJob() Job {
	return Job{
		Job: provider.Job{
			Provider: config.OpenCode,
			ID:       "agent-turn-job",
			Model:    "test-model",
			Messages: []provider.Message{{Role: "user", Content: "start"}},
		},
		Read: []string{"a.txt"},
	}
}

func agentTurnTestRunner(t *testing.T, srv *httptest.Server) Runner {
	t.Helper()
	return Runner{
		Runner: provider.Runner{
			Dir:     t.TempDir(),
			Session: "unit-session",
			Profiles: map[string]config.Profile{
				config.OpenCode: {Key: "test-key", URL: srv.URL},
			},
			Client: srv.Client(),
		},
	}
}

func checkAgentTurnHeaders(t *testing.T, req *http.Request, providerName, session, jobID string) {
	t.Helper()
	if got := req.Header.Get("Authorization"); got != "Bearer test-key" {
		t.Errorf("Authorization = %q, want %q", got, "Bearer test-key")
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want %q", got, "application/json")
	}
	if got := req.Header.Get("User-Agent"); got != "opencode-go-runner/1.0" {
		t.Errorf("User-Agent = %q, want %q", got, "opencode-go-runner/1.0")
	}
	header := "x-opencode-session"
	if providerName == config.CommandCode {
		header = "CommandCode-Session-Id"
	}
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(session+"\x00"+jobID)))
	if got := req.Header.Get(header); got != want {
		t.Errorf("%s = %q, want %q", header, got, want)
	}
}

func checkAgentTurnNoTokenLimitFields(t *testing.T, body []byte) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Errorf("decode request fields: %v", err)
		return
	}
	for _, name := range []string{"max_tokens", "max_completion_tokens"} {
		if _, ok := fields[name]; ok {
			t.Errorf("request contains %s, want absent", name)
		}
	}
}

func TestAgentTurnPreservesRawMessageUsageAndHeaders(t *testing.T) {
	j := agentTurnTestJob()
	hist := []json.RawMessage{
		json.RawMessage(`{"role":"system","content":"be careful"}`),
		json.RawMessage(`{"role":"user","content":"read a.txt"}`),
	}
	const rawMessage = `{"role":"assistant","content":"checking file","reasoning_content":"hidden chain","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}`
	const responseBody = `{"id":"resp-1","choices":[{"index":0,"message":` + rawMessage + `,"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":7,"completion_tokens":4,"total_tokens":11}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", req.Method)
		}
		checkAgentTurnHeaders(t, req, config.OpenCode, "unit-session", j.ID)

		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		checkAgentTurnNoTokenLimitFields(t, body)
		var wire struct {
			Model    string            `json:"model"`
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if wire.Model != j.Model {
			t.Errorf("model = %q, want %q", wire.Model, j.Model)
		}
		if len(wire.Messages) != len(hist) {
			t.Errorf("messages len = %d, want %d", len(wire.Messages), len(hist))
		} else {
			for i := range hist {
				if string(wire.Messages[i]) != string(hist[i]) {
					t.Errorf("message %d = %s, want %s", i, wire.Messages[i], hist[i])
				}
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, responseBody)
	}))
	defer srv.Close()

	reply, err := agentTurnTestRunner(t, srv).agentTurn(context.Background(), j, hist, 2000)
	if err != nil {
		t.Fatalf("agentTurn: %v", err)
	}
	if string(reply.Message) != rawMessage {
		t.Fatalf("raw assistant message not preserved:\n got %s\nwant %s", reply.Message, rawMessage)
	}
	if reply.Text != "checking file" {
		t.Errorf("Text = %q, want %q", reply.Text, "checking file")
	}
	if reply.Tokens != 11 {
		t.Errorf("Tokens = %d, want 11", reply.Tokens)
	}
	if len(reply.Calls) != 1 {
		t.Fatalf("Calls len = %d, want 1", len(reply.Calls))
	}
	call := reply.Calls[0]
	if call.ID != "call_1" || call.Type != "function" || call.Function.Name != "read_file" || call.Function.Arguments != `{"path":"a.txt"}` {
		t.Errorf("unexpected tool call: %+v", call)
	}
}

func TestAgentTurnToolResponseRoundTrip(t *testing.T) {
	j := agentTurnTestJob()
	hist := []json.RawMessage{
		json.RawMessage(`{"role":"user","content":"read a.txt"}`),
		json.RawMessage(`{"role":"assistant","content":"calling read","reasoning_content":"need file","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}`),
		json.RawMessage(`{"role":"tool","tool_call_id":"call_1","content":"file alpha"}`),
	}
	const finalMessage = `{"role":"assistant","content":"file contains alpha"}`
	const responseBody = `{"choices":[{"message":` + finalMessage + `,"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		checkAgentTurnHeaders(t, req, config.OpenCode, "unit-session", j.ID)

		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		checkAgentTurnNoTokenLimitFields(t, body)
		var wire struct {
			Model    string            `json:"model"`
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if wire.Model != j.Model {
			t.Errorf("model = %q, want %q", wire.Model, j.Model)
		}
		if len(wire.Messages) != len(hist) {
			t.Errorf("messages len = %d, want %d", len(wire.Messages), len(hist))
		} else {
			for i := range hist {
				if string(wire.Messages[i]) != string(hist[i]) {
					t.Errorf("message %d = %s, want %s", i, wire.Messages[i], hist[i])
				}
			}

			var assistant struct {
				Role             string     `json:"role"`
				ReasoningContent string     `json:"reasoning_content"`
				ToolCalls        []toolCall `json:"tool_calls"`
			}
			if err := json.Unmarshal(wire.Messages[1], &assistant); err != nil {
				t.Errorf("decode assistant message: %v", err)
			} else {
				if assistant.Role != "assistant" || assistant.ReasoningContent != "need file" {
					t.Errorf("unexpected assistant message: %+v", assistant)
				}
				if len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID != "call_1" {
					t.Errorf("unexpected assistant tool calls: %+v", assistant.ToolCalls)
				}
			}

			var toolMsg struct {
				Role       string `json:"role"`
				ToolCallID string `json:"tool_call_id"`
				Content    string `json:"content"`
			}
			if err := json.Unmarshal(wire.Messages[2], &toolMsg); err != nil {
				t.Errorf("decode tool message: %v", err)
			} else if toolMsg.Role != "tool" || toolMsg.ToolCallID != "call_1" || toolMsg.Content != "file alpha" {
				t.Errorf("unexpected tool message: %+v", toolMsg)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, responseBody)
	}))
	defer srv.Close()

	reply, err := agentTurnTestRunner(t, srv).agentTurn(context.Background(), j, hist, 2000)
	if err != nil {
		t.Fatalf("agentTurn: %v", err)
	}
	if string(reply.Message) != finalMessage {
		t.Fatalf("raw assistant message not preserved:\n got %s\nwant %s", reply.Message, finalMessage)
	}
	if reply.Text != "file contains alpha" {
		t.Errorf("Text = %q, want %q", reply.Text, "file contains alpha")
	}
	if reply.Tokens != 7 {
		t.Errorf("Tokens = %d, want 7", reply.Tokens)
	}
	if len(reply.Calls) != 0 {
		t.Errorf("Calls len = %d, want 0", len(reply.Calls))
	}
}
