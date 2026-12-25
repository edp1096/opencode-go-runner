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
)

type State struct {
	History     []json.RawMessage `json:"history"`
	Partial     string            `json:"partial,omitempty"`
	Steps       int               `json:"steps"`
	Tokens      int               `json:"tokens"`
	Done        bool              `json:"done"`
	Summary     string            `json:"summary"`
	Fingerprint string            `json:"fingerprint"`
	Versions    map[string]string `json:"versions"`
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
