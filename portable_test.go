package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPortable(t *testing.T) {
	home := filepath.Join(t.TempDir(), "codex home")
	t.Setenv("CODEX_HOME", home)
	link := filepath.Join(home, "skills", "opencode-go-runner")
	for i := range 2 {
		dir := filepath.Join(t.TempDir(), "folder with spaces", "dist")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(dir, "renamed.exe")
		skill, err := initialize(exe)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(home); i == 0 && !os.IsNotExist(err) {
			t.Fatal("local init registered globally")
		}
		path := filepath.Join(dir, "config.ini")
		if _, err := loadConfig(path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := initialize(exe); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(path)
		if string(b) != "preserve" {
			t.Fatal("overwrote config")
		}
		for range 2 {
			if err := registerSkill(skill); err != nil {
				t.Fatal(err)
			}
		}
		b, err = os.ReadFile(filepath.Join(link, "SKILL.md"))
		if err != nil || !bytes.Equal(b, skillTemplate) {
			t.Fatal("skill mismatch", err)
		}
		src, _ := os.Stat(skill)
		dst, err := os.Stat(link)
		if err != nil || !os.SameFile(src, dst) {
			t.Fatal("registration mismatch")
		}
	}
}
