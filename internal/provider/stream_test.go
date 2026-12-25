package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/progress"
)

type fastDoneSignalWriter struct {
	mu     sync.Mutex
	buf    []byte
	once   sync.Once
	signal chan struct{}
}

func (w *fastDoneSignalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := w.buf[:i]
		w.buf = w.buf[i+1:]
		var event struct {
			ID     string          `json:"id"`
			State  string          `json:"state"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(line, &event) == nil &&
			event.ID == "fast" &&
			event.State == "done" &&
			len(event.Result) > 0 {
			w.once.Do(func() { close(w.signal) })
		}
	}
	return len(p), nil
}

func TestBatchFastDoneBeforeSlowFinishes(t *testing.T) {
	dir := t.TempDir()
	w := &fastDoneSignalWriter{signal: make(chan struct{})}
	run, err := progress.New(t.Context(), w, []string{"slow", "fast"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()

	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		var body Job
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if body.Model == "fast" {
			io.WriteString(rw, `{"choices":[{"message":{"content":"ok"}}]}`)
			return
		}
		select {
		case <-w.signal:
		case <-time.After(3 * time.Second):
			t.Error("fast done event was not emitted before slow request finished")
		}
		io.WriteString(rw, `{"choices":[{"message":{"content":"slow"}}]}`)
	}))
	defer s.Close()

	jobs := []Job{
		{ID: "slow", Provider: config.OpenCode, Model: "slow", Messages: []Message{{"user", "test"}}},
		{ID: "fast", Provider: config.OpenCode, Model: "fast", Messages: []Message{{"user", "test"}}},
	}
	r := Runner{
		Dir: dir, Session: "stream", Client: s.Client(), Limits: testLimits, Progress: run,
		Profiles: map[string]config.Profile{config.OpenCode: config.Profile{Key: "dummy", URL: s.URL, Model: "slow"}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	got := r.Batch(ctx, jobs)
	if len(got) != 2 || got[0].Text != "slow" || got[1].Text != "ok" {
		t.Fatalf("unexpected ordered results: %+v", got)
	}
}
