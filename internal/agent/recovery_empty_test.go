package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func writeRecoveryEmptyFinishReply(w http.ResponseWriter, finish, content, reasoning string, total int) {
	msg := map[string]any{
		"role":    "assistant",
		"content": content,
	}
	if reasoning != "" {
		msg["reasoning_content"] = reasoning
	}
	prompt := total * 2 / 3
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{
			"message":       msg,
			"finish_reason": finish,
		}},
		"usage": map[string]any{
			"prompt_tokens":     prompt,
			"completion_tokens": total - prompt,
			"total_tokens":      total,
		},
	})
}

func TestRunAgentEmptyLengthReasoningRetryMock(t *testing.T) {
	isolateAgentCache(t)

	const reasoning = "hidden-reasoning-chain"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			writeRecoveryEmptyFinishReply(w, "length", "", reasoning, 15)
		case 2:
			writeAgentReply(w, "", "", "", "done")
		default:
			writeAgentReply(w, "", "", "", "unexpected-extra-call")
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     10,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	res := r.runAgent(context.Background(), j, opts)
	if res.Error != "" {
		t.Fatalf("runAgent failed: %s", res.Error)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("model calls = %d, want 2", got)
	}
	if res.Steps != 2 {
		t.Fatalf("steps = %d, want 2 (length retry is a counted step)", res.Steps)
	}
	if res.Tokens != 30 {
		t.Fatalf("tokens = %d, want 30 across both turns", res.Tokens)
	}
	if strings.TrimSpace(res.Text) != "done" {
		t.Fatalf("unexpected final text: %q", res.Text)
	}
	if strings.Contains(res.Text, reasoning) {
		t.Fatalf("reasoning leaked into final text: %q", res.Text)
	}

	j.Resume = true
	state, _, err := loadState(workspace, j)
	if err != nil {
		t.Fatalf("load final checkpoint: %v", err)
	}
	if state == nil {
		t.Fatal("final checkpoint missing")
	}
	if !state.Done {
		t.Fatal("final checkpoint is not Done")
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal final state: %v", err)
	}
	if strings.Contains(string(encoded), reasoning) {
		t.Fatalf("reasoning leaked into checkpoint state: %s", encoded)
	}
}

func TestRunAgentContentFilterNoRetryMock(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			writeRecoveryEmptyFinishReply(w, "content_filter", "blocked", "", 15)
		default:
			writeAgentReply(w, "", "", "", "unexpected-extra-call")
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     10,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	res := r.runAgent(context.Background(), j, opts)
	if res.Error == "" {
		t.Fatal("runAgent unexpectedly succeeded on content_filter")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("model calls = %d, want 1 (content_filter is not retried)", got)
	}
}
