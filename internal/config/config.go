package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"opencode-go-runner/internal/slots"
)

const (
	OpenCode    = "opencode"
	CommandCode = "commandcode"
)

const endpoint = "https://opencode.ai/inference/go/openai/v1/chat/completions"

type Profile struct{ Key, Model, URL string }
type Config struct {
	Provider string
	Profiles map[string]Profile
	Timeout  time.Duration
	slots.Limits
}

// Accept whole-line comments only. Never echo input lines in diagnostics.
func Load(path string) (Config, error) {
	c := Config{Provider: OpenCode, Profiles: map[string]Profile{
		OpenCode:    {URL: endpoint},
		CommandCode: {URL: "https://api.commandcode.ai/provider/v1/chat/completions"},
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
			return Config{}, invalid
		}
		seen[field] = true
		switch field {
		case "[api]provider":
			if _, ok := c.Profiles[v]; !ok {
				return Config{}, invalid
			}
			c.Provider = v
		case "[opencode]key", "[commandcode]key", "[opencode]model", "[commandcode]model":
			name := strings.Trim(group, "[]")
			entry := c.Profiles[name]
			if k == "key" {
				if strings.IndexFunc(v, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
					return Config{}, invalid
				}
				entry.Key = v
			} else {
				entry.Model = v
			}
			c.Profiles[name] = entry
		case "[api]timeout_seconds":
			n, e := strconv.Atoi(v)
			if e != nil || n <= 0 || int64(n) > int64((1<<63-1)/time.Second) {
				return Config{}, invalid
			}
			c.Timeout = time.Duration(n) * time.Second
		case "[workers]max_global", "[workers]max_per_session":
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 65536 {
				return Config{}, invalid
			}
			if field == "[workers]max_global" {
				c.Global = n
			} else {
				c.Session = n
			}
		default:
			return Config{}, invalid
		}
	}
	if err := sc.Err(); err != nil {
		return Config{}, err
	}
	if c.Profiles[c.Provider].Model == "" || c.Timeout == 0 {
		return Config{}, errors.New("config.ini requires a default provider model and positive timeout_seconds")
	}
	if c.Session < 1 || c.Session > c.Global {
		return Config{}, errors.New("config.ini requires 1 <= max_per_session <= max_global <= 65536")
	}
	return c, nil
}
