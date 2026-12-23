package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const endpoint = "https://opencode.ai/inference/go/openai/v1/chat/completions"

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type job struct {
	Provider string    `json:"provider,omitempty"`
	ID       string    `json:"id"`
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
}
type result struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	Model    string `json:"model"`
	Text     string `json:"text,omitempty"`
	Error    string `json:"error,omitempty"`
}
type runner struct {
	dir, session string
	profiles     map[string]profile
	client       *http.Client
	limits       limits
}

func (r runner) call(ctx context.Context, j job) (string, error) {
	p, ok := r.profiles[j.Provider]
	if !ok {
		return "", errors.New("unknown provider")
	}
	if p.key == "" {
		return "", fmt.Errorf("set key under [%s] in config.ini", j.Provider)
	}
	release, err := r.limits.acquire(ctx, r.dir, r.session)
	if err != nil {
		return "", err
	}
	defer release()
	body, err := json.Marshal(map[string]any{"model": j.Model, "messages": j.Messages, "stream": false})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "opencode-go-runner/1.0")
	id := r.session
	if id == "standalone" || id == "" {
		id = rand.Text()
	}
	header := "x-opencode-session"
	if j.Provider == commandCode {
		header = "CommandCode-Session-Id"
	}
	req.Header.Set(header, fmt.Sprintf("%x", sha256.Sum256([]byte(id+"\x00"+j.ID))))
	resp, err := r.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", providerError(j.Provider, resp)
	}
	var reply struct {
		Choices []struct {
			Message message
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

func (r runner) batch(ctx context.Context, jobs []job) []result {
	out := make([]result, len(jobs))
	indexes := make(chan int, len(jobs))
	for i := range jobs {
		indexes <- i
	}
	close(indexes)
	var wg sync.WaitGroup
	for range min(r.limits.session, len(jobs)) {
		wg.Go(func() {
			for i := range indexes {
				j := jobs[i]
				v := result{ID: j.ID, Provider: j.Provider, Model: j.Model}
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

func readJobs(in io.Reader, cfg config) ([]job, error) {
	data, err := io.ReadAll(io.LimitReader(in, (32<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, errors.New("input exceeds 32 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{239, 187, 191})))
	dec.DisallowUnknownFields()
	var jobs []job
	if err := dec.Decode(&jobs); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || len(jobs) == 0 {
		return nil, errors.New("expected one nonempty JSON array")
	}
	seen := map[string]bool{}
	for i := range jobs {
		j := &jobs[i]
		if j.Provider == "" {
			j.Provider = cfg.provider
		}
		p, ok := cfg.profiles[j.Provider]
		if !ok {
			return nil, fmt.Errorf("job %d: unknown provider", i+1)
		}
		if j.Model == "" {
			j.Model = p.model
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

func run() error {
	initLocal := flag.Bool("init", false, "extract portable config and Codex skill beside the runner")
	install := flag.Bool("install-skill", false, "initialize and register the local skill with Codex")
	input := flag.String("input", "-", "UTF-8 JSON file or - for stdin")
	provider := flag.String("provider", "", "override default provider: opencode or commandcode")
	models := flag.Bool("models", false, "list compatible chat models without an API key")
	check := flag.Bool("check", false, "show local configuration without calling API")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if *provider != "" && *provider != openCode && *provider != commandCode {
		return errors.New("provider must be opencode or commandcode")
	}
	if *models && *provider != "" {
		return showModels(*provider)
	}
	session := os.Getenv("CODEX_THREAD_ID")
	if session == "" {
		session = os.Getenv("CODEX_SESSION_ID")
	}
	if session == "" {
		session = "standalone"
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if *initLocal || *install {
		skill, err := initialize(exe)
		if err != nil {
			return err
		}
		if *install {
			if err := registerSkill(skill); err != nil {
				return err
			}
			fmt.Println("Registered Codex skill")
		}
		fmt.Println("Local files:", filepath.Dir(skill))
		return nil
	}
	root := filepath.Dir(exe)
	dir := filepath.Join(root, ".slots")
	path := filepath.Join(root, "config.ini")
	if *models {
		if _, e := os.Stat(path); errors.Is(e, os.ErrNotExist) {
			return showModels(openCode)
		}
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	if *provider != "" {
		cfg.provider = *provider
	}
	if *models {
		return showModels(cfg.provider)
	}
	p := cfg.profiles[cfg.provider]
	if *check {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"provider": cfg.provider, "key_present": p.key != "", "default_model": p.model, "timeout_seconds": int64(cfg.timeout / time.Second), "global": cfg.global, "per_session": cfg.session, "standalone": session == "standalone"})
	}
	in := os.Stdin
	if *input != "-" {
		in, err = os.Open(*input)
		if err != nil {
			return err
		}
		defer in.Close()
	}
	jobs, err := readJobs(in, cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	client := &http.Client{Timeout: cfg.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	results := (runner{dir, session, cfg.profiles, client, cfg.limits}).batch(ctx, jobs)
	if err = json.NewEncoder(os.Stdout).Encode(results); err != nil {
		return err
	}
	for _, v := range results {
		if v.Error != "" {
			return errors.New("one or more jobs failed")
		}
	}
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
