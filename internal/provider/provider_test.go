package provider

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

	"opencode-go-runner/internal/config"
)

func TestMixedProviders(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/config.ini"
	data := "[api]\nprovider=commandcode\ntimeout_seconds=10\n[opencode]\nkey=first\nmodel=one\n[commandcode]\nkey=second\nmodel=two\n[workers]\nmax_global=12\nmax_per_session=6\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := ReadJobs(strings.NewReader(`[{"id":"a","messages":[{"role":"user","content":"test"}]},{"id":"b","provider":"opencode","messages":[{"role":"user","content":"test"}]}]`), cfg)
	if err != nil {
		t.Fatal(err)
	}
	bothArrived := make(chan struct{})
	arrived := make(chan bool, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body Job
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		auth := r.Header.Get("Authorization")
		sid := r.Header.Get("CommandCode-Session-Id")
		openID := r.Header.Get("x-opencode-session")
		if !strings.HasPrefix(r.UserAgent(), "opencode-go-runner/") {
			t.Error("missing runner user agent")
		}
		switch r.URL.Path {
		case "/opencode":
			if auth != "Bearer first" || body.Model != "one" || sid != "" || openID == "" {
				t.Error("wrong OpenCode request")
			}
		case "/commandcode":
			if auth != "Bearer second" || body.Model != "two" || sid == "" || openID != "" {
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
	for name, p := range cfg.Profiles {
		p.URL = server.URL + "/" + name
		cfg.Profiles[name] = p
	}
	r := Runner{Dir: dir, Session: "test", Profiles: cfg.Profiles, Client: server.Client(), Limits: cfg.Limits}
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
	out := r.Batch(ctx, jobs)
	if out[0].Provider != config.CommandCode || out[1].Provider != config.OpenCode || out[0].Text != "ok" || out[1].Text != "ok" {
		t.Fatal(out)
	}
	cfg.Profiles[config.CommandCode] = config.Profile{Model: "two"}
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
	if err := listModels(&out, s.URL, config.CommandCode); err != nil || !strings.Contains(out.String(), "ok") || strings.Contains(out.String(), "omit") {
		t.Fatal(err, out.String())
	}
}

func TestOpenCodeSession(t *testing.T) {
	ids := make(chan string, 3)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ids <- req.Header.Get("x-opencode-session")
		if req.Header.Get("x-opencode-session") == "" {
			http.Error(w, "missing x-opencode-session", 400)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer s.Close()
	r := Runner{Dir: t.TempDir(), Session: "thread", Profiles: map[string]config.Profile{config.OpenCode: config.Profile{Key: "dummy", URL: s.URL}}, Client: s.Client(), Limits: testLimits}
	for _, id := range []string{"review", "review", "test"} {
		_, err := r.call(t.Context(), Job{Provider: config.OpenCode, ID: id, Model: "deepseek-v4.1-flash", Messages: []Message{{"user", "test"}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	a, b, c := <-ids, <-ids, <-ids
	if a == "" || a != b || a == c {
		t.Fatal("unstable or shared conversation identifier")
	}
}

func TestProviderError(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"error":{"message":"missing x-opencode-session SECRET"}}`, "session header"},
		{`{"error":{"code":"session_id_required","message":"SECRET"}}`, "session header"},
		{"privacy settings SECRET", "allowed regions"},
		{"SECRET", "HTTP 400"},
	} {
		res := &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(tc.body))}
		err := providerError(config.OpenCode, res).Error()
		if !strings.Contains(err, tc.want) || strings.Contains(err, "SECRET") {
			t.Fatal(err)
		}
	}
}
