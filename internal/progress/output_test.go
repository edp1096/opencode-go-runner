package progress_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"opencode-go-runner/internal/progress"
)

type testWriter struct {
	mu sync.Mutex
	bytes.Buffer
	fail bool
}

func (w *testWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fail {
		return 0, errors.New("boom")
	}
	return w.Buffer.Write(p)
}
func (w *testWriter) String() string { w.mu.Lock(); defer w.mu.Unlock(); return w.Buffer.String() }
func (w *testWriter) failNext()      { w.mu.Lock(); w.fail = true; w.mu.Unlock() }

func TestConcurrentOutput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var w testWriter
	ids := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	r, err := progress.New(ctx, &w, ids, "")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		id := id
		wg.Add(1)
		go func() { defer wg.Done(); r.Emit(id, "running"); r.Finish(id, "done", id) }()
	}
	wg.Wait()
	r.Close()
	out := strings.TrimSpace(w.String())
	if out == "" {
		t.Fatal("no output")
	}
	lines := strings.Split(out, "\n")
	if len(lines) != len(ids)*2 {
		t.Fatalf("got %d lines, want %d", len(lines), len(ids)*2)
	}
	for i, line := range lines {
		var ev map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("line %d: %v", i+1, err)
		}
		if len(ev["id"]) == 0 || len(ev["state"]) == 0 {
			t.Fatalf("line %d: %s", i+1, line)
		}
		state := string(ev["state"])
		_, hasResult := ev["result"]
		if terminal := state == `"done"` || state == `"failed"` || state == `"canceled"`; hasResult != terminal {
			t.Fatalf("line %d state %s result=%v", i+1, state, hasResult)
		}
	}
}

func TestWriterFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var w testWriter
	r, err := progress.New(ctx, &w, []string{"x"}, "")
	if err != nil {
		t.Fatal(err)
	}
	w.failNext()
	r.Emit("x", "running")
	select {
	case <-r.Context("x").Done():
	case <-time.After(time.Second):
		t.Fatal("not canceled")
	}
	if r.Err() == nil {
		t.Fatal("expected error")
	}
	r.Close()
}

func TestNilRun(t *testing.T) {
	var r *progress.Run
	r.Emit("x", "running")
	r.Finish("x", "done", nil)
	if r.Err() != nil {
		t.Fatal(r.Err())
	}
	r.Close()
}
