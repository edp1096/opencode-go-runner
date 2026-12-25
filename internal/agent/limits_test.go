package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunAgentExtraStepBudgetStops(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeAgentReply(w, "step-call", "read_file", `{"path":"note.txt"}`, "")
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	j.ID = "agent-step-budget-job"
	r := newAgentTestRunner(t, srv)

	res := r.runAgent(context.Background(), j, Options{
		Workspace: workspace,
		Steps:     1,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	})
	if res.Error == "" {
		t.Fatalf("step budget exhaustion should fail, got text %q", res.Text)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("model calls = %d, want 1", got)
	}
	if res.Steps != 1 {
		t.Fatalf("steps = %d, want 1", res.Steps)
	}
}

func TestRunAgentExtraTokenBudgetStops(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeAgentReply(w, "token-call", "read_file", `{"path":"note.txt"}`, "")
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	j.ID = "agent-token-budget-job"
	r := newAgentTestRunner(t, srv)

	res := r.runAgent(context.Background(), j, Options{
		Workspace: workspace,
		Steps:     10,
		Tokens:    1,
		Timeout:   10 * time.Second,
	})
	if res.Error == "" {
		t.Fatalf("token budget exhaustion should fail, got text %q", res.Text)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("model calls = %d, want 1", got)
	}
	if res.Steps != 1 {
		t.Fatalf("steps = %d, want 1", res.Steps)
	}
}

func TestRunAgentExtraCompletedResumeSkipsModel(t *testing.T) {
	isolateAgentCache(t)

	completedText := strings.Repeat("한국어", 501)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeAgentReply(w, "completed", "", "", completedText)
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	j.ID = "agent-completed-resume-job"
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     10,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	first := r.runAgent(context.Background(), j, opts)
	if first.Error != "" {
		t.Fatalf("initial run failed: %s", first.Error)
	}
	if first.Text != completedText {
		t.Fatal("final text was truncated or altered")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("initial model calls = %d, want 1", got)
	}

	resumeJob := j
	resumeJob.Resume = true

	state, checkpoint, err := loadState(workspace, resumeJob)
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state == nil || !state.Done {
		t.Fatalf("completed state not persisted: %#v", state)
	}
	if first.Text != state.Summary {
		t.Fatalf("persisted summary = %q, want first text %q", state.Summary, first.Text)
	}

	before := calls.Load()
	resumed := r.runAgent(context.Background(), resumeJob, opts)
	if resumed.Error != "" {
		t.Fatalf("completed resume failed: %s", resumed.Error)
	}
	if got := calls.Load(); got != before {
		t.Fatalf("completed resume made model calls: before=%d after=%d", before, got)
	}
	if resumed.Log != checkpoint {
		t.Fatalf("resume log = %q, want checkpoint path %q", resumed.Log, checkpoint)
	}
	if resumed.Text != first.Text {
		t.Fatalf("resumed text = %q, want first text %q", resumed.Text, first.Text)
	}
	if resumed.Steps != state.Steps || resumed.Tokens != state.Tokens {
		t.Fatalf("resume usage = (%d,%d), want (%d,%d)",
			resumed.Steps, resumed.Tokens, state.Steps, state.Tokens)
	}
}
