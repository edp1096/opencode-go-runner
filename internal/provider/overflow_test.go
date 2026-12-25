package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"opencode-go-runner/internal/config"
)

func TestOverflowRetry(t *testing.T) {
	partial := strings.Repeat("가나다라마", 100)
	const user, rest = "질문: 계속 써 줘", "끝"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n := calls.Add(1)
		var body struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
			return
		}
		kept := false
		for _, m := range body.Messages {
			kept = kept || m.Role == "user" && m.Content == user
		}
		if !kept {
			t.Errorf("call %d: user input changed", n)
		}
		switch n {
		case 1:
			reply(w, partial, "length")
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"context_length_exceeded","code":"context_length_exceeded"}}`)
		case 3:
			short := ""
			for _, m := range body.Messages {
				c := m.Content
				if c != user && c != "" && len(c) < len(partial) && strings.HasSuffix(partial, c) && utf8.ValidString(c) {
					short = c
				}
			}
			if short == "" {
				t.Error("call 3: missing shorter UTF-8-safe suffix of partial")
			}
			reply(w, rest, "stop")
		default:
			t.Errorf("unexpected call %d", n)
		}
	}))
	defer srv.Close()
	r := Runner{Dir: t.TempDir(), Session: "s", Profiles: map[string]config.Profile{config.OpenCode: {URL: srv.URL, Key: "k"}}, Client: srv.Client(), Limits: testLimits, MaxSteps: 6, MaxTokens: 100000}
	out, err := r.call(context.Background(), Job{Provider: config.OpenCode, ID: "1", Model: "m", Messages: []Message{{Role: "user", Content: user}}})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if calls.Load() != 3 || out != partial+rest {
		t.Fatalf("calls=%d out=%d", calls.Load(), len(out))
	}
}

func reply(w http.ResponseWriter, content, reason string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}, "finish_reason": reason}}})
}
