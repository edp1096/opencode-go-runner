package agent

import (
	"context"
	"opencode-go-runner/internal/provider"
	"opencode-go-runner/internal/workspace"
	"path/filepath"
	"sync"
	"time"
)

type Runner struct {
	provider.Runner
}

type Job struct {
	provider.Job
	Read     []string            `json:"read,omitempty"`
	Write    []string            `json:"write,omitempty"`
	Commands map[string][]string `json:"commands,omitempty"`
	Resume   bool                `json:"resume,omitempty"`
}

type Options struct {
	Workspace    string
	Steps        int
	Tokens       int
	Timeout      time.Duration
	CompactBytes int
}

type Result struct {
	provider.Result
	Steps  int    `json:"steps,omitempty"`
	Tokens int    `json:"tokens,omitempty"`
	Log    string `json:"log,omitempty"`
}

func (j Job) access() workspace.Access {
	return workspace.Access{Read: j.Read, Write: j.Write, Commands: j.Commands}
}

func (r Runner) Batch(ctx context.Context, jobs []Job, o Options) []Result {
	out := make([]Result, len(jobs))
	if len(jobs) == 0 {
		return out
	}

	for _, j := range jobs {
		r.Progress.Emit(j.ID, "queued")
	}

	ws, err := filepath.Abs(o.Workspace)
	if err != nil {
		for i, j := range jobs {
			out[i] = Result{Result: provider.Result{
				Provider: j.Provider,
				ID:       j.ID,
				Model:    j.Model,
				Error:    err.Error(),
			}}
			r.Progress.Finish(j.ID, "failed", out[i])
		}
		return out
	}
	o.Workspace = filepath.Clean(ws)

	workers := min(r.Limits.Session, len(jobs))
	if workers < 1 {
		workers = 1
	}

	indexes := make(chan int, len(jobs))
	for i := range jobs {
		indexes <- i
	}
	close(indexes)

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range indexes {
				j := jobs[i]
				r.Progress.Emit(j.ID, "running")

				jobCtx := ctx
				if r.Progress != nil {
					jobCtx = r.Progress.Context(j.ID)
				}
				out[i] = r.runAgent(jobCtx, j, o)

				state := "done"
				if out[i].Error != "" {
					state = "failed"
				}
				if out[i].Error != "" && jobCtx.Err() == context.Canceled {
					state = "canceled"
				}
				r.Progress.Finish(j.ID, state, out[i])
			}
		})
	}
	wg.Wait()
	return out
}
