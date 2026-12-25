package workspace

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestAgentCommandHelperProcess(t *testing.T) {
	args := os.Args
	found := false
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			found = true
			break
		}
	}
	if !found {
		return
	}
	if len(args) > 0 && args[0] == "__exit7" {
		os.Exit(7)
	}
	fmt.Fprint(os.Stdout, strings.Join(args, "|"))
	os.Exit(0)
}

func TestAgentCommandExactArgv(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{
		exe,
		"-test.run=TestAgentCommandHelperProcess",
		"--",
		"a b",
		"$AGENT_COMMAND_HELPER",
		";echo pwn",
		"$(printf x)",
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	env := &Env{Root: root, Spec: Access{Commands: map[string][]string{"probe": argv}}}
	got, err := env.command(context.Background(), "probe")
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	want := "a b|$AGENT_COMMAND_HELPER|;echo pwn|$(printf x)"
	if strings.TrimSpace(got) != want {
		t.Fatalf("argv not exact: got %q want %q", got, want)
	}
}

func TestAgentCommandRejectsUnknownAndFailure(t *testing.T) {
	ctx := context.Background()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	env := &Env{Root: root, Spec: Access{Commands: map[string][]string{}}}
	if _, err := env.command(ctx, "missing"); err == nil {
		t.Fatal("unknown command was accepted")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env = &Env{Root: root, Spec: Access{Commands: map[string][]string{
		"fail": {exe, "-test.run=TestAgentCommandHelperProcess", "--", "__exit7"},
	}}}
	if _, err := env.command(ctx, "fail"); err == nil {
		t.Fatal("nonzero command status was ignored")
	}
}

func TestAgentExecuteStrictArgs(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	f, err := root.Create("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("ok")); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	env := &Env{
		Root:     root,
		Spec:     Access{Read: []string{"a.txt"}},
		Versions: map[string]string{},
	}

	got, err := env.Execute(context.Background(), testToolCall("read_file", `{"path":"a.txt"}`))
	if err != nil {
		t.Fatalf("valid read_file: %v", err)
	}
	if !strings.Contains(got, "ok") {
		t.Fatalf("valid read_file output %q", got)
	}

	cases := []struct {
		name string
		tool string
		args string
	}{
		{"unknown tool", "no_such_tool", `{}`},
		{"malformed json", "read_file", `{"path":`},
		{"trailing data", "read_file", `{"path":"a.txt"} {}`},
		{"unknown field", "read_file", `{"path":"a.txt","extra":"x"}`},
		{"wrong type", "read_file", `{"path":123}`},
		{"not an object", "read_file", `[]`},
		{"missing path", "read_file", `{}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := env.Execute(context.Background(), testToolCall(tc.tool, tc.args)); err == nil {
				t.Fatalf("accepted invalid tool arguments: %s %s", tc.tool, tc.args)
			}
		})
	}
}

func testToolCall(name, args string) Call {
	var c Call
	c.ID = "test"
	c.Type = "function"
	c.Function.Name = name
	c.Function.Arguments = args
	return c
}
