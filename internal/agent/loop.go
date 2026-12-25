package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"opencode-go-runner/internal/provider"
	"opencode-go-runner/internal/recovery"
	"opencode-go-runner/internal/workspace"
	"os"
	"strings"
)

func (r Runner) runAgent(ctx context.Context, j Job, o Options) (res Result) {
	res = Result{Result: provider.Result{Provider: j.Provider, ID: j.ID, Model: j.Model}}
	var st *agentState
	var statePath string
	defer func() {
		if st != nil {
			res.Steps, res.Tokens = st.Steps, st.Tokens
		}
		if statePath != "" {
			res.Log = statePath
		}
	}()
	cut := func(s string, n int) string {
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
	clip := func(s string, n int) string {
		if n <= 0 {
			return ""
		}
		if len(s) <= n {
			return s
		}
		return strings.ToValidUTF8(s[:n], "")
	}
	safe := func(err error) string {
		msg := "agent failed"
		if err != nil {
			if s := strings.TrimSpace(err.Error()); s != "" {
				msg = s
			}
		}
		return cut(msg, 1024)
	}
	fail := func(err error) Result { res.Error = safe(err); res.Text = ""; return res }
	if strings.TrimSpace(o.Workspace) == "" {
		return fail(errors.New("missing agent workspace"))
	}
	if o.Steps <= 0 || o.Tokens <= 0 {
		return fail(errors.New("invalid agent limits"))
	}
	if o.Timeout < 0 {
		return fail(errors.New("invalid agent timeout"))
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	release, err := r.Limits.Acquire(ctx, r.Dir, r.Session)
	if err != nil {
		return fail(fmt.Errorf("agent slot: %w", err))
	}
	defer release()
	root, err := os.OpenRoot(o.Workspace)
	if err != nil {
		return fail(fmt.Errorf("open workspace: %w", err))
	}
	defer root.Close()
	unlock, err := agentLock(ctx, o.Workspace, j)
	if err != nil {
		return fail(fmt.Errorf("agent lock: %w", err))
	}
	if unlock != nil {
		defer unlock()
	}
	st, statePath, err = loadState(o.Workspace, j)
	if err != nil {
		return fail(fmt.Errorf("load checkpoint: %w", err))
	}
	if st == nil || statePath == "" {
		return fail(errors.New("invalid agent checkpoint"))
	}
	persistFail := func(primary error) Result {
		if primary == nil {
			primary = errors.New("agent failed")
		}
		if err := saveState(statePath, st); err != nil {
			primary = fmt.Errorf("%v (checkpoint: %w)", primary, err)
		}
		return fail(primary)
	}
	if st.Done {
		text := strings.TrimSpace(st.Summary)
		if text == "" {
			return persistFail(errors.New("completed agent has empty summary"))
		}
		res.Text = text
		return res
	}
	if st.Versions == nil {
		st.Versions = make(map[string]string)
	}
	if len(st.History) == 0 {
		st.History = initialHistory(j)
		if len(st.History) == 0 {
			return persistFail(errors.New("missing initial messages"))
		}
	}
	env := &workspace.Env{Root: root, Spec: j.access(), Versions: st.Versions}
	for {
		if err := ctx.Err(); err != nil {
			return persistFail(err)
		}
		if st.Steps >= o.Steps {
			return persistFail(errors.New("agent step limit reached"))
		}
		if st.Tokens >= o.Tokens {
			return persistFail(errors.New("agent token limit reached"))
		}
		remaining := o.Tokens - st.Tokens
		st.Steps++
		reply, err := r.agentTurn(ctx, j, st.History, remaining)
		spent := reply.Tokens
		if spent < 0 {
			spent = 0
		}
		if err == nil && spent == 0 {
			spent = 1
		}
		st.Tokens = recovery.Add(st.Tokens, spent)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return persistFail(cerr)
			}
			if errors.Is(err, provider.ErrContextLimit) && compactHistory(st, 1+len(j.Messages)) {
				if err := saveState(statePath, st); err != nil {
					return fail(fmt.Errorf("save checkpoint: %w", err))
				}
				continue
			}
			return persistFail(fmt.Errorf("model turn: %w", err))
		}
		if cerr := ctx.Err(); cerr != nil {
			return persistFail(cerr)
		}
		if reply.Truncated {
			recoverLength(st, reply)
			if err := saveState(statePath, st); err != nil {
				return fail(fmt.Errorf("save checkpoint: %w", err))
			}
			continue
		}
		if st.Tokens > o.Tokens {
			return persistFail(errors.New("agent token limit reached"))
		}
		if len(reply.Message) == 0 || strings.TrimSpace(string(reply.Message)) == "null" {
			return persistFail(errors.New("model returned empty assistant message"))
		}
		if len(reply.Calls) == 0 {
			finishText(st, &reply)
			text := strings.TrimSpace(reply.Text)
			if text == "" {
				return persistFail(errors.New("empty final summary"))
			}
			st.History = append(st.History, reply.Message)
			st.Summary, st.Done = text, true
			if err := saveState(statePath, st); err != nil {
				return fail(fmt.Errorf("save checkpoint: %w", err))
			}
			res.Text = text
			return res
		}
		st.Partial = ""
		if len(reply.Calls) > 8 {
			return persistFail(errors.New("more than 8 tool calls in one turn"))
		}
		seen := make(map[string]bool, len(reply.Calls))
		for _, c := range reply.Calls {
			if c.ID == "" {
				return persistFail(errors.New("missing tool call id"))
			}
			if seen[c.ID] {
				return persistFail(errors.New("duplicate tool call id"))
			}
			seen[c.ID] = true
		}
		if st.Steps >= o.Steps {
			return persistFail(errors.New("agent step limit reached"))
		}
		if st.Tokens >= o.Tokens {
			return persistFail(errors.New("agent token limit reached"))
		}
		batch := make([]json.RawMessage, 0, len(reply.Calls)+1)
		batch = append(batch, reply.Message)
		for _, call := range reply.Calls {
			if err := ctx.Err(); err != nil {
				return persistFail(err)
			}
			out, toolErr := env.Execute(ctx, call)
			if err := ctx.Err(); err != nil {
				return persistFail(err)
			}
			if toolErr != nil {
				msg := "error: " + safe(toolErr)
				if out != "" {
					out = clip(out, 16*1024-len(msg)-1) + "\n" + msg
				} else {
					out = clip(msg, 16*1024)
				}
			} else if out == "" && call.Function.Name != "read_file" {
				out = "OK"
			}
			batch = append(batch, toolMessage(call.ID, out))
		}
		if err := ctx.Err(); err != nil {
			return persistFail(err)
		}
		st.History = append(st.History, batch...)
		if err := saveState(statePath, st); err != nil {
			return fail(fmt.Errorf("save checkpoint: %w", err))
		}
	}
}
