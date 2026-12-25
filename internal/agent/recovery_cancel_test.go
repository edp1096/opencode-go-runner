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

func TestRunAgentCancelDuringLengthRetry(t *testing.T) {
	isolateAgentCache(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const partial = "partial answer"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{
					"message":       map[string]any{"role": "assistant", "content": partial},
					"finish_reason": "length",
				}},
				"usage": map[string]any{
					"prompt_tokens":     10,
					"completion_tokens": 5,
					"total_tokens":      15,
				},
			})
		case 2:
			cancel()
			return
		default:
			writeAgentReply(w, "unexpected", "", "", "unexpected")
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	j.ID = "agent-cancel-length-retry-job"
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     5,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	res := r.runAgent(ctx, j, opts)
	if res.Error == "" {
		t.Fatalf("runAgent unexpectedly succeeded after cancellation: %#v", res)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("model calls = %d, want 2 (length reply then canceled retry)", got)
	}

	j.Resume = true
	state, _, err := loadState(workspace, j)
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state == nil {
		t.Fatal("checkpoint state missing")
	}
	if state.Partial != partial {
		t.Fatalf("checkpoint partial = %q, want %q", state.Partial, partial)
	}
}
