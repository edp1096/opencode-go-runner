package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/progress"
)

func TestBatchProgressCancel(t *testing.T) {
	dir := t.TempDir()
	cancelPath := filepath.Join(dir, "cancel.json")
	if err := os.WriteFile(cancelPath, []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	run, err := progress.New(t.Context(), &log, []string{"slow", "fast"}, cancelPath)
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body Job
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if body.Model == "fast" {
			io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
			return
		}
		tmp := cancelPath + ".tmp"
		if err := os.WriteFile(tmp, []byte(`["slow"]`), 0600); err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(tmp, cancelPath); err != nil {
			t.Error(err)
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			t.Error("slow request was not canceled")
		}
	}))
	defer s.Close()
	jobs := []Job{
		{ID: "slow", Provider: config.OpenCode, Model: "slow", Messages: []Message{{"user", "test"}}},
		{ID: "fast", Provider: config.OpenCode, Model: "fast", Messages: []Message{{"user", "test"}}},
	}
	r := Runner{
		Dir: dir, Session: "progress", Client: s.Client(), Limits: testLimits, Progress: run,
		Profiles: map[string]config.Profile{config.OpenCode: config.Profile{Key: "dummy", URL: s.URL, Model: "slow"}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got := r.Batch(ctx, jobs)
	if len(got) != 2 || got[0].Text != "" || got[1].Text != "ok" {
		t.Fatalf("unexpected ordered results: %+v", got)
	}
	type event struct {
		ID     string          `json:"id"`
		State  string          `json:"state"`
		Result json.RawMessage `json:"result"`
	}
	terms := map[string]event{}
	terminal := 0
	for _, line := range strings.Split(strings.TrimSpace(log.String()), "\n") {
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		switch e.State {
		case "done", "failed", "canceled":
			terms[e.ID] = e
			terminal++
		}
	}
	if terminal != 2 || terms["slow"].State != "canceled" || terms["fast"].State != "done" {
		t.Fatalf("unexpected terminal events: %+v", terms)
	}
	for i, id := range []string{"slow", "fast"} {
		var want, have any
		wb, err := json.Marshal(got[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(wb, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(terms[id].Result, &have); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(want, have) {
			t.Fatalf("%s result mismatch: want %s, got %s", id, wb, terms[id].Result)
		}
	}
}
