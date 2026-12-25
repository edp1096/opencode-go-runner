package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"opencode-go-runner/internal/provider"
)

func alsJob(id string) Job {
	return Job{
		Job: provider.Job{
			ID:       id,
			Model:    "test-model",
			Messages: []provider.Message{{Role: "user", Content: "hello"}},
		},
	}
}

func alsIsolateCache(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("LocalAppData", root)
	return root
}

func alsCompact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("invalid raw json %q: %v", raw, err)
	}
	return buf.String()
}

func TestAgentLockDuplicateJobFailsFast(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	j := alsJob("agentlock-dup")
	j.Write = []string{"out/a.txt"}

	release, err := agentLock(ctx, ws, j)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if release == nil {
		t.Fatal("agentLock returned nil release")
	}
	if r2, err := agentLock(ctx, ws, j); err == nil {
		r2()
		t.Fatal("second acquire of same job lock succeeded, want fail-fast error")
	}
	release()

	release2, err := agentLock(ctx, ws, j)
	if err != nil {
		t.Fatalf("reacquire after release: %v", err)
	}
	release2()
}

func TestAgentLockSameIDDifferentWritesConflicts(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	j1 := alsJob("agentlock-id")
	j1.Write = []string{"one.txt"}
	j2 := alsJob("agentlock-id")
	j2.Write = []string{"two.txt"}

	release, err := agentLock(ctx, ws, j1)
	if err != nil {
		t.Fatalf("acquire j1: %v", err)
	}
	defer release()
	if r, err := agentLock(ctx, ws, j2); err == nil {
		r()
		t.Fatal("same job id on different write paths must conflict")
	}
}

func TestAgentLockOverlappingWriteConflicts(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	j1 := alsJob("agentlock-w1")
	j1.Write = []string{"shared/file.txt"}
	j2 := alsJob("agentlock-w2")
	j2.Write = []string{"shared/file.txt"}

	release, err := agentLock(ctx, ws, j1)
	if err != nil {
		t.Fatalf("acquire j1: %v", err)
	}
	defer release()
	if r, err := agentLock(ctx, ws, j2); err == nil {
		r()
		t.Fatal("overlapping write path must conflict across job ids")
	}
}

func TestAgentLockIndependentJobsCoexist(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	j1 := alsJob("agentlock-a")
	j1.Write = []string{"a.txt"}
	j2 := alsJob("agentlock-b")
	j2.Write = []string{"b.txt"}

	r1, err := agentLock(ctx, ws, j1)
	if err != nil {
		t.Fatalf("acquire j1: %v", err)
	}
	r2, err := agentLock(ctx, ws, j2)
	if err != nil {
		r1()
		t.Fatalf("independent job lock must not conflict: %v", err)
	}
	r2()
	r1()
}

func TestAgentLockWithoutWritesStillLocksJob(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	j := alsJob("agentlock-nowrites")

	release, err := agentLock(ctx, ws, j)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if r, err := agentLock(ctx, ws, j); err == nil {
		r()
		release()
		t.Fatal("duplicate job id without write paths must conflict")
	}
	release()
}

func TestLoadStateFreshAndDistinctPaths(t *testing.T) {
	alsIsolateCache(t)
	ws := t.TempDir()
	j := alsJob("state-fresh")

	st, path, err := loadState(ws, j)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if st == nil {
		t.Fatal("loadState returned nil state")
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("checkpoint path %q is not absolute", path)
	}
	if len(st.History) != 0 || st.Steps != 0 || st.Tokens != 0 || st.Done || st.Summary != "" {
		t.Fatalf("expected fresh state, got %+v", st)
	}

	_, path2, err := loadState(ws, alsJob("state-fresh-other"))
	if err != nil {
		t.Fatalf("loadState other job: %v", err)
	}
	if filepath.Clean(path2) == filepath.Clean(path) {
		t.Fatal("different job ids share a checkpoint path")
	}
}

