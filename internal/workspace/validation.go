package workspace

import (
	"fmt"
	"path"
	"strings"
)

func Validate(j Access) error {
	for _, p := range j.Read {
		if err := validateAgentPath(p); err != nil {
			return fmt.Errorf("read %q: %w", p, err)
		}
	}
	for _, p := range j.Write {
		if err := validateAgentPath(p); err != nil {
			return fmt.Errorf("write %q: %w", p, err)
		}
	}
	for name, argv := range j.Commands {
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\x00\r\n") {
			return fmt.Errorf("invalid command name %q", name)
		}
		if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
			return fmt.Errorf("command %q requires a nonempty argv", name)
		}
		for _, arg := range argv {
			if strings.IndexByte(arg, 0) >= 0 {
				return fmt.Errorf("command %q contains NUL", name)
			}
		}
	}
	return nil
}

func validateAgentPath(p string) error {
	if p == "" || len(p) > 4096 {
		return fmt.Errorf("invalid path length")
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || path.IsAbs(p) {
		return fmt.Errorf("absolute or directory path")
	}
	if strings.Contains(p, `\`) {
		return fmt.Errorf("backslash is not allowed")
	}
	if strings.Contains(p, ":") {
		return fmt.Errorf("colon is not allowed")
	}
	if strings.Contains(p, "//") || path.Clean(p) != p {
		return fmt.Errorf("non-canonical path")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("empty or traversal segment")
		}
		if strings.HasPrefix(seg, ".") {
			return fmt.Errorf("hidden or dot path")
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return fmt.Errorf("trailing dot or space")
		}
		for _, r := range seg {
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("control character in path")
			}
		}
		if strings.ContainsAny(seg, `*?[]"<>|`) {
			return fmt.Errorf("wildcard or reserved character in path")
		}
		lower := strings.ToLower(seg)
		if lower == "config.ini" || lower == "api-key.txt" {
			return fmt.Errorf("protected file")
		}
		if strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".key") {
			return fmt.Errorf("protected key file")
		}
		if strings.Contains(lower, "secret") ||
			lower == "credential" || lower == "credentials" ||
			lower == "id_rsa" || lower == "id_dsa" ||
			lower == "id_ecdsa" || lower == "id_ed25519" {
			return fmt.Errorf("secret file")
		}
		if isAgentDeviceName(seg) {
			return fmt.Errorf("windows device name")
		}
	}
	return nil
}

func isAgentDeviceName(seg string) bool {
	base := seg
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, " .")
	if base == "" {
		return false
	}
	upper := strings.ToUpper(base)
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "CLOCK$", "CONIN$", "CONOUT$":
		return true
	}
	if len(upper) == 4 {
		if strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT") {
			return upper[3] >= '1' && upper[3] <= '9'
		}
	}
	return false
}
