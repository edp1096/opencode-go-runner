package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"opencode-go-runner/internal/checkpoint"
	"opencode-go-runner/internal/workspace"
)

func pendingState(t *testing.T, call toolCall, results []json.RawMessage, inFlight string) *agentState {
	t.Helper()
	msg, err := json.Marshal(struct {
		Role      string     `json:"role"`
		ToolCalls []toolCall `json:"tool_calls"`
	}{"assistant", []toolCall{call}})
	if err != nil {
		t.Fatal(err)
	}
	return &agentState{Pending: &checkpoint.Pending{Message: msg, Results: results, InFlight: inFlight}}
}

func testCall(id, name, args string) toolCall {
	var c toolCall
	c.ID, c.Type = id, "function"
	c.Function.Name, c.Function.Arguments = name, args
	return c
}

func testEnv(t *testing.T, dir string) *workspace.Env {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return &workspace.Env{Root: root, Versions: map[string]string{}}
}

func TestPendingMarkerHelper(t *testing.T) {
	args := os.Args
	if len(args) < 2 || args[len(args)-2] != "--" || filepath.Base(args[len(args)-1]) != "marker" {
		return
	}
	if err := os.WriteFile(args[len(args)-1], []byte("executed"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPendingInFlightUncertainWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	env := testEnv(t, dir)
	env.Spec.Write = []string{"out"}
	out := filepath.Join(dir, "out")
	if err := os.WriteFile(out, []byte("ORIGINAL"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	validArgs := `{"path":"out"}`
	if _, err := env.Execute(ctx, testCall("read", "read_file", validArgs)); err != nil {
		t.Fatal(err)
	}
	call := testCall("w1", "write_file", `{"path":"out","content":"x"}`)
	st := pendingState(t, call, nil, "w1")
	if err := saveState(path, st); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r Runner
	if err := r.drainPending(context.Background(), "run", path, st, env); err == nil {
		t.Fatal("expected uncertain in-flight error")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || st.Pending == nil || st.Pending.InFlight != "w1" || len(st.Pending.Results) != 0 {
		t.Fatal("state changed on uncertain in-flight error")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ORIGINAL" {
		t.Fatal("uncertain write modified file")
	}
}

func TestPendingCompletedPrefixReused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	env := testEnv(t, dir)
	marker := filepath.Join(dir, "marker")
	env.Spec.Commands = map[string][]string{}
	env.Spec.Commands["marker"] = []string{os.Args[0], "-test.run=^TestPendingMarkerHelper$", "--", marker}
	call := testCall("c1", "run_command", `{"name":"marker"}`)
	result := toolMessage("c1", "cached result")
	st := pendingState(t, call, []json.RawMessage{result}, "")
	if err := saveState(path, st); err != nil {
		t.Fatal(err)
	}
	var r Runner
	if err := r.drainPending(context.Background(), "run", path, st, env); err != nil {
		t.Fatal(err)
	}
	if st.Pending != nil {
		t.Fatal("pending was not drained")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("cached result")) {
		t.Fatal("completed result was not reused")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("completed command was executed")
	}
}
