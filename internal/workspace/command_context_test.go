package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommandContextHelperProcess(t *testing.T) {
	marker := -1
	for i, a := range os.Args {
		if a == "--" {
			marker = i
			break
		}
	}
	if marker < 0 || marker+1 >= len(os.Args) {
		return
	}
	switch os.Args[marker+1] {
	case "inspect":
		wd, err := os.Getwd()
		if err != nil {
			os.Exit(2)
		}
		_, secret := os.LookupEnv("COMMAND_CONTEXT_SECRET")
		fmt.Printf("cwd=%s\nsecret=%t\n", wd, secret)
		os.Exit(0)
	case "sleep":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
}

func TestCommandContextCwdAndEnv(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	t.Setenv("COMMAND_CONTEXT_SECRET", "fake-secret")
	env := &Env{Root: root, Spec: Access{Commands: map[string][]string{
		"inspect": {exe, "-test.run=TestCommandContextHelperProcess", "--", "inspect"},
	}}}
	out, err := env.command(context.Background(), "inspect")
	if err != nil {
		t.Fatalf("command: %v", err)
	}

	var gotCwd string
	secret := false
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		switch {
		case strings.HasPrefix(line, "cwd="):
			gotCwd = strings.TrimPrefix(line, "cwd=")
		case strings.HasPrefix(line, "secret="):
			secret = line == "secret=true"
		}
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := filepath.EvalSymlinks(gotCwd)
	if err != nil || got != want {
		t.Fatalf("cwd mismatch: got %q (resolved %q) want %q", gotCwd, got, want)
	}
	if secret {
		t.Fatalf("fake secret env leaked to command: %q", out)
	}
}

func TestCommandContextDeadlineInterrupts(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	env := &Env{Root: root, Spec: Access{Commands: map[string][]string{
		"sleep": {exe, "-test.run=TestCommandContextHelperProcess", "--", "sleep"},
	}}}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := env.command(ctx, "sleep")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("timed-out command succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("command not interrupted within 3 seconds")
	}
}
