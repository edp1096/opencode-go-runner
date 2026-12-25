package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/provider"
)

const (
	agentFailedCommandMagic      = "agent-failed-command-test-magic"
	agentFailedCommandStdout     = "failed-command-stdout-marker"
	agentFailedCommandDiagnostic = "failed-command-diagnostic-marker"
)

func TestAgentFailedCommandHelper(t *testing.T) {
	marked := false
	for _, arg := range os.Args[1:] {
		if arg == agentFailedCommandMagic {
			marked = true
			break
		}
	}
	if !marked {
		return
	}
	fmt.Fprintln(os.Stdout, agentFailedCommandStdout)
	fmt.Fprintln(os.Stderr, agentFailedCommandDiagnostic)
	os.Exit(1)
}

func TestAgentFailedCommandOutputReachesNextTurn(t *testing.T) {
	isolateAgentCache(t)

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	command := []string{
		exe,
		"-test.run=^TestAgentFailedCommandHelper$",
		"--",
		agentFailedCommandMagic,
	}

	var mu sync.Mutex
	var requests [][]byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}

		mu.Lock()
		requests = append(requests, append([]byte(nil), body...))
		turn := len(requests)
		mu.Unlock()

		switch turn {
		case 1:
			writeAgentReply(w, "failed-command-call", "run_command", `{"name":"fail"}`, "")
		case 2:
			writeAgentReply(w, "final-reply", "", "", "Completed")
		default:
			http.Error(w, "unexpected model turn", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	r := newAgentTestRunner(t, srv)
	workspace := t.TempDir()

	job := Job{
		Job: provider.Job{
			Provider: config.OpenCode,
			ID:       "failed-command-output",
			Model:    "test-model",
			Messages: []provider.Message{{
				Role:    "user",
				Content: "Run the trusted failing command and report the result.",
			}},
		},
		Commands: map[string][]string{
			"fail": command,
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	got := r.runAgent(ctx, job, Options{
		Workspace: workspace,
		Steps:     4,
		Tokens:    100000,
		Timeout:   10 * time.Second,
	})
	if got.Error != "" {
		t.Fatalf("runAgent error: %s", got.Error)
	}
	if got.Steps < 2 {
		t.Fatalf("runAgent steps = %d, want at least 2", got.Steps)
	}

	mu.Lock()
	captured := append([][]byte(nil), requests...)
	mu.Unlock()
	if len(captured) != 2 {
		t.Fatalf("model calls = %d, want 2", len(captured))
	}

	var nextRequest struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(captured[1], &nextRequest); err != nil {
		t.Fatalf("decode second model request: %v", err)
	}

	var toolOutput strings.Builder
	for _, msg := range nextRequest.Messages {
		if msg.Role == "tool" {
			toolOutput.WriteString(msg.Content)
			toolOutput.WriteByte('\n')
		}
	}
	output := toolOutput.String()

	if !strings.Contains(output, agentFailedCommandStdout) {
		t.Errorf("next turn tool output missing failed command stdout %q: %q", agentFailedCommandStdout, output)
	}
	if !strings.Contains(output, agentFailedCommandDiagnostic) {
		t.Errorf("next turn tool output missing failed command diagnostic %q: %q", agentFailedCommandDiagnostic, output)
	}
}
