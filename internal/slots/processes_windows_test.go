//go:build windows

package slots

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type slotTestBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *slotTestBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *slotTestBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func slotTestReady(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

func TestWindowsNamedSlots(t *testing.T) {
	if os.Getenv("RUNNER_WIN_SLOT_CHILD") == "1" {
		lim := Limits{Global: 72, Session: 24}
		releases := make([]func(), 0, 24)
		for range 24 {
			release, err := lim.Acquire(
				t.Context(),
				os.Getenv("RUNNER_WIN_SLOT_DIR"),
				os.Getenv("RUNNER_WIN_SLOT_SESSION"),
			)
			if err != nil {
				t.Fatal(err)
			}
			releases = append(releases, release)
		}
		defer func() {
			for _, release := range releases {
				release()
			}
		}()
		if err := os.WriteFile(os.Getenv("RUNNER_WIN_SLOT_READY"), []byte("ready"), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}

	root := t.TempDir()
	lockPath := filepath.Join(root, "not-a-directory")
	if err := os.WriteFile(lockPath, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	type child struct {
		cmd   *exec.Cmd
		ready string
		out   *slotTestBuffer
	}
	var children [2]child
	var wg sync.WaitGroup
	errs := make(chan error, len(children))

	defer wg.Wait()
	defer cancel()

	for i := range children {
		ready := filepath.Join(root, fmt.Sprintf("ready-%d", i))
		out := new(slotTestBuffer)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWindowsNamedSlots$")
		cmd.Env = append(
			os.Environ(),
			"RUNNER_WIN_SLOT_CHILD=1",
			"RUNNER_WIN_SLOT_DIR="+lockPath,
			"RUNNER_WIN_SLOT_SESSION="+fmt.Sprintf("thread-%d", i),
			"RUNNER_WIN_SLOT_READY="+ready,
		)
		cmd.Dir = t.TempDir()
		cmd.Stdout = out
		cmd.Stderr = out
		children[i] = child{cmd: cmd, ready: ready, out: out}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			errs <- children[index].cmd.Wait()
		}(i)
	}

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case err := <-errs:
			t.Fatalf(
				"child exited before ready: %v\n%s\n%s",
				err,
				children[0].out.String(),
				children[1].out.String(),
			)
		case <-ticker.C:
			if slotTestReady(children[0].ready) && slotTestReady(children[1].ready) {
				cancel()
				wg.Wait()
				return
			}
		case <-ctx.Done():
			t.Fatalf(
				"timeout: %v\n%s\n%s",
				ctx.Err(),
				children[0].out.String(),
				children[1].out.String(),
			)
		}
	}
}
