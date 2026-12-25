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

func TestRunAgentLengthResumeMock(t *testing.T) {
	isolateAgentCache(t)

	const (
		partial   = "partial-"
		remainder = "complete"
		wantText  = partial + remainder
	)
	writeFinish := func(w http.ResponseWriter, finish, content string) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{
					"role":    "assistant",
					"content": content,
				},
				"finish_reason": finish,
			}},
			"usage": map[string]any{
				"prompt_tokens":     10,
				"completion_tokens": 5,
				"total_tokens":      15,
			},
		})
	}

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			writeFinish(w, "length", partial)
		case 2:
			writeFinish(w, "stop", remainder)
		default:
			http.Error(w, "unexpected model call", http.StatusInternalServerError)
			t.Errorf("unexpected model call %d", calls.Load())
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	j.ID = "agent-length-resume-job"
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     1,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	first := r.runAgent(context.Background(), j, opts)
	if first.Error == "" {
		t.Fatal("truncated run unexpectedly completed")
	}
	if first.Steps != 1 {
		t.Fatalf("first steps = %d, want 1", first.Steps)
	}
	if first.Tokens != 15 {
		t.Fatalf("first tokens = %d, want 15", first.Tokens)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("model calls = %d, want 1", got)
	}

	resumeJob := j
	resumeJob.Resume = true
	state, _, err := loadState(workspace, resumeJob)
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state == nil || state.Done {
		t.Fatalf("checkpoint should be incomplete: %#v", state)
	}
	if state.Partial != partial {
		t.Fatalf("checkpoint partial = %q, want %q", state.Partial, partial)
	}
	if state.Steps != 1 || state.Tokens != 15 {
		t.Fatalf("checkpoint steps/tokens = %d/%d, want 1/15", state.Steps, state.Tokens)
	}

	resumeOpts := opts
	resumeOpts.Steps = 2
	second := r.runAgent(context.Background(), resumeJob, resumeOpts)
	if second.Error != "" {
		t.Fatalf("resumed run failed: %s", second.Error)
	}
	if second.Text != wantText {
		t.Fatalf("resumed text = %q, want %q", second.Text, wantText)
	}
	if second.Steps != 2 {
		t.Fatalf("resumed steps = %d, want 2", second.Steps)
	}
	if second.Tokens != 30 {
		t.Fatalf("resumed tokens = %d, want 30", second.Tokens)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("model calls = %d, want 2", got)
	}

	finalState, _, err := loadState(workspace, resumeJob)
	if err != nil {
		t.Fatalf("load final checkpoint: %v", err)
	}
	if finalState == nil || !finalState.Done {
		t.Fatalf("final checkpoint not done: %#v", finalState)
	}
	if finalState.Partial != "" {
		t.Fatalf("final checkpoint partial = %q, want empty", finalState.Partial)
	}
	if finalState.Steps != 2 || finalState.Tokens != 30 {
		t.Fatalf("final steps/tokens = %d/%d, want 2/30", finalState.Steps, finalState.Tokens)
	}

	third := r.runAgent(context.Background(), resumeJob, resumeOpts)
	if third.Error != "" {
		t.Fatalf("completed resume failed: %s", third.Error)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("completed resume made model calls: got %d, want 2", got)
	}
}
