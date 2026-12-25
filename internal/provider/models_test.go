package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"opencode-go-runner/internal/config"
)

func TestModels(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		ok   bool
	}{
		{200, `{"data":[{"id":"z","type":"chat","name":"Zulu"},{"id":"excluded","type":"embedding"},{"id":"a","name":"Alpha","type":"chat"}]}`, true},
		{200, `{"data":[]}`, false}, {200, "bad", false}, {503, "down", false},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected request")
			}
			w.WriteHeader(tc.code)
			io.WriteString(w, tc.body)
		}))
		var out strings.Builder
		err := listModels(&out, s.URL, config.OpenCode)
		s.Close()
		if (err == nil) != tc.ok {
			t.Fatalf("unexpected status: %v", err)
		}
		if tc.ok && strings.Join(strings.Fields(out.String()), " ") != "MODEL ID (config.ini) NAME a Alpha z Zulu" {
			t.Fatal(out.String())
		}
	}
}
