package checkpoint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Pending struct {
	Message  json.RawMessage   `json:"message"`
	Results  []json.RawMessage `json:"results,omitempty"`
	InFlight string            `json:"in_flight,omitempty"`
}

type State struct {
	History     []json.RawMessage `json:"history"`
	Partial     string            `json:"partial,omitempty"`
	Steps       int               `json:"steps"`
	Tokens      int               `json:"tokens"`
	Done        bool              `json:"done"`
	Summary     string            `json:"summary"`
	Fingerprint string            `json:"fingerprint"`
	Versions    map[string]string `json:"versions"`
	Pending     *Pending          `json:"pending,omitempty"`
}

func checkpointPath(workspace, jobID string) (string, error) {
	ws, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	ws = filepath.Clean(ws)
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	cache, err = filepath.Abs(cache)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(ws + "\x00" + jobID))
	return filepath.Join(cache, "opencode-go-runner", "agent-state", hex.EncodeToString(sum[:])+".json"), nil
}

func validateState(state *State) error {
	if state == nil {
		return errors.New("nil agent state")
	}
	if state.Steps < 0 {
		return errors.New("invalid checkpoint: negative steps")
	}
	if state.Tokens < 0 {
		return errors.New("invalid checkpoint: negative tokens")
	}
	for i, raw := range state.History {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || !json.Valid(trimmed) {
			return fmt.Errorf("invalid checkpoint: invalid history entry %d", i)
		}
	}
	if err := validatePending(state.Pending, state.Done); err != nil {
		return err
	}
	return nil
}

func validatePending(p *Pending, done bool) error {
	if p == nil {
		return nil
	}
	if done {
		return errors.New("invalid checkpoint: done state has pending work")
	}
	trimmed := bytes.TrimSpace(p.Message)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return errors.New("invalid checkpoint: invalid pending message")
	}

	var message struct {
		Role      string `json:"role"`
		ToolCalls []struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	if err := json.Unmarshal(trimmed, &message); err != nil {
		return fmt.Errorf("invalid checkpoint: invalid pending message: %w", err)
	}
	if message.Role != "assistant" {
		return errors.New("invalid checkpoint: pending message role must be assistant")
	}
	if len(message.ToolCalls) < 1 || len(message.ToolCalls) > 8 {
		return errors.New("invalid checkpoint: pending message must contain 1 to 8 tool calls")
	}

	ids := make([]string, len(message.ToolCalls))
	seen := make(map[string]struct{}, len(message.ToolCalls))
	for i, call := range message.ToolCalls {
		if call.Type != "" && call.Type != "function" {
			return fmt.Errorf("invalid checkpoint: pending tool call %d is not a function call", i)
		}
		if strings.TrimSpace(call.Function.Name) == "" {
			return fmt.Errorf("invalid checkpoint: pending tool call %d has empty function name", i)
		}
		if strings.TrimSpace(call.ID) == "" {
			return fmt.Errorf("invalid checkpoint: pending tool call %d has empty id", i)
		}
		if _, ok := seen[call.ID]; ok {
			return fmt.Errorf("invalid checkpoint: duplicate pending tool call id %q", call.ID)
		}
		seen[call.ID] = struct{}{}
		ids[i] = call.ID
	}

	if len(p.Results) > len(ids) {
		return errors.New("invalid checkpoint: too many pending tool results")
	}
	for i, raw := range p.Results {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || !json.Valid(trimmed) {
			return fmt.Errorf("invalid checkpoint: invalid pending result %d", i)
		}
		var result struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
		}
		if err := json.Unmarshal(trimmed, &result); err != nil {
			return fmt.Errorf("invalid checkpoint: invalid pending result %d: %w", i, err)
		}
		if result.Role != "tool" {
			return fmt.Errorf("invalid checkpoint: pending result %d role must be tool", i)
		}
		if result.ToolCallID != ids[i] {
			return fmt.Errorf("invalid checkpoint: pending result %d does not match tool call id", i)
		}
	}

	if p.InFlight != "" {
		if len(p.Results) >= len(ids) {
			return errors.New("invalid checkpoint: pending in-flight call has no next tool call")
		}
		if p.InFlight != ids[len(p.Results)] {
			return errors.New("invalid checkpoint: pending in-flight call does not match next tool call id")
		}
	}
	return nil
}

func Load(workspace, jobID, fingerprint string, resume bool) (*State, string, error) {
	path, err := checkpointPath(workspace, jobID)
	if err != nil {
		return nil, "", err
	}
	if !resume {
		return &State{Fingerprint: fingerprint}, path, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, path, errors.New("resume checkpoint not found")
		}
		return nil, path, err
	}
	var state State
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&state); err != nil {
		return nil, path, fmt.Errorf("load checkpoint: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, path, errors.New("load checkpoint: trailing JSON data")
		}
		return nil, path, fmt.Errorf("load checkpoint: trailing data: %w", err)
	}
	if state.Fingerprint != fingerprint {
		return nil, path, errors.New("resume checkpoint does not match job")
	}
	if err := validateState(&state); err != nil {
		return nil, path, err
	}
	return &state, path, nil
}

func Save(path string, state *State) error {
	if state == nil {
		return errors.New("nil agent state")
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	closed := false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
		_ = os.Remove(name)
	}()
	if err := tmp.Chmod(0600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	closed = true
	if err := os.Rename(name, path); err != nil {
		return err
	}
	return nil
}
