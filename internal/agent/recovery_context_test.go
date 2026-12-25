package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func writeContextLimitResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"context_length_exceeded"}}`)
}

func TestRunAgentCompactsContextAndRetries(t *testing.T) {
	isolateAgentCache(t)

	workspace := t.TempDir()
	note := strings.Repeat("large note content for compaction\n", 1024)
	if err := os.WriteFile(filepath.Join(workspace, "note.txt"), []byte(note), 0o600); err != nil {
		t.Fatalf("write large note: %v", err)
	}

	var calls atomic.Int32
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()

		switch calls.Add(1) {
		case 1:
			writeAgentReply(w, "call-read", "read_file", `{"path":"note.txt"}`, "")
		case 2:
			writeContextLimitResponse(w)
		default:
			writeAgentReply(w, "call-final", "", "", "compacted and done")
		}
	}))
	defer srv.Close()

	j := agentTestJob(workspace)
	opts := Options{
		Workspace: workspace,
		Steps:     10,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	res := newAgentTestRunner(t, srv).runAgent(context.Background(), j, opts)
	if res.Error != "" {
		t.Fatalf("runAgent failed: %s", res.Error)
	}
	if !strings.Contains(strings.TrimSpace(res.Text), "compacted and done") {
		t.Fatalf("unexpected final text: %q", res.Text)
	}
	if res.Steps != 3 {
		t.Fatalf("steps = %d, want 3 (read, context error, compacted retry)", res.Steps)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("model calls = %d, want 3", got)
	}

	mu.Lock()
	gotBodies := append([]string(nil), bodies...)
	mu.Unlock()
	if len(gotBodies) != 3 {
		t.Fatalf("captured requests = %d, want 3", len(gotBodies))
	}
	if !strings.Contains(gotBodies[2], j.Messages[0].Content) {
		t.Fatalf("reduced-history retry lost user prompt %q", j.Messages[0].Content)
	}
	if !strings.Contains(gotBodies[1], "large note content for compaction") {
		t.Fatalf("context-limit request missing large note content")
	}
	if len(gotBodies[2]) >= len(gotBodies[1]) {
		t.Fatalf("retry request size = %d, want smaller than context-limit request size %d", len(gotBodies[2]), len(gotBodies[1]))
	}
}

func TestRunAgentDoesNotRetryFreshContextLimit(t *testing.T) {
	isolateAgentCache(t)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeContextLimitResponse(w)
	}))
	defer srv.Close()

	workspace := t.TempDir()
	opts := Options{
		Workspace: workspace,
		Steps:     10,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}

	res := newAgentTestRunner(t, srv).runAgent(context.Background(), agentTestJob(workspace), opts)
	if res.Error == "" {
		t.Fatal("fresh context limit unexpectedly succeeded")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("model calls = %d, want 1 (no retry without compressible history)", got)
	}
}
