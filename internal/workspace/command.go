package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

const agentCommandLimit = 16 << 10

type agentCommandWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (w *agentCommandWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.mu.Lock()
	defer w.mu.Unlock()
	if remaining := w.limit - w.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		w.buf.Write(p)
	}
	return n, nil
}

func (w *agentCommandWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func agentCommandEnvironment() []string {
	keys := [...]string{
		"HOME", "USERPROFILE", "LOCALAPPDATA",
		"PATH", "PATHEXT",
		"TMPDIR", "TEMP", "TMP",
		"SystemRoot", "WINDIR",
		"GOROOT", "GOPATH", "GOCACHE", "GOMODCACHE",
		"GOENV", "GOTOOLCHAIN", "GOOS", "GOARCH",
	}
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func (e *Env) command(ctx context.Context, name string) (string, error) {
	if e == nil || e.Root == nil {
		return "", errors.New("command: unavailable workspace")
	}
	argv, ok := e.Spec.Commands[name]
	if !ok || len(argv) == 0 || argv[0] == "" {
		return "", fmt.Errorf("command %q is not allowed", name)
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, argv[0], argv[1:]...)
	cmd.Dir = e.Root.Name()
	cmd.Env = agentCommandEnvironment()

	output := &agentCommandWriter{limit: agentCommandLimit}
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.WaitDelay = time.Second

	err := cmd.Run()
	text := output.String()
	if err != nil {
		if ctxErr := cmdCtx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return text, fmt.Errorf("command %q: %w", name, err)
	}
	return text, nil
}
