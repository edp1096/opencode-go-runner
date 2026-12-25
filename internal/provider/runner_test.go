package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/slots"
)

var testLimits = slots.Limits{Global: 12, Session: 6}

func TestChild(t *testing.T) {
	dir := os.Getenv("RUNNER_TEST_DIR")
	if dir == "" {
		t.Skip()
	}
	session := os.Getenv("RUNNER_TEST_GROUP")
	if session == "kill" {
		for range testLimits.Session {
			unlock, err := testLimits.Acquire(t.Context(), dir, session)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
		}
		if err := os.WriteFile(dir+"/ready", nil, 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	r := Runner{Dir: dir, Session: session, Profiles: map[string]config.Profile{config.OpenCode: {Key: "fake", URL: os.Getenv("RUNNER_TEST_URL")}}, Client: http.DefaultClient, Limits: testLimits}
	jobs := make([]Job, 9)
	for i := range jobs {
		jobs[i] = Job{config.OpenCode, fmt.Sprint(i), session, []Message{{"user", fmt.Sprint(i)}}}
	}
	for i, v := range r.Batch(t.Context(), jobs) {
		if v.Error != "" || v.Text != fmt.Sprint(i) {
			t.Fatal(v)
		}
	}
}
func child(ctx context.Context, dir, session, url string) *exec.Cmd {
	c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChild$")
	c.Env = append(os.Environ(), "RUNNER_TEST_DIR="+dir, "RUNNER_TEST_GROUP="+session, "RUNNER_TEST_URL="+url)
	return c
}
func TestParallel(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var mu sync.Mutex
	active := map[string]int{}
	total, peak, per, done := 0, 0, 0, 0
	gate := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var j Job
		if r.Header.Get("Authorization") != "Bearer fake" || json.NewDecoder(r.Body).Decode(&j) != nil || len(j.Messages) != 1 {
			t.Error("request")
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		total++
		active[j.Model]++
		peak = max(peak, total)
		per = max(per, active[j.Model])
		if total == 12 && done == 0 {
			select {
			case <-gate:
			default:
				close(gate)
			}
		}
		mu.Unlock()
		select {
		case <-gate:
		case <-ctx.Done():
			return
		}
		time.Sleep(120 * time.Millisecond)
		mu.Lock()
		total--
		active[j.Model]--
		done++
		mu.Unlock()
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, j.Messages[0].Content)
	}))
	defer server.Close()
	var wg sync.WaitGroup
	for _, s := range []string{"A", "A", "B", "B", "C"} {
		wg.Go(func() {
			if b, err := child(ctx, dir, s, server.URL).CombinedOutput(); err != nil {
				t.Errorf("%v %s", err, b)
			}
		})
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	t.Logf("global=%d perSession=%d completed=%d", peak, per, done)
	if peak != 12 || per > 6 || done != 45 {
		t.Fail()
	}
}
func TestRecovery(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	c := child(ctx, dir, "kill", "")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	for {
		if _, err := os.Stat(dir + "/ready"); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(20 * time.Millisecond)
	}
	short, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	if unlock, err := testLimits.Acquire(short, dir, "kill"); err != context.DeadlineExceeded {
		if unlock != nil {
			unlock()
		}
		t.Fatal(err)
	}
	if err := c.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		group := "kill"
		if i >= 6 {
			group = "other"
		}
		release, err := testLimits.Acquire(ctx, dir, group)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
}
func TestValidation(t *testing.T) {
	cfg := config.Config{Provider: config.OpenCode, Profiles: map[string]config.Profile{config.OpenCode: {Model: "m"}}}
	for _, s := range []string{"[]", "{}", "[{}]", `[{"id":"a","messages":[{"role":"user","content":"go"}],"file":"secret"}]`} {
		if _, err := ReadJobs(strings.NewReader(s), cfg); err == nil {
			t.Fatal(s)
		}
	}
	jobs, err := ReadJobs(strings.NewReader(`[{"id":"a","messages":[{"role":"user","content":"한글"}]}]`), cfg)
	if err != nil || jobs[0].Model != "m" {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "secret", 429) }))
	defer server.Close()
	_, err = (Runner{Dir: t.TempDir(), Session: "a", Profiles: map[string]config.Profile{config.OpenCode: {Key: "test", URL: server.URL}}, Client: http.DefaultClient, Limits: testLimits}).call(t.Context(), jobs[0])
	if err == nil || err.Error() != "opencode HTTP 429" {
		t.Fatal(err)
	}
}
