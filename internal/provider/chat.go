package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/slots"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type Job struct {
	Provider string    `json:"provider,omitempty"`
	ID       string    `json:"id"`
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
}
type Result struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Model    string `json:"model"`
	Text     string `json:"text,omitempty"`
	Error    string `json:"error,omitempty"`
}
type Runner struct {
	Dir, Session string
	Profiles     map[string]config.Profile
	Client       *http.Client
	Limits       slots.Limits
}

func (r Runner) PostChat(ctx context.Context, j Job, body []byte) (*http.Response, error) {
	p, ok := r.Profiles[j.Provider]
	if !ok {
		return nil, errors.New("unknown provider")
	}
	if p.Key == "" {
		return nil, fmt.Errorf("set key under [%s] in config.ini", j.Provider)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.Key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "opencode-go-runner/1.0")
	id := r.Session
	if id == "standalone" || id == "" {
		id = rand.Text()
	}
	header := "x-opencode-session"
	if j.Provider == config.CommandCode {
		header = "CommandCode-Session-Id"
	}
	req.Header.Set(header, fmt.Sprintf("%x", sha256.Sum256([]byte(id+"\x00"+j.ID))))
	resp, err := r.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		err = providerError(j.Provider, resp)
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

func (r Runner) call(ctx context.Context, j Job) (string, error) {
	release, err := r.Limits.Acquire(ctx, r.Dir, r.Session)
	if err != nil {
		return "", err
	}
	defer release()
	body, err := json.Marshal(map[string]any{"model": j.Model, "messages": j.Messages, "stream": false})
	if err != nil {
		return "", err
	}
	resp, err := r.PostChat(ctx, j, body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var reply struct {
		Choices []struct {
			Message Message
			Finish  string `json:"finish_reason"`
		}
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&reply); err != nil {
		return "", err
	}
	if len(reply.Choices) == 0 {
		return "", errors.New("no choices returned")
	}
	c := reply.Choices[0]
	if c.Finish != "" && c.Finish != "stop" {
		return "", fmt.Errorf("incomplete response (%s)", c.Finish)
	}
	if strings.TrimSpace(c.Message.Content) == "" {
		return "", errors.New("empty response")
	}
	return c.Message.Content, nil
}

func (r Runner) Batch(ctx context.Context, jobs []Job) []Result {
	out := make([]Result, len(jobs))
	indexes := make(chan int, len(jobs))
	for i := range jobs {
		indexes <- i
	}
	close(indexes)
	var wg sync.WaitGroup
	for range min(r.Limits.Session, len(jobs)) {
		wg.Go(func() {
			for i := range indexes {
				j := jobs[i]
				v := Result{ID: j.ID, Provider: j.Provider, Model: j.Model}
				answer, err := r.call(ctx, j)
				if err != nil {
					v.Error = err.Error()
				} else {
					v.Text = answer
				}
				out[i] = v
			}
		})
	}
	wg.Wait()
	return out
}

func ValidateJobs(jobs []Job, cfg config.Config) ([]Job, error) {
	seen := map[string]bool{}
	for i := range jobs {
		j := &jobs[i]
		if j.Provider == "" {
			j.Provider = cfg.Provider
		}
		p, ok := cfg.Profiles[j.Provider]
		if !ok {
			return nil, fmt.Errorf("job %d: unknown provider", i+1)
		}
		if j.Model == "" {
			j.Model = p.Model
		}
		if strings.TrimSpace(j.ID) == "" || seen[j.ID] || strings.TrimSpace(j.Model) == "" || len(j.Messages) == 0 {
			return nil, fmt.Errorf("job %d requires unique id, model and messages", i+1)
		}
		seen[j.ID] = true
		for _, m := range j.Messages {
			if (m.Role != "user" && m.Role != "assistant" && m.Role != "system") || strings.TrimSpace(m.Content) == "" {
				return nil, fmt.Errorf("invalid message in job %d", i+1)
			}
		}
	}
	return jobs, nil
}

func ReadJobs(in io.Reader, cfg config.Config) ([]Job, error) {
	data, err := io.ReadAll(io.LimitReader(in, (32<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, errors.New("input exceeds 32 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{239, 187, 191})))
	dec.DisallowUnknownFields()
	var jobs []Job
	if err := dec.Decode(&jobs); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || len(jobs) == 0 {
		return nil, errors.New("expected one nonempty JSON array")
	}
	return ValidateJobs(jobs, cfg)
}
