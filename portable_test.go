package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"opencode-go-runner/internal/config"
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
		if _, err := config.Load(path); err != nil {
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

func TestDistNeverUsesParent(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module opencode-go-runner\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "dist")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	skill, err := initialize(filepath.Join(dir, "runner.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if skill != filepath.Join(dir, "skill") {
		t.Fatal(skill)
	}
	for _, name := range []string{"skill", "config.ini"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatal("unexpected parent write", name)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPortableRename(t *testing.T) {
	dir := t.TempDir()
	skill, err := initialize(filepath.Join(dir, "first"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = initialize(filepath.Join(dir, "my runner")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(skill, "runner.name"))
	if err != nil || string(b) != "my runner" {
		t.Fatal("stale runner.name", err)
	}
	path := filepath.Join(skill, "SKILL.md")
	if err = os.WriteFile(path, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = initialize(filepath.Join(dir, "another")); err == nil {
		t.Fatal("custom skill replaced")
	}
	b, err = os.ReadFile(path)
	if err != nil || string(b) != "custom" {
		t.Fatal("custom instructions lost")
	}
}
