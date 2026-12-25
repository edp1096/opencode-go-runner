package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func writeRecoveryLengthReply(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{
				"role":    "assistant",
				"content": content,
			},
			"finish_reason": "length",
		}},
		"usage": map[string]any{
			"prompt_tokens":     10,
			"completion_tokens": 5,
			"total_tokens":      15,
		},
	})
}

func TestRunAgentRecoveryLengthTextMock(t *testing.T) {
	isolateAgentCache(t)

	const (
		first  = "안녕하세요, "
		second = "세계 "
		final  = "입니다."
		want   = first + second + final
	)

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
			writeRecoveryLengthReply(w, first)
		case 2:
			writeRecoveryLengthReply(w, second)
		default:
			writeAgentReply(w, "call-final", "", "", final)
		}
	}))
	defer srv.Close()

	workspace := t.TempDir()
	j := agentTestJob(workspace)
	r := newAgentTestRunner(t, srv)
	opts := Options{
		Workspace: workspace,
		Steps:     3,
		Tokens:    1000,
		Timeout:   10 * time.Second,
	}

	res := r.runAgent(context.Background(), j, opts)
	if res.Error != "" {
		t.Fatalf("runAgent failed: %s", res.Error)
	}
	if res.Text != want {
		t.Fatalf("final text = %q, want %q", res.Text, want)
	}
	if res.Steps != 3 {
		t.Fatalf("steps = %d, want 3", res.Steps)
	}
	if res.Tokens != 45 {
		t.Fatalf("tokens = %d, want 45", res.Tokens)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("model calls = %d, want 3", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("request bodies = %d, want 3", len(bodies))
	}
	if !strings.Contains(bodies[1], first) {
		t.Fatalf("first continuation request missing previous text %q: %s", first, bodies[1])
	}
	if !strings.Contains(bodies[2], first) || !strings.Contains(bodies[2], second) {
		t.Fatalf("second continuation request missing previous text: %s", bodies[2])
	}
}
