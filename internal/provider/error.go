package provider

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ErrContextLimit marks provider errors caused by exceeding a context limit.
var ErrContextLimit = errors.New("check context limit")

var rateLimitPatterns = []string{"rate_limit", "rate limit", "too many requests", "too many tokens per minute"}

func containsAny(text string, patterns []string) bool {
	for _, pattern := range patterns {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	return false
}

func contextLimitStatus(status int) bool {
	return status == http.StatusBadRequest ||
		status == http.StatusRequestEntityTooLarge ||
		status == http.StatusUnprocessableEntity
}

// Raw provider messages may echo credentials or source code.
func providerError(provider string, res *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	text := strings.ToLower(string(body))
	msg := fmt.Sprintf("%s HTTP %d", provider, res.StatusCode)
	for _, rule := range []struct {
		patterns []string
		reason   string
	}{
		{[]string{"x-opencode-session", "commandcode-session-id", "session id", "session_id", "session header"}, "check the required conversation session header"},
		{[]string{"user-agent", "user agent", "unsupported client"}, "check client identification"},
		{[]string{"region", "privacy setting", "data retention", "geographic"}, "check workspace privacy and allowed regions"},
		{[]string{"invalid_api_key", "invalid api key", "authentication_error", "unauthorized"}, "check API credentials"},
		{[]string{"context_length_exceeded", "context_length", "context window", "too many tokens", "maximum context", "context length", "context_limit"}, "check context limit"},
		{[]string{"insufficient_quota", "insufficient credits", "insufficient balance", "billing", "subscription"}, "check subscription or credit balance"},
		{rateLimitPatterns, "check rate limit"},
		{[]string{"model_not_found", "model not found", "unsupported model", "model is not available", "model is not supported", "invalid model", "model_not_supported"}, "check model ID and access"},
		{[]string{"invalid_request", "invalid request"}, "check request parameters"},
	} {
		for _, pattern := range rule.patterns {
			if strings.Contains(text, pattern) {
				sanitized := msg + ": " + rule.reason
				if rule.reason == "check context limit" && contextLimitStatus(res.StatusCode) && !containsAny(text, rateLimitPatterns) {
					return fmt.Errorf("%s: %w", msg, ErrContextLimit)
				}
				return errors.New(sanitized)
			}
		}
	}
	return errors.New(msg)
}
