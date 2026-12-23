package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMixedProviders(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/config.ini"
	data := "[api]\nprovider=commandcode\ntimeout_seconds=10\n[opencode]\nkey=first\nmodel=one\n[commandcode]\nkey=second\nmodel=two\n[workers]\nmax_global=12\nmax_per_session=6\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := readJobs(strings.NewReader(`[{"id":"a","messages":[{"role":"user","content":"test"}]},{"id":"b","provider":"opencode","messages":[{"role":"user","content":"test"}]}]`), cfg)
	if err != nil {
		t.Fatal(err)
	}
	bothArrived := make(chan struct{})
	arrived := make(chan bool, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body job
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		auth := r.Header.Get("Authorization")
		sid := r.Header.Get("CommandCode-Session-Id")
		switch r.URL.Path {
		case "/opencode":
			if auth != "Bearer first" || body.Model != "one" || sid != "" {
				t.Error("wrong OpenCode request")
			}
		case "/commandcode":
			if auth != "Bearer second" || body.Model != "two" || sid == "" {
				t.Error("wrong Command Code request")
			}
		default:
			t.Error("wrong endpoint")
		}
		arrived <- true
		select {
		case <-r.Context().Done():
			return
		case <-time.After(3 * time.Second):
			t.Error("not parallel")
		case <-bothArrived:
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer server.Close()
	for name, p := range cfg.profiles {
		p.url = server.URL + "/" + name
		cfg.profiles[name] = p
	}
	r := runner{dir, "test", cfg.profiles, server.Client(), cfg.limits}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		for range 2 {
			select {
			case <-arrived:
			case <-ctx.Done():
				return
			}
		}
		close(bothArrived)
	}()
	out := r.batch(ctx, jobs)
	if out[0].Provider != commandCode || out[1].Provider != openCode || out[0].Text != "ok" || out[1].Text != "ok" {
		t.Fatal(out)
	}
	cfg.profiles[commandCode] = profile{model: "two"}
	if _, err := r.call(ctx, jobs[0]); err == nil || !strings.Contains(err.Error(), "[commandcode]") {
		t.Fatal("missing credential handling")
	}
}

func TestCommandModels(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[{"id":"ok","supported_endpoints":["/chat/completions"]},{"id":"omit","supported_endpoints":["/messages"]}]}`)
	}))
	defer s.Close()
	var out strings.Builder
	if err := listModels(&out, s.URL, commandCode); err != nil || !strings.Contains(out.String(), "ok") || strings.Contains(out.String(), "omit") {
		t.Fatal(err, out.String())
	}
}