func TestSaveLoadStateResumeRoundTrip(t *testing.T) {
	alsIsolateCache(t)
	ws := t.TempDir()
	j := alsJob("state-resume")

	st, path, err := loadState(ws, j)
	if err != nil {
		t.Fatalf("loadState fresh: %v", err)
	}
	st.History = []json.RawMessage{
		json.RawMessage(`{"role":"user","content":"hi"}`),
		json.RawMessage(`{"role":"assistant","content":"working","reasoning_content":"think"}`),
	}
	st.Steps = 3
	st.Tokens = 250
	st.Done = true
	st.Summary = "finished"
	if err := saveState(path, st); err != nil {
		t.Fatalf("saveState: %v", err)
	}

	// Resume=false ignores the existing checkpoint.
	stFresh, _, err := loadState(ws, j)
	if err != nil {
		t.Fatalf("loadState non-resume: %v", err)
	}
	if len(stFresh.History) != 0 || stFresh.Steps != 0 {
		t.Fatalf("non-resume load returned existing state: %+v", stFresh)
	}

	// Resume=true with an identical job (only Resume differs) restores state.
	jr := j
	jr.Resume = true
	st2, path2, err := loadState(ws, jr)
	if err != nil {
		t.Fatalf("loadState resume: %v", err)
	}
	if filepath.Clean(path2) != filepath.Clean(path) {
		t.Fatalf("resume path %q != saved path %q", path2, path)
	}
	if st2.Steps != 3 || st2.Tokens != 250 || !st2.Done || st2.Summary != "finished" {
		t.Fatalf("resumed scalar fields mismatch: %+v", st2)
	}
	if len(st2.History) != 2 {
		t.Fatalf("resumed history length = %d, want 2", len(st2.History))
	}
	for i := range st.History {
		if got, want := alsCompact(t, st2.History[i]), alsCompact(t, st.History[i]); got != want {
			t.Fatalf("history[%d] = %s, want %s", i, got, want)
		}
	}
}

func TestLoadStateResumeRejectsChangedJob(t *testing.T) {
	alsIsolateCache(t)
	ws := t.TempDir()
	j := alsJob("state-mismatch")

	st, path, err := loadState(ws, j)
	if err != nil {
		t.Fatalf("loadState fresh: %v", err)
	}
	st.Steps = 4
	st.Summary = "saved"
	if err := saveState(path, st); err != nil {
		t.Fatalf("saveState: %v", err)
	}

	cases := map[string]func(*Job){
		"messages": func(m *Job) {
			m.Messages = []provider.Message{{Role: "user", Content: "changed prompt"}}
		},
		"model":    func(m *Job) { m.Model = "other-model" },
		"reads":    func(m *Job) { m.Read = []string{"extra.txt"} },
		"writes":   func(m *Job) { m.Write = []string{"new.txt"} },
		"commands": func(m *Job) { m.Commands = map[string][]string{"test": {"go", "test"}} },
	}
	for name, mutate := range cases {
		jm := j
		jm.Resume = true
		mutate(&jm)
		st2, _, err := loadState(ws, jm)
		// A changed job must either error or start fresh; it must never
		// resume the checkpoint written for the original job.
		if err == nil && (len(st2.History) != 0 || st2.Steps != 0 || st2.Summary != "") {
			t.Fatalf("%s: changed job resumed stale checkpoint: %+v", name, st2)
		}
	}
}

func TestSaveStateModeAndOverwrite(t *testing.T) {
	alsIsolateCache(t)
	ws := t.TempDir()
	j := alsJob("state-save")

	st, path, err := loadState(ws, j)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	st.Steps = 1
	st.Tokens = 42
	st.Summary = "first"
	if err := saveState(path, st); err != nil {
		t.Fatalf("saveState: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat checkpoint: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("checkpoint mode = %o, want 0600", info.Mode().Perm())
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read checkpoint: %v", err)
	}
	var disk agentState
	if err := json.Unmarshal(data, &disk); err != nil {
		t.Fatalf("checkpoint is not valid JSON: %v", err)
	}
	if disk.Steps != 1 || disk.Tokens != 42 || disk.Summary != "first" {
		t.Fatalf("checkpoint contents mismatch: %+v", disk)
	}

	st.Steps = 9
	st.Tokens = 420
	st.Summary = "second"
	st.Done = true
	if err := saveState(path, st); err != nil {
		t.Fatalf("saveState overwrite: %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("read checkpoint after overwrite: %v", err)
	}
	disk = agentState{}
	if err := json.Unmarshal(data, &disk); err != nil {
		t.Fatalf("overwritten checkpoint is not valid JSON: %v", err)
	}
	if disk.Steps != 9 || disk.Tokens != 420 || disk.Summary != "second" || !disk.Done {
		t.Fatalf("overwritten checkpoint mismatch: %+v", disk)
	}
}

func TestStateCheckpointsKeyedByWorkspace(t *testing.T) {
	alsIsolateCache(t)
	ws1, ws2 := t.TempDir(), t.TempDir()
	j := alsJob("state-ws")

	_, p1, err := loadState(ws1, j)
	if err != nil {
		t.Fatalf("loadState ws1: %v", err)
	}
	_, p2, err := loadState(ws2, j)
	if err != nil {
		t.Fatalf("loadState ws2: %v", err)
	}
	if filepath.Clean(p1) == filepath.Clean(p2) {
		t.Fatal("same job id in different workspaces shares a checkpoint path")
	}
}
