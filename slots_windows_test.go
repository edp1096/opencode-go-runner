//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type acquiredSlot struct {
	release func()
	err     error
}

func TestWindowsNamedKernelSlots(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "regular-file")
	if err := os.WriteFile(dir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}

	lim := limits{global: 72, session: 24}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// 24 concurrent acquisitions in one session; the 25th must time out.
	{
		results := make(chan acquiredSlot, 24)
		for i := 0; i < 24; i++ {
			go func() {
				rel, err := lim.acquire(ctx, dir, "per-session")
				results <- acquiredSlot{rel, err}
			}()
		}
		var rels []func()
		for i := 0; i < 24; i++ {
			r := <-results
			if r.err != nil {
				t.Fatal(r.err)
			}
			rels = append(rels, r.release)
		}
		short, stop := context.WithTimeout(ctx, 200*time.Millisecond)
		defer stop()
		if rel, err := lim.acquire(short, dir, "per-session"); err != context.DeadlineExceeded {
			if rel != nil {
				rel()
			}
			t.Fatalf("25th per-session acquire: %v", err)
		}
		for _, rel := range rels {
			rel()
		}
	}

	// Three sessions x 24 = 72 global slots saturated; the 73rd must time out.
	{
		results := make(chan acquiredSlot, 72)
		for _, session := range []string{"A", "B", "C"} {
			for i := 0; i < 24; i++ {
				go func(s string) {
					rel, err := lim.acquire(ctx, dir, s)
					results <- acquiredSlot{rel, err}
				}(session)
			}
		}
		var rels []func()
		for i := 0; i < 72; i++ {
			r := <-results
			if r.err != nil {
				t.Fatal(r.err)
			}
			rels = append(rels, r.release)
		}
		short, stop := context.WithTimeout(ctx, 200*time.Millisecond)
		defer stop()
		if rel, err := lim.acquire(short, dir, "D"); err != context.DeadlineExceeded {
			if rel != nil {
				rel()
			}
			t.Fatalf("73rd global acquire: %v", err)
		}
		for _, rel := range rels {
			rel()
		}
	}
}
