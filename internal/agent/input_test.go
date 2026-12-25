package agent

import (
	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/provider"
	"strings"
	"testing"
)

func readAgentsTestCfg() config.Config {
	return config.Config{
		Provider: "test",
		Profiles: map[string]config.Profile{
			"test": {Model: "default-model"},
		},
	}
}

func readAgentsTestJob() Job {
	return Job{
		Job: provider.Job{
			Provider: "test",
			ID:       "agent-1",
			Model:    "m",
			Messages: []provider.Message{{Role: "user", Content: "do it"}},
		},
		Read:     []string{"src/main.go"},
		Write:    []string{"src/main.go"},
		Commands: map[string][]string{"test": []string{"go", "test", "./..."}},
		Resume:   true,
	}
}

func TestReadAgentsOwnValidation(t *testing.T) {
	base := readAgentsTestJob()
	if err := validateAgent(base); err != nil {
		t.Fatalf("valid agent rejected: %v", err)
	}

	badPaths := []struct {
		name, path string
	}{
		{"empty", ""},
		{"absolute", "/etc/passwd"},
		{"parent", "../secret"},
		{"nested_parent", "src/../../secret"},
		{"dot", "."},
		{"dotdot", ".."},
		{"leading_dot", "./src/main.go"},
		{"unclean_slash", "src//main.go"},
		{"trailing_slash", "src/"},
		{"backslash", `src\main.go`},
	}
	for _, tc := range badPaths {
		t.Run("read_"+tc.name, func(t *testing.T) {
			j := base
			j.Read = []string{tc.path}
			if err := validateAgent(j); err == nil {
				t.Fatalf("read path %q accepted", tc.path)
			}
		})
	}

	for _, tc := range []struct {
		name, path string
	}{
		{"absolute", "/tmp/out"},
		{"parent", "../out"},
		{"backslash", `dir\out`},
	} {
		t.Run("write_"+tc.name, func(t *testing.T) {
			j := base
			j.Write = []string{tc.path}
			if err := validateAgent(j); err == nil {
				t.Fatalf("write path %q accepted", tc.path)
			}
		})
	}

	badCommands := []struct {
		name string
		cmds map[string][]string
	}{
		{"empty_name", map[string][]string{"": []string{"echo"}}},
		{"empty_argv", map[string][]string{"echo": []string{}}},
		{"empty_executable", map[string][]string{"echo": []string{""}}},
	}
	for _, tc := range badCommands {
		t.Run("command_"+tc.name, func(t *testing.T) {
			j := base
			j.Commands = tc.cmds
			if err := validateAgent(j); err == nil {
				t.Fatalf("invalid command %q accepted", tc.name)
			}
		})
	}
}

func TestReadAgentsOwnParseAndArgvPreservation(t *testing.T) {
	input := `[{
		"id":"a1",
		"messages":[{"role":"user","content":"do it"}],
		"read":["in.txt"],
		"write":["in.txt"],
		"commands":{"echo":["printf","%s","hello; touch /tmp/agent-pwn"]},
		"resume":true
	}]`
	jobs, err := ReadJobs(strings.NewReader(input), readAgentsTestCfg())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	j := jobs[0]
	if j.ID != "a1" || j.Provider != "test" || j.Model != "default-model" {
		t.Fatalf("defaults or identity wrong: %+v", j.Job)
	}
	if !j.Resume {
		t.Fatal("resume lost")
	}
	argv := j.Commands["echo"]
	if len(argv) != 3 || argv[2] != "hello; touch /tmp/agent-pwn" {
		t.Fatalf("argv changed or split: %q", argv)
	}
}

func TestReadAgentsOwnRejectMalformedAndInjected(t *testing.T) {
	valid := `{"id":"a","provider":"test","model":"m","messages":[{"role":"user","content":"hi"}],"read":["a.txt"]}`
	cases := []struct {
		name, input string
	}{
		{"empty_array", `[]`},
		{"trailing_value", "[" + valid + "] []"},
		{"unknown_field", `[{"id":"a","provider":"test","model":"m","messages":[{"role":"user","content":"hi"}],"shell":true}]`},
		{"unknown_nested_field", `[{"id":"a","provider":"test","model":"m","messages":[{"role":"user","content":"hi","tool_calls":[]}]}]`},
		{"unknown_provider", `[{"id":"a","provider":"missing","model":"m","messages":[{"role":"user","content":"hi"}]}]`},
		{"duplicate_id", "[" + valid + "," + valid + "]"},
		{"invalid_role", `[{"id":"a","provider":"test","model":"m","messages":[{"role":"tool","content":"hi"}]}]`},
		{"blank_message", `[{"id":"a","provider":"test","model":"m","messages":[{"role":"user","content":"   "}]}]`},
		{"read_traversal", `[{"id":"a","provider":"test","model":"m","messages":[{"role":"user","content":"hi"}],"read":["../secret"]}]`},
		{"write_traversal", `[{"id":"a","provider":"test","model":"m","messages":[{"role":"user","content":"hi"}],"read":["ok.txt"],"write":["../out"]}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ReadJobs(strings.NewReader(tc.input), readAgentsTestCfg()); err == nil {
				t.Fatalf("input accepted: %s", tc.input)
			}
		})
	}
}
