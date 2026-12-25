package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	agentSearchFileLimitBytes   = 64 << 10
	agentSearchOutputLimitBytes = 16 << 10
)

func decodeAgentExecArgs(raw string, required ...string) (map[string]string, error) {
	allowed := make(map[string]bool, len(required))
	for _, key := range required {
		allowed[key] = true
	}

	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("arguments must be a JSON object")
	}

	args := make(map[string]string, len(required))
	for dec.More() {
		tok, err = dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("invalid argument name")
		}
		if !allowed[key] {
			return nil, fmt.Errorf("unknown argument %q", key)
		}
		if _, exists := args[key]; exists {
			return nil, fmt.Errorf("duplicate argument %q", key)
		}

		tok, err = dec.Token()
		if err != nil {
			return nil, err
		}
		value, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("argument %q must be a string", key)
		}
		args[key] = value
	}

	tok, err = dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return nil, errors.New("arguments object is not closed")
	}

	tok, err = dec.Token()
	if err != io.EOF {
		if err != nil {
			return nil, err
		}
		_ = tok
		return nil, errors.New("trailing data after arguments")
	}

	for _, key := range required {
		if _, ok := args[key]; !ok {
			return nil, fmt.Errorf("missing argument %q", key)
		}
	}
	return args, nil
}

func (e *Env) Execute(ctx context.Context, c Call) (string, error) {
	name := c.Function.Name
	var required []string

	switch name {
	case "read_file":
		required = []string{"path"}
	case "write_file":
		required = []string{"path", "content"}
	case "edit_file":
		required = []string{"path", "old", "new"}
	case "search":
		required = []string{"query"}
	case "run_command":
		required = []string{"name"}
	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}

	args, err := decodeAgentExecArgs(c.Function.Arguments, required...)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	switch name {
	case "read_file":
		return e.readFile(args["path"])
	case "write_file":
		return "", e.writeFile(args["path"], args["content"])
	case "edit_file":
		return "", e.editFile(args["path"], args["old"], args["new"])
	case "search":
		return e.search(args["query"])
	case "run_command":
		return e.command(ctx, args["name"])
	}
	return "", errors.New("unreachable tool")
}

func (e *Env) search(query string) (string, error) {
	if query == "" {
		return "", errors.New("empty search query")
	}
	if e == nil || e.Root == nil {
		return "", errors.New("workspace root unavailable")
	}

	paths := make([]string, 0, len(e.Spec.Read)+len(e.Spec.Write))
	seen := make(map[string]bool, len(e.Spec.Read)+len(e.Spec.Write))
	for _, group := range [][]string{e.Spec.Read, e.Spec.Write} {
		for _, path := range group {
			if !seen[path] {
				seen[path] = true
				paths = append(paths, path)
			}
		}
	}

	var out strings.Builder
	for _, path := range paths {
		data, _, exists, err := e.agentFileReadCurrent(path)
		if err != nil {
			return "", fmt.Errorf("search %s: %w", path, err)
		}
		if !exists {
			continue
		}
		if len(data) > agentSearchFileLimitBytes {
			return "", fmt.Errorf("search %s: file exceeds 64 KiB", path)
		}

		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			line = strings.TrimSuffix(line, "\r")
			if !strings.Contains(line, query) {
				continue
			}
			entry := fmt.Sprintf("%s:%d:%s\n", path, i+1, line)
			remaining := agentSearchOutputLimitBytes - out.Len()
			if remaining <= 0 {
				return out.String(), nil
			}
			if len(entry) > remaining {
				out.WriteString(entry[:remaining])
				return out.String(), nil
			}
			out.WriteString(entry)
		}
	}
	return out.String(), nil
}
