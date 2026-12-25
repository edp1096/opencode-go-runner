package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"opencode-go-runner/internal/progress"
)

func TestAgentBatchProgressAndCanceledSibling(t *testing.T) {
	isolateAgentCache(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeAgentReply(w, "", "", "", "ordinary text reply")
	}))
	defer srv.Close()

	workspace := t.TempDir()
	canceled := agentTestJob(workspace)
	canceled.ID = "canceled-agent-job"
	kept := agentTestJob(workspace)
	kept.ID = "kept-agent-job"

	cancelFile := filepath.Join(t.TempDir(), "cancel")
	cancelData, err := json.Marshal([]string{canceled.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cancelFile, cancelData, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p, err := progress.New(context.Background(), &out, []string{canceled.ID, kept.ID}, cancelFile)
	if err != nil {
		t.Fatal(err)
	}
	r := newAgentTestRunner(t, srv)
	r.Progress = p
	opts := Options{
		Workspace: workspace,
		Steps:     5,
		Tokens:    10000,
		Timeout:   10 * time.Second,
	}
	results := r.Batch(context.Background(), []Job{canceled, kept}, opts)
	p.Close()

	var terminal int
	sc := bufio.NewScanner(bytes.NewReader(out.Bytes()))
	for sc.Scan() {
		var ev map[string]json.RawMessage
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("invalid progress line %q: %v", sc.Text(), err)
		}
		if _, ok := ev["result"]; ok {
			terminal++
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if terminal != 2 {
		t.Fatalf("terminal result count = %d, want 2; progress=%s", terminal, out.String())
	}
	if len(results) != 2 {
		t.Fatalf("batch results = %d, want 2", len(results))
	}
	if results[0].Error == "" {
		t.Fatalf("results[0].Error = empty, want non-empty; results=%#v", results)
	}
	if results[1].Text != "ordinary text reply" {
		t.Fatalf("results[1].Text = %q, want %q; results=%#v", results[1].Text, "ordinary text reply", results)
	}
}
