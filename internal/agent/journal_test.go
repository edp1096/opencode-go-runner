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
	"sync/atomic"
	"testing"
	"time"
)

func TestRunAgentCachedDuplicateEdit(t *testing.T) {
	isolateAgentCache(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var finalBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		switch n {
		case 1:
			writeAgentReply(w, "call-read", "read_file", `{"path":"note.txt"}`, "")
		case 2:
			writeAgentReply(w, "call-edit", "edit_file", `{"path":"note.txt","old":"x","new":"xx"}`, "")
		case 3:
			writeAgentReply(w, "call-edit", "edit_file", `{"path":"note.txt","old":"x","new":"xx"}`, "")
		default:
			if n == 4 {
				finalBody, _ = io.ReadAll(r.Body)
			}
			writeAgentReply(w, "call-stop", "", "", "done")
		}
	}))
	defer srv.Close()
	res := newAgentTestRunner(t, srv).runAgent(context.Background(), agentTestJob(ws), Options{Workspace: ws, Steps: 10, Tokens: 10000, Timeout: 10 * time.Second})
	if res.Error != "" {
		t.Fatalf("runAgent failed: %s", res.Error)
	}
	if calls.Load() != 4 {
		t.Fatalf("model calls = %d, want 4", calls.Load())
	}
	data, err := os.ReadFile(filepath.Join(ws, "note.txt"))
	if err != nil {
		t.Fatalf("read edited file: %v", err)
	}
	if string(data) != "xx" {
		t.Fatalf("edited content = %q, want %q", data, "xx")
	}
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(finalBody, &req); err != nil {
		t.Fatalf("decode final request: %v", err)
	}
	var tools []string
	for _, m := range req.Messages {
		if m.Role == "tool" {
			tools = append(tools, m.Content)
		}
	}
	if len(tools) != 3 || tools[1] != tools[2] || tools[2] == "" || strings.Contains(strings.ToLower(tools[2]), "error") {
		t.Fatalf("duplicate edit was not served from cache: %q", tools)
	}
}
