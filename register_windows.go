package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func linkSkill(target, link string) error {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", `New-Item -ItemType Junction -Path $env:RUNNER_LINK -Target $env:RUNNER_TARGET -ErrorAction Stop | Out-Null`)
	cmd.Env = append(os.Environ(), "RUNNER_LINK="+link, "RUNNER_TARGET="+target)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("skill registration: %w %s", err, b)
	}
	return nil
}
