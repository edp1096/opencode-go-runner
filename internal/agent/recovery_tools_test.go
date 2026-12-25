package agent

import (
	"context"
	"encoding/json"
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

func writeRecoveryToolsLengthReply(w http.ResponseWriter) {
	msg := map[string]any{
		"role":    "assistant",
		"content": nil,
		"tool_calls": []any{
			map[string]any{
				"id":   "call-recovery-truncated-write",
				"type": "function",
				"function": map[string]any{
					"name":      "write_file",
					"arguments": `{"path":"note.txt","content":"DESTROYED_BY_TRUNCATED_WRITE"}`,
				},
			},
			map[string]any{
				"id":   "call-recovery-truncated-partial",
				"type": "function",
				"function": map[string]any{
					"name":      "edit_file",
					"arguments": `{"path":"note.txt","old":"before","new":"BROKEN_PARTIAL`,
				},
			},
		},
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{
			"message":       msg,
			"finish_reason": "length",
		}},
		"usage": map[string]any{
			"prompt_tokens":     10,
			"completion_tokens": 5,
			"total_tokens":      15,
		},
	})
}

func TestRecoveryToolsTruncatedLengthRetriesFreshCall(t *testing.T) {
	isolateAgentCache(t)

	const original = "before"
	const updated = "after"

	workspace := t.TempDir()
	notePath := filepath.Join(workspace, "note.txt")
	if err := os.WriteFile(notePath, []byte(original), 0o600); err != nil {
		t.Fatalf("write initial note: %v", err)
	}

	var calls atomic.Int32
	var mu sync.Mutex
	var retryBody, noteAtRetry, noteAtFinal string
	var retryReadErr, finalReadErr error

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch calls.Add(1) {
		case 1:
			writeAgentReply(w, "call-recovery-read", "read_file", `{"path":"note.txt"}`, "")
		case 2:
			writeRecoveryToolsLengthReply(w)
		case 3:
			mu.Lock()
			retryBody = string(body)
			data, err := os.ReadFile(notePath)
			retryReadErr = err
			if err == nil {
				noteAtRetry = string(data)
			}
			mu.Unlock()
			writeAgentReply(w, "call-recovery-edit", "edit_file", `{"path":"note.txt","old":"before","new":"after"}`, "")
		default:
			mu.Lock()
			data, err := os.ReadFile(notePath)
			finalReadErr = err
			if err == nil {
				noteAtFinal = string(data)
			}
			mu.Unlock()
			writeAgentReply(w, "call-recovery-final", "", "", "done")
		}
	}))
	defer srv.Close()

	j := agentTestJob(workspace)
	j.ID = "agent-recovery-tools-job"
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
	if res.Steps != 4 {
		t.Fatalf("steps = %d, want 4 (read, truncated, retry edit, final)", res.Steps)
	}
	if res.Tokens <= 0 {
		t.Fatalf("tokens = %d, want positive", res.Tokens)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("model calls = %d, want 4", got)
	}

	mu.Lock()
	body, atRetry, atFinal := retryBody, noteAtRetry, noteAtFinal
	errRetry, errFinal := retryReadErr, finalReadErr
	mu.Unlock()

	if errRetry != nil {
		t.Fatalf("read note before retry: %v", errRetry)
	}
	if atRetry != original {
		t.Fatalf("note changed after truncated response: got %q, want %q", atRetry, original)
	}
	for _, broken := range []string{
		"DESTROYED_BY_TRUNCATED_WRITE",
		"BROKEN_PARTIAL",
		"call-recovery-truncated",
	} {
		if strings.Contains(body, broken) {
			t.Errorf("retry prompt contains truncated tool fragment %q: %s", broken, body)
		}
	}
	if errFinal != nil {
		t.Fatalf("read note before final response: %v", errFinal)
	}
	if atFinal != updated {
		t.Fatalf("note after retry edit = %q, want %q", atFinal, updated)
	}

	data, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatalf("read final note: %v", err)
	}
	if string(data) != updated {
		t.Fatalf("final note = %q, want %q", string(data), updated)
	}
}
