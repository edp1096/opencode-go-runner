package provider

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestProviderErrorContextLimit(t *testing.T) {
	const secret = "sk-test-secret-do-not-leak"
	cases := []struct {
		name    string
		status  int
		body    string
		isLimit bool
	}{
		{
			name:    "bad request context length",
			status:  http.StatusBadRequest,
			body:    `{"error":{"code":"context_length_exceeded","message":"too many tokens"}}`,
			isLimit: true,
		},
		{
			name:    "unauthorized",
			status:  http.StatusUnauthorized,
			body:    `{"error":{"code":"invalid_api_key","message":"unauthorized"}}`,
			isLimit: false,
		},
		{
			name:    "rate limited",
			status:  http.StatusTooManyRequests,
			body:    `{"error":{"code":"rate_limit_exceeded","message":"too many requests"}}`,
			isLimit: false,
		},
		{
			name:    "other bad request",
			status:  http.StatusBadRequest,
			body:    `{"error":{"code":"invalid_request","message":"invalid request parameters"}}`,
			isLimit: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &http.Response{
				StatusCode: tc.status,
				Body:       io.NopCloser(strings.NewReader(tc.body + " " + secret)),
			}
			err := providerError("test", res)
			if err == nil {
				t.Fatal("providerError returned nil")
			}
			if got := errors.Is(err, ErrContextLimit); got != tc.isLimit {
				t.Fatalf("errors.Is(err, ErrContextLimit) = %v, want %v (err: %v)", got, tc.isLimit, err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked response body secret: %v", err)
			}
		})
	}
}
