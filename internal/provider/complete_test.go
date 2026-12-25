package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"opencode-go-runner/internal/config"
)

func newCompleteTestRunner(t *testing.T, server *httptest.Server, steps, tokens int) Runner {
	t.Helper()
	return Runner{
		Dir:       t.TempDir(),
		Session:   "complete-test",
		Profiles:  map[string]config.Profile{config.OpenCode: {Key: "fake", URL: server.URL}},
		Client:    server.Client(),
		Limits:    testLimits,
		MaxSteps:  steps,
		MaxTokens: tokens,
	}
}

func completeTestJob() Job {
	return Job{
		Provider: config.OpenCode,
		ID:       "plain",
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "say hello"}},
	}
}

func TestPlainChatMultipleLengthThenStop(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake" {
			t.Error("missing authorization")
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for key := range body {
			if strings.Contains(strings.ToLower(key), "max") {
				t.Errorf("plain chat request contains cap %q", key)
			}
		}
		for _, key := range []string{"model", "messages", "stream"} {
			if _, ok := body[key]; !ok {
				t.Errorf("plain chat request missing %q", key)
			}
		}
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		content, finish := "o", "stop"
		switch n {
		case 1:
			content, finish = "he", "length"
		case 2:
			content, finish = "ll", "length"
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":%q}]}`, content, finish)
	}))
	defer server.Close()

	r := newCompleteTestRunner(t, server, 3, 1<<20)
	answer, err := r.call(t.Context(), completeTestJob())
	if err != nil || answer != "hello" {
		t.Fatalf("call = %q, %v; want %q", answer, err, "hello")
	}
	mu.Lock()
	got := attempts
	mu.Unlock()
	if got != 3 {
		t.Fatalf("attempts = %d; want 3", got)
	}
}

func TestPlainChatStepLimit(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		mu.Unlock()
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"length"}]}`)
	}))
	defer server.Close()

	r := newCompleteTestRunner(t, server, 2, 1<<20)
	if _, err := r.call(t.Context(), completeTestJob()); err == nil {
		t.Fatal("expected step limit error")
	}
	mu.Lock()
	got := attempts
	mu.Unlock()
	if got != 2 {
		t.Fatalf("attempts = %d; want 2", got)
	}
}

func TestPlainChatTokenLimit(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		mu.Unlock()
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"length"}]}`)
	}))
	defer server.Close()

	const maxSteps = 50
	r := newCompleteTestRunner(t, server, maxSteps, 1)
	if _, err := r.call(t.Context(), completeTestJob()); err == nil {
		t.Fatal("expected token limit error")
	}
	mu.Lock()
	got := attempts
	mu.Unlock()
	if got == 0 || got >= maxSteps {
		t.Fatalf("attempts = %d; token limit did not stop early (max steps %d)", got, maxSteps)
	}
}

func TestPlainChatZeroBudgetDisablesRetry(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		mu.Unlock()
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"length"}]}`)
	}))
	defer server.Close()

	r := newCompleteTestRunner(t, server, 0, 0)
	if _, err := r.call(t.Context(), completeTestJob()); err == nil {
		t.Fatal("expected error on length without retry budget")
	}
	mu.Lock()
	got := attempts
	mu.Unlock()
	if got != 1 {
		t.Fatalf("attempts = %d; want 1", got)
	}
}
