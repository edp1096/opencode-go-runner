package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/provider"
	"opencode-go-runner/internal/slots"
)

func writeAgentReply(w http.ResponseWriter, id, tool, args, content string) {
	msg := map[string]any{
		"role":    "assistant",
		"content": nil,
	}
	finish := "stop"
	if tool != "" {
		finish = "tool_calls"
		msg["tool_calls"] = []any{map[string]any{
			"id":   id,
			"type": "function",
			"function": map[string]any{
				"name":      tool,
				"arguments": args,
			},
		}}
	} else {
		msg["content"] = content
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{
			"message":       msg,
			"finish_reason": finish,
		}},
		"usage": map[string]any{
			"prompt_tokens":     10,
			"completion_tokens": 5,
			"total_tokens":      15,
		},
	})
}

func isolateAgentCache(t *testing.T) {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("APPDATA", cache)
}

func newAgentTestRunner(t *testing.T, srv *httptest.Server) Runner {
	t.Helper()
	return Runner{Runner: provider.Runner{
		Dir:     t.TempDir(),
		Session: "agent-test",
		Profiles: map[string]config.Profile{
			config.OpenCode: {
				Key:   "test-key",
				URL:   srv.URL,
				Model: "mock-model",
			},
		},
		Client: srv.Client(),
		Limits: slots.Limits{Global: 1, Session: 1},
	}}
}

func agentTestJob(workspace string) Job {
	return Job{
		Job: provider.Job{
			ID:       "agent-checkpoint-job",
			Provider: config.OpenCode,
			Model:    "mock-model",
			Messages: []provider.Message{{Role: "user", Content: "Update note.txt and summarize."}},
		},
		Read:   []string{"note.txt"},
		Write:  []string{"note.txt"},
		Resume: false,
	}
}

func TestRunAgentThreeTurnsMock(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			writeAgentReply(w, "call-read", "read_file", `{"path":"note.txt"}`, "")
		case 2:
			writeAgentReply(w, "call-write", "write_file", `{"path":"note.txt","content":"hello"}`, "")
		default:
			writeAgentReply(w, "call-final", "", "", "done")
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
	if !strings.Contains(strings.TrimSpace(res.Text), "done") {
		t.Fatalf("unexpected final text: %q", res.Text)
	}
	if res.Steps != 3 {
		t.Fatalf("steps = %d, want 3", res.Steps)
	}
	if res.Tokens <= 0 {
		t.Fatalf("tokens = %d, want positive", res.Tokens)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("model calls = %d, want 3", got)
	}

	data, err := os.ReadFile(filepath.Join(workspace, "note.txt"))
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("written content = %q, want %q", string(data), "hello")
	}
}

func TestRunAgentCheckpointResumeMock(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			writeAgentReply(w, "call-read", "read_file", `{"path":"note.txt"}`, "")
		case 2:
			http.Error(w, "temporary failure", http.StatusInternalServerError)
		case 3:
			writeAgentReply(w, "call-write", "write_file", `{"path":"note.txt","content":"resumed"}`, "")
		default:
			writeAgentReply(w, "call-final", "", "", "finished")
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	j.ID = "agent-resume-job"
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     10,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	first := r.runAgent(context.Background(), j, opts)
	if first.Error == "" {
		t.Fatal("first run unexpectedly succeeded")
	}
	if _, err := os.Stat(filepath.Join(workspace, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("file should not exist after interrupted read turn: %v", err)
	}

	resumeJob := j
	resumeJob.Resume = true

	state, checkpoint, err := loadState(workspace, resumeJob)
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state == nil || len(state.History) == 0 || state.Steps < 1 {
		t.Fatalf("checkpoint state not persisted: %#v", state)
	}
	if _, err := os.Stat(checkpoint); err != nil {
		t.Fatalf("checkpoint file missing: %v", err)
	}

	second := r.runAgent(context.Background(), resumeJob, opts)
	if second.Error != "" {
		t.Fatalf("resumed run failed: %s", second.Error)
	}
	if !strings.Contains(strings.TrimSpace(second.Text), "finished") {
		t.Fatalf("unexpected resumed text: %q", second.Text)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("model calls = %d, want 4 (read, failed, write, final)", got)
	}

	data, err := os.ReadFile(filepath.Join(workspace, "note.txt"))
	if err != nil {
		t.Fatalf("read resumed file: %v", err)
	}
	if string(data) != "resumed" {
		t.Fatalf("written content = %q, want %q", string(data), "resumed")
	}

	finalState, _, err := loadState(workspace, resumeJob)
	if err != nil {
		t.Fatalf("load final checkpoint: %v", err)
	}
	if finalState == nil || !finalState.Done {
		t.Fatalf("final checkpoint not done: %#v", finalState)
	}
}
