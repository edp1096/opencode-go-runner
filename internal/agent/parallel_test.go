package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/provider"
	"opencode-go-runner/internal/slots"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func agentTestHistory(body []byte) (string, error) {
	var payload struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, m := range payload.Messages {
		b.Write(m)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func TestAgentBatchConcurrentTwoJobsOrderSummaryLogs(t *testing.T) {
	isolateAgentCache(t)
	ws := t.TempDir()

	const (
		alphaFile    = "alpha.txt"
		betaFile     = "beta.txt"
		oldAlpha     = "old alpha content"
		oldBeta      = "old beta content"
		newAlpha     = "new alpha content"
		newBeta      = "new beta content"
		alphaMarker  = "AGENT_TEST_ALPHA_MARKER"
		betaMarker   = "AGENT_TEST_BETA_MARKER"
		alphaSummary = "alpha done"
		betaSummary  = "beta done"
	)

	if err := os.WriteFile(filepath.Join(ws, alphaFile), []byte(oldAlpha), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, betaFile), []byte(oldBeta), 0600); err != nil {
		t.Fatal(err)
	}

	var (
		mu      sync.Mutex
		steps   = map[string]int{}
		arrived int
	)
	gate := make(chan struct{})
	var gateOnce sync.Once

	handler := func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
		if err != nil {
			t.Errorf("read request: %v", err)
			http.Error(w, "read request", http.StatusBadRequest)
			return
		}
		hist, err := agentTestHistory(body)
		if err != nil {
			t.Errorf("decode request history: %v", err)
			http.Error(w, "decode request", http.StatusBadRequest)
			return
		}

		var (
			jobKey, file, oldContent, newContent, summary string
		)
		switch {
		case strings.Contains(hist, alphaMarker):
			jobKey, file, oldContent, newContent, summary = "alpha", alphaFile, oldAlpha, newAlpha, alphaSummary
		case strings.Contains(hist, betaMarker):
			jobKey, file, oldContent, newContent, summary = "beta", betaFile, oldBeta, newBeta, betaSummary
		default:
			t.Errorf("request did not contain a known job marker")
			http.Error(w, "unknown job", http.StatusBadRequest)
			return
		}

		mu.Lock()
		step := steps[jobKey]
		steps[jobKey]++
		if step == 0 {
			arrived++
			if arrived == 2 {
				gateOnce.Do(func() { close(gate) })
			}
		}
		mu.Unlock()

		select {
		case <-gate:
		case <-req.Context().Done():
			return
		case <-time.After(5 * time.Second):
			t.Errorf("gate timeout for %s", jobKey)
			http.Error(w, "gate timeout", http.StatusGatewayTimeout)
			return
		}

		switch step {
		case 0:
			if strings.Contains(hist, `"tool_calls"`) || strings.Contains(hist, `"tool_call_id"`) {
				t.Errorf("%s: first request unexpectedly contains tool history", jobKey)
			}
		case 1:
			if !strings.Contains(hist, `"read_file"`) || !strings.Contains(hist, `"tool_call_id"`) {
				t.Errorf("%s: second request missing read_file result", jobKey)
			}
			if strings.Contains(hist, `"write_file"`) {
				t.Errorf("%s: write_file appeared before read completed", jobKey)
			}
			if !strings.Contains(hist, oldContent) {
				t.Errorf("%s: read result did not contain original file content", jobKey)
			}
		case 2:
			if !strings.Contains(hist, `"read_file"`) || !strings.Contains(hist, `"write_file"`) {
				t.Errorf("%s: final request missing read/write history", jobKey)
			}
			readAt := strings.Index(hist, `"read_file"`)
			writeAt := strings.Index(hist, `"write_file"`)
			if readAt < 0 || writeAt < 0 || readAt >= writeAt {
				t.Errorf("%s: tool order is not read then write", jobKey)
			}
			if !strings.Contains(hist, newContent) {
				t.Errorf("%s: write_file arguments missing new content", jobKey)
			}
		default:
			t.Errorf("%s: unexpected request step %d", jobKey, step)
		}

		callID := fmt.Sprintf("%s-step-%d", jobKey, step)
		switch step {
		case 0:
			writeAgentReply(w, callID, "read_file", fmt.Sprintf(`{"path":%q}`, file), "")
		case 1:
			args := fmt.Sprintf(`{"path":%q,"content":%q}`, file, newContent)
			writeAgentReply(w, callID, "write_file", args, "")
		default:
			writeAgentReply(w, "final-"+jobKey, "", "", summary)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()

	r := newAgentTestRunner(t, srv)
	r.Limits = slots.Limits{Global: 2, Session: 2}
	r.Session = "agent-test-session"

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	jobs := []Job{
		{
			Job: provider.Job{
				Provider: config.OpenCode,
				ID:       "alpha",
				Model:    "mock-model",
				Messages: []provider.Message{{Role: "user", Content: alphaMarker}},
			},
			Read:  []string{alphaFile},
			Write: []string{alphaFile},
		},
		{
			Job: provider.Job{
				Provider: config.OpenCode,
				ID:       "beta",
				Model:    "mock-model",
				Messages: []provider.Message{{Role: "user", Content: betaMarker}},
			},
			Read:  []string{betaFile},
			Write: []string{betaFile},
		},
	}

	results := r.Batch(ctx, jobs, Options{
		Workspace: ws,
		Steps:     10,
		Tokens:    100000,
		Timeout:   5 * time.Second,
	})
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}

	byID := make(map[string]Result, len(results))
	for _, result := range results {
		byID[result.ID] = result
	}
	for _, want := range []struct {
		id, summary string
	}{
		{"alpha", alphaSummary},
		{"beta", betaSummary},
	} {
		result, ok := byID[want.id]
		if !ok {
			t.Fatalf("missing result for %s", want.id)
		}
		if result.Error != "" {
			t.Errorf("%s: unexpected error: %s", want.id, result.Error)
		}
		if strings.TrimSpace(result.Text) != want.summary {
			t.Errorf("%s: text = %q, want summary only %q", want.id, result.Text, want.summary)
		}
		if result.Log == "" {
			t.Errorf("%s: empty log path", want.id)
		} else {
			if !filepath.IsAbs(result.Log) {
				t.Errorf("%s: log path is not absolute: %q", want.id, result.Log)
			}
			if _, err := os.Stat(result.Log); err != nil {
				t.Errorf("%s: log path %q unavailable: %v", want.id, result.Log, err)
			}
		}
	}
	if byID["alpha"].Log != "" && byID["alpha"].Log == byID["beta"].Log {
		t.Errorf("distinct jobs shared log path %q", byID["alpha"].Log)
	}

	mu.Lock()
	alphaSteps, betaSteps := steps["alpha"], steps["beta"]
	mu.Unlock()
	if alphaSteps != 3 || betaSteps != 3 {
		t.Errorf("request counts alpha=%d beta=%d, want 3 each", alphaSteps, betaSteps)
	}

	if got, err := os.ReadFile(filepath.Join(ws, alphaFile)); err != nil || string(got) != newAlpha {
		t.Errorf("alpha file = %q, %v; want %q", got, err, newAlpha)
	}
	if got, err := os.ReadFile(filepath.Join(ws, betaFile)); err != nil || string(got) != newBeta {
		t.Errorf("beta file = %q, %v; want %q", got, err, newBeta)
	}
}

func TestAgentBatchTimeoutDoesNotHang(t *testing.T) {
	isolateAgentCache(t)
	ws := t.TempDir()

	release := make(chan struct{})
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		select {
		case <-release:
			http.Error(w, "released", http.StatusServiceUnavailable)
		case <-req.Context().Done():
			return
		case <-time.After(5 * time.Second):
			http.Error(w, "handler timeout", http.StatusGatewayTimeout)
		}
	}))
	defer srv.Close()
	defer close(release)

	r := newAgentTestRunner(t, srv)
	r.Session = "agent-timeout-session"

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	j := Job{
		Job: provider.Job{
			Provider: config.OpenCode,
			ID:       "timeout-job",
			Model:    "mock-model",
			Messages: []provider.Message{{Role: "user", Content: "AGENT_TIMEOUT_MARKER"}},
		},
	}

	start := time.Now()
	done := make(chan []Result, 1)
	go func() {
		done <- r.Batch(ctx, []Job{j}, Options{
			Workspace: ws,
			Steps:     3,
			Tokens:    1000,
			Timeout:   150 * time.Millisecond,
		})
	}()

	select {
	case results := <-done:
		elapsed := time.Since(start)
		if elapsed > time.Second {
			t.Fatalf("per-job timeout was not honored; elapsed %v", elapsed)
		}
		if len(results) != 1 {
			t.Fatalf("got %d results, want 1", len(results))
		}
		if results[0].Error == "" {
			t.Fatal("expected timeout error, got none")
		}
		lower := strings.ToLower(results[0].Error)
		if !strings.Contains(lower, "deadline") &&
			!strings.Contains(lower, "timeout") &&
			!strings.Contains(lower, "canceled") {
			t.Errorf("error %q does not describe timeout", results[0].Error)
		}
		if hits.Load() == 0 {
			t.Error("mock server was never reached")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("agentBatch did not return; possible hang")
	}
}
