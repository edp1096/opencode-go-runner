package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"runtime"
	"time"
)

func (l limits) acquire(ctx context.Context, dir, session string) (func(), error) {
	group := fmt.Sprintf("%x", sha256.Sum256([]byte(session)))
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	for ctx.Err() == nil {
		s, err := trySlot(dir, group, l.session)
		if err != nil {
			return nil, err
		}
		if s != nil {
			g, err := trySlot(dir, "global", l.global)
			if err == nil && g != nil {
				return func() { g.Close(); s.Close() }, nil
			}
			s.Close()
			if err != nil {
				return nil, err
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return nil, ctx.Err()
}
