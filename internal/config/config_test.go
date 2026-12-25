package config

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"opencode-go-runner/internal/slots"
)

func TestConfig(t *testing.T) {
	path := t.TempDir() + "/config.ini"
	data := "\uFEFF[api]\r\n; comment\nkey = fake=secret#1\nmodel = test\ntimeout_seconds = 21\n[workers]\nmax_global = 3\nmax_per_session = 2\n"
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(data)
	cfg, err := Load(path)
	if err != nil || cfg.Profiles[OpenCode].Key != "fake=secret#1" || cfg.Profiles[OpenCode].Model != "test" || cfg.Timeout != 21*time.Second || cfg.Limits != (slots.Limits{Global: 3, Session: 2}) {
		t.Fatal("settings not loaded", err)
	}
	dir := t.TempDir()
	for i, group := range []string{"a", "a", "a"} {
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		release, err := cfg.Acquire(ctx, dir, group)
		cancel()
		if release != nil {
			defer release()
		}
		if i == 2 {
			if err != context.DeadlineExceeded {
				t.Fatal("session limit")
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	unlock, err := cfg.Acquire(t.Context(), dir, "b")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if release, err := cfg.Acquire(ctx, dir, "c"); err != context.DeadlineExceeded {
		if release != nil {
			release()
		}
		t.Fatal("global limit")
	}
	for _, s := range []string{data + "max_global=4", data + "bad=secret", strings.Replace(data, "= 2\n", "= 4\n", 1), strings.Replace(data, "= 21", "= 0", 1)} {
		write(s)
		if _, err := Load(path); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("expected safe error")
		}
	}
}
