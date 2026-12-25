package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func writeLengthAgentReply(w http.ResponseWriter, content string, usage map[string]any) {
	resp := map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{
				"role":    "assistant",
				"content": content,
			},
			"finish_reason": "length",
		}},
	}
	if usage != nil {
		resp["usage"] = usage
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func TestRunAgentLengthRetryMissingUsageStepCap(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeLengthAgentReply(w, "partial ", nil)
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     3,
		Tokens:    100000,
		Timeout:   10 * time.Second,
	}

	res := r.runAgent(context.Background(), j, opts)
	if got := calls.Load(); got != 3 {
		t.Fatalf("model calls = %d, want 3 (step cap, no excessive requests)", got)
	}
	if res.Steps != 3 {
		t.Fatalf("steps = %d, want 3", res.Steps)
	}
	if res.Error == "" {
		t.Fatal("expected step cap error")
	}
	if res.Tokens <= 0 {
		t.Fatalf("tokens = %d, want positive usage estimate when response usage is missing", res.Tokens)
	}
}

func TestRunAgentLengthRetryTotalTokensTokenCap(t *testing.T) {
	isolateAgentCache(t)

	const perReply = 4
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeLengthAgentReply(w, "partial ", map[string]any{"total_tokens": perReply})
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     100,
		Tokens:    3*perReply - 1,
		Timeout:   10 * time.Second,
	}

	res := r.runAgent(context.Background(), j, opts)
	if got := calls.Load(); got != 3 {
		t.Fatalf("model calls = %d, want 3 (token cap, no excessive requests)", got)
	}
	if res.Steps != 3 {
		t.Fatalf("steps = %d, want 3", res.Steps)
	}
	if res.Tokens != 3*perReply {
		t.Fatalf("tokens = %d, want %d from total_tokens usage", res.Tokens, 3*perReply)
	}
	if res.Error == "" {
		t.Fatal("expected token cap error")
	}
}
