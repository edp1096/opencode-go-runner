package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"opencode-go-runner/internal/agent"
	"opencode-go-runner/internal/config"
	"opencode-go-runner/internal/provider"
)

func run() error {
	initLocal := flag.Bool("init", false, "extract portable config and Codex skill beside the runner")
	install := flag.Bool("install-skill", false, "initialize and register the local skill with Codex")
	agentMode := flag.Bool("agent", false, "run opt-in agent jobs")
	workspace := flag.String("workspace", ".", "workspace directory for agent jobs")
	maxSteps := flag.Int("max-steps", 16, "maximum agent steps (also bounds ordinary chat length recovery)")
	maxTokens := flag.Int("max-tokens", 120000, "maximum agent tokens (also bounds ordinary chat length recovery)")
	agentTimeout := flag.Duration("agent-timeout", 10*time.Minute, "agent timeout per job")
	input := flag.String("input", "-", "UTF-8 JSON file or - for stdin")
	providerFlag := flag.String("provider", "", "override default provider: opencode or commandcode")
	models := flag.Bool("models", false, "list compatible chat models without an API key")
	check := flag.Bool("check", false, "show local configuration without calling API")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if *providerFlag != "" && *providerFlag != config.OpenCode && *providerFlag != config.CommandCode {
		return errors.New("provider must be opencode or commandcode")
	}
	if *maxSteps <= 0 || *maxTokens <= 0 || *agentTimeout <= 0 {
		return errors.New("agent limits must be positive")
	}
	if *models && *providerFlag != "" {
		return provider.ShowModels(*providerFlag)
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
			return provider.ShowModels(config.OpenCode)
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if *providerFlag != "" {
		cfg.Provider = *providerFlag
	}
	if *models {
		return provider.ShowModels(cfg.Provider)
	}
	p := cfg.Profiles[cfg.Provider]
	if *check {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"provider": cfg.Provider, "key_present": p.Key != "", "default_model": p.Model, "timeout_seconds": int64(cfg.Timeout / time.Second), "global": cfg.Global, "per_session": cfg.Session, "standalone": session == "standalone"})
	}
	in := os.Stdin
	if *input != "-" {
		in, err = os.Open(*input)
		if err != nil {
			return err
		}
		defer in.Close()
	}
	var jobs []provider.Job
	var agents []agent.Job
	if *agentMode {
		agents, err = agent.ReadJobs(in, cfg)
	} else {
		jobs, err = provider.ReadJobs(in, cfg)
	}
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	client := &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r := provider.Runner{Dir: dir, Session: session, Profiles: cfg.Profiles, Client: client, Limits: cfg.Limits, MaxSteps: *maxSteps, MaxTokens: *maxTokens}
	if *agentMode {
		results := (agent.Runner{Runner: r}).Batch(ctx, agents, agent.Options{Workspace: *workspace, Steps: *maxSteps, Tokens: *maxTokens, Timeout: *agentTimeout})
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
	results := r.Batch(ctx, jobs)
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
