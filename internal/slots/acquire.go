package slots

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"runtime"
	"time"
)

type Limits struct{ Global, Session int }

func (l Limits) Acquire(ctx context.Context, dir, session string) (func(), error) {
	group := fmt.Sprintf("%x", sha256.Sum256([]byte(session)))
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	for ctx.Err() == nil {
		s, err := TrySlot(dir, group, l.Session)
		if err != nil {
			return nil, err
		}
		if s != nil {
			g, err := TrySlot(dir, "global", l.Global)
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
