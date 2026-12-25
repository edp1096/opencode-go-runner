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
	"testing"
	"time"

	"opencode-go-runner/internal/checkpoint"
)

func TestRunAgentPendingResumeSkipsCompletedWrite(t *testing.T) {
	isolateAgentCache(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "note.txt"), []byte("survivor"), 0o644); err != nil {
		t.Fatal(err)
	}
	j := agentTestJob(ws)
	st, path, err := loadState(ws, j)
	if err != nil {
		t.Fatal(err)
	}
	st.History = initialHistory(j)
	st.Pending = &checkpoint.Pending{
		Message: json.RawMessage(`{"role":"assistant","content":null,"tool_calls":[{"id":"first","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"note.txt\",\"content\":\"DO_NOT_APPLY\"}"}},{"id":"second","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}]}`),
		Results: []json.RawMessage{toolMessage("first", "cached-proof")},
	}
	if err := saveState(path, st); err != nil {
		t.Fatal(err)
	}
	j.Resume = true
	firstReq := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "" {
			b, _ := io.ReadAll(r.Body)
			select {
			case firstReq <- string(b):
			default:
			}
		}
		writeAgentReply(w, "call-final", "", "", "done")
	}))
	defer srv.Close()
	r := newAgentTestRunner(t, srv)
	opts := Options{Workspace: ws, Steps: 10, Tokens: 10000, Timeout: 10 * time.Second}
	res := r.runAgent(context.Background(), j, opts)
	if res.Error != "" {
		t.Fatalf("runAgent failed: %s", res.Error)
	}
	var req string
	select {
	case req = <-firstReq:
	case <-time.After(time.Second):
		t.Fatal("no model request")
	}
	for _, want := range []string{"cached-proof", "survivor"} {
		if !strings.Contains(req, want) {
			t.Fatalf("first request missing %q: %s", want, req)
		}
	}
	data, err := os.ReadFile(filepath.Join(ws, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "survivor" {
		t.Fatalf("completed write repeated: %q", data)
	}
	final, _, err := loadState(ws, j)
	if err != nil {
		t.Fatal(err)
	}
	if final == nil || final.Pending != nil {
		t.Fatalf("pending not cleared: %#v", final)
	}
}
