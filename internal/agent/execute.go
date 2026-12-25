package agent

import (
	"context"
	"encoding/json"
	"strings"

	"opencode-go-runner/internal/workspace"
)

func executeTool(ctx context.Context, env *workspace.Env, call toolCall) json.RawMessage {
	out, toolErr := env.Execute(ctx, call)
	if toolErr != nil {
		msg := "error: " + safeToolError(toolErr)
		if out != "" {
			out = clipToolOutput(out, 16*1024-len(msg)-1) + "\n" + msg
		} else {
			out = clipToolOutput(msg, 16*1024)
		}
	} else if out == "" && call.Function.Name != "read_file" {
		out = "OK"
	}
	return toolMessage(call.ID, out)
}

func cutToolError(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n == 1 {
		return string(r[:1])
	}
	return string(r[:n-1]) + "…"
}

func clipToolOutput(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func safeToolError(err error) string {
	msg := "agent failed"
	if err != nil {
		if s := strings.TrimSpace(err.Error()); s != "" {
			msg = s
		}
	}
	return cutToolError(msg, 1024)
}
