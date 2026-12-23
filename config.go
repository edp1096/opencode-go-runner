package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type limits struct{ global, session int }

const (
	openCode    = "opencode"
	commandCode = "commandcode"
)

type profile struct{ key, model, url string }
type config struct {
	provider string
	profiles map[string]profile
	timeout  time.Duration
	limits
}

// Accept whole-line comments only. Never echo input lines in diagnostics.
func loadConfig(path string) (config, error) {
	c := config{provider: openCode, profiles: map[string]profile{
		openCode:    {url: endpoint},
		commandCode: {url: "https://api.commandcode.ai/provider/v1/chat/completions"},
	}}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, errors.New("run with -init to create config.ini and skill files")
	}
	if err != nil {
		return c, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	section := ""
	seen := map[string]bool{}
	for line := 1; sc.Scan(); line++ {
		s := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\uFEFF"))
		if s == "" || strings.HasPrefix(s, ";") || strings.HasPrefix(s, "#") {
			continue
		}
		if s == "[api]" || s == "[workers]" || s == "[opencode]" || s == "[commandcode]" {
			section = s
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		k = strings.TrimSpace(k)
		group := section
		// Legacy credentials always belong to OpenCode, regardless of the selected provider.
		if group == "[api]" && (k == "key" || k == "model") {
			group = "[opencode]"
		}
		field := group + k
		v = strings.TrimSpace(v)
		invalid := fmt.Errorf("invalid or duplicate config.ini setting on line %d", line)
		if !ok || seen[field] {
			return config{}, invalid
		}
		seen[field] = true
		switch field {
		case "[api]provider":
			if _, ok := c.profiles[v]; !ok {
				return config{}, invalid
			}
			c.provider = v
		case "[opencode]key", "[commandcode]key", "[opencode]model", "[commandcode]model":
			name := strings.Trim(group, "[]")
			entry := c.profiles[name]
			if k == "key" {
				if strings.IndexFunc(v, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
					return config{}, invalid
				}
				entry.key = v
			} else {
				entry.model = v
			}
			c.profiles[name] = entry
		case "[api]timeout_seconds":
			n, e := strconv.Atoi(v)
			if e != nil || n <= 0 || int64(n) > int64((1<<63-1)/time.Second) {
				return config{}, invalid
			}
			c.timeout = time.Duration(n) * time.Second
		case "[workers]max_global", "[workers]max_per_session":
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 65536 {
				return config{}, invalid
			}
			if field == "[workers]max_global" {
				c.global = n
			} else {
				c.session = n
			}
		default:
			return config{}, invalid
		}
	}
	if err := sc.Err(); err != nil {
		return config{}, err
	}
	if c.profiles[c.provider].model == "" || c.timeout == 0 {
		return config{}, errors.New("config.ini requires a default provider model and positive timeout_seconds")
	}
	if c.session < 1 || c.session > c.global {
		return config{}, errors.New("config.ini requires 1 <= max_per_session <= max_global <= 65536")
	}
	return c, nil
}
