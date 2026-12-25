package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"opencode-go-runner/internal/checkpoint"
)

type agentState = checkpoint.State

func agentStateFingerprint(j Job) (string, error) {
	j.Resume = false
	data, err := json.Marshal(j)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func loadState(workspace string, j Job) (*agentState, string, error) {
	fingerprint, err := agentStateFingerprint(j)
	if err != nil {
		return nil, "", err
	}
	return checkpoint.Load(workspace, j.ID, fingerprint, j.Resume)
}

func saveState(path string, state *agentState) error {
	return checkpoint.Save(path, state)
}
