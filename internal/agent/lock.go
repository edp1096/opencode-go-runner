package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"opencode-go-runner/internal/slots"
)

func agentLock(ctx context.Context, workspace string, j Job) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	base, err := filepath.Abs(workspace)
	if err != nil {
		base = filepath.Clean(workspace)
	}
	base = agentLockResolve(base)

	lockRoot, err := agentLockRoot()
	if err != nil {
		return nil, err
	}

	groups := agentLockGroups(base, j)
	var handles []func()
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		for i := len(handles) - 1; i >= 0; i-- {
			handles[i]()
		}
		handles = nil
	}

	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		h, err := slots.TrySlot(lockRoot, group, 1)
		if err != nil {
			if h != nil {
				h.Close()
			}
			release()
			return nil, err
		}
		if h == nil {
			release()
			return nil, errors.New("agent workspace is busy")
		}
		handle := h
		handles = append(handles, func() { handle.Close() })
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func agentLockRoot() (string, error) {
	if runtime.GOOS == "windows" {
		return "opencode-go-runner/agent-locks", nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "opencode-go-runner", "locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

func agentLockGroups(base string, j Job) []string {
	set := make(map[string]struct{}, len(j.Write)+1)
	add := func(key string) {
		sum := sha256.Sum256([]byte(key))
		set[hex.EncodeToString(sum[:])] = struct{}{}
	}

	add("job\x00" + strings.ToLower(base) + "\x00" + j.ID)
	for _, rel := range j.Write {
		p := filepath.Join(base, filepath.FromSlash(rel))
		p = agentLockResolve(p)
		add("path\x00" + strings.ToLower(filepath.Clean(p)))
	}

	groups := make([]string, 0, len(set))
	for group := range set {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	return groups
}

func agentLockResolve(path string) string {
	path = filepath.Clean(path)
	cur := path
	var tail []string
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return filepath.Clean(real)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return path
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}
