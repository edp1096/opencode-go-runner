package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"opencode-go-runner/internal/workspace"
)

func (r Runner) drainPending(ctx context.Context, id, path string, st *agentState, env *workspace.Env) error {
	if st.Pending == nil {
		return nil
	}
	p := st.Pending
	if p.InFlight != "" {
		return fmt.Errorf("tool call %q is uncertain after interruption; refusing to repeat", p.InFlight)
	}

	var msg struct {
		ToolCalls []toolCall `json:"tool_calls"`
	}
	if err := json.Unmarshal(p.Message, &msg); err != nil {
		return err
	}
	if len(p.Results) > len(msg.ToolCalls) {
		return fmt.Errorf("pending results exceed tool calls")
	}

	cached := make([]json.RawMessage, len(msg.ToolCalls))
	for i, call := range msg.ToolCalls {
		prev, err := previousTool(st.History, call)
		if err != nil {
			return err
		}
		cached[i] = prev
	}

	for i, call := range msg.ToolCalls {
		if i < len(p.Results) {
			continue
		}
		result := cached[i]
		if result == nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			r.Progress.Emit(id, "tools")
			if err := ctx.Err(); err != nil {
				return err
			}
			mutating := call.Function.Name == "write_file" ||
				call.Function.Name == "edit_file" ||
				call.Function.Name == "run_command"
			if mutating {
				p.InFlight = call.ID
				st.Versions = env.Versions
				if err := saveState(path, st); err != nil {
					return err
				}
			}
			result = executeTool(ctx, env, call)
			if call.Function.Name == "run_command" && ctx.Err() != nil {
				return fmt.Errorf("%w: tool call %q outcome uncertain", ctx.Err(), call.ID)
			}
			if mutating {
				p.InFlight = ""
			}
		}
		p.Results = append(p.Results, result)
		st.Versions = env.Versions
		if err := saveState(path, st); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	if len(p.Results) != len(msg.ToolCalls) {
		return fmt.Errorf("pending tool results incomplete")
	}
	st.History = append(st.History, p.Message)
	st.History = append(st.History, p.Results...)
	st.Versions = env.Versions
	st.Pending = nil
	return saveState(path, st)
}
