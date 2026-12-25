package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunAgentResumeRejectsStaleWriteMock(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	var nextRequest string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch calls.Add(1) {
		case 1:
			writeAgentReply(w, "call-read", "read_file", `{"path":"note.txt"}`, "")
		case 2:
			http.Error(w, "temporary failure", http.StatusInternalServerError)
		case 3:
			writeAgentReply(w, "call-write", "write_file", `{"path":"note.txt","content":"attempt"}`, "")
		default:
			nextRequest = string(body)
			writeAgentReply(w, "call-final", "", "", "finished")
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	note := filepath.Join(workspace, "note.txt")
	if err := os.WriteFile(note, []byte("original"), 0644); err != nil {
		t.Fatalf("write initial note: %v", err)
	}
	j := agentTestJob(workspace)
	j.ID = "agent-stale-write-job"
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
	if err := os.WriteFile(note, []byte("external"), 0644); err != nil {
		t.Fatalf("change note externally: %v", err)
	}
	resumeJob := j
	resumeJob.Resume = true
	second := r.runAgent(context.Background(), resumeJob, opts)
	if second.Error != "" {
		t.Fatalf("resumed run failed: %s", second.Error)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("model calls = %d, want 4 (read, failed, write, final)", got)
	}
	if nextRequest == "" {
		t.Fatal("next model request was not captured")
	}
	lower := strings.ToLower(nextRequest)
	if !strings.Contains(lower, "error:") ||
		(!strings.Contains(lower, "stale") &&
			!strings.Contains(lower, "changed") &&
			!strings.Contains(lower, "modified") &&
			!strings.Contains(lower, "mismatch") &&
			!strings.Contains(lower, "conflict")) {
		t.Fatalf("next model request lacks stale-write error: %s", nextRequest)
	}
	data, err := os.ReadFile(note)
	if err != nil {
		t.Fatalf("read note: %v", err)
	}
	if string(data) != "external" {
		t.Fatalf("note = %q, want external version", string(data))
	}
}
