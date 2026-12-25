package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/provider"
	"opencode-go-runner/internal/workspace"
	"strings"
)

func ReadJobs(in io.Reader, cfg config.Config) ([]Job, error) {
	data, err := io.ReadAll(io.LimitReader(in, (32<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, fmt.Errorf("input exceeds 32 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{239, 187, 191})))
	dec.DisallowUnknownFields()
	var agents []Job
	if err := dec.Decode(&agents); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || len(agents) == 0 {
		return nil, fmt.Errorf("expected one nonempty JSON array")
	}
	cores := make([]provider.Job, len(agents))
	for i := range agents {
		cores[i] = agents[i].Job
	}
	checked, err := provider.ValidateJobs(cores, cfg)
	if err != nil {
		return nil, err
	}
	if len(checked) != len(agents) {
		return nil, fmt.Errorf("job count mismatch")
	}
	for i := range agents {
		agents[i].Job = checked[i]
		if err := validateAgent(agents[i]); err != nil {
			return nil, fmt.Errorf("agent %d: %w", i+1, err)
		}
	}
	writers := map[string]int{}
	for i := range agents {
		for _, p := range agents[i].Write {
			key := strings.ToLower(p)
			if prev, ok := writers[key]; ok && prev != i {
				return nil, fmt.Errorf("agents %d and %d both write %q", prev+1, i+1, p)
			}
			if _, ok := writers[key]; !ok {
				writers[key] = i
			}
		}
	}
	return agents, nil
}

func validateAgent(j Job) error { return workspace.Validate(j.access()) }
