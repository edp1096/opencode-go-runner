package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed config.example.ini
var configTemplate []byte

//go:embed skill/SKILL.md
var skillTemplate []byte

func createLocal(path string, data []byte, keep bool) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		info, e := os.Lstat(path)
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected regular file: %s", path)
		}
		if keep {
			return nil
		}
		old, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if bytes.Equal(old, data) {
			return nil
		}
		// Upgrade the unedited legacy template only. Preserve custom skill instructions.
		if filepath.Base(path) == "runner.name" || (filepath.Base(path) == "SKILL.md" && fmt.Sprintf("%x", sha256.Sum256(old)) == "63519fc21dfb34fe0a2e9b744d9ae934c74bc93ee8fb2366df734bd14254cb4e") {
			return replaceGenerated(path, data)
		}
		return fmt.Errorf("existing file differs, move it aside before initializing: %s", path)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func initialize(exe string) (string, error) {
	root := filepath.Dir(exe)
	skill := filepath.Join(root, "skill")
	if err := createLocal(filepath.Join(root, "config.ini"), configTemplate, true); err != nil {
		return "", err
	}
	if err := os.Mkdir(skill, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(skill)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("expected local skill directory")
	}
	if err := createLocal(filepath.Join(skill, "SKILL.md"), skillTemplate, false); err != nil {
		return "", err
	}
	if err := createLocal(filepath.Join(skill, "runner.name"), []byte(filepath.Base(exe)), false); err != nil {
		return "", err
	}
	return skill, nil
}

func registerSkill(skill string) error {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = filepath.Join(user, ".codex")
	}
	dir := filepath.Join(home, "skills")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	link := filepath.Join(dir, "opencode-go-runner")
	if _, err := os.Lstat(link); err == nil {
		src, e := os.Stat(skill)
		if e != nil {
			return e
		}
		dst, e := os.Stat(link)
		if e == nil && os.SameFile(src, dst) {
			return nil
		}
		// Only replace a previous registry link, never a real directory.
		old, e := os.Readlink(link)
		if e != nil {
			return fmt.Errorf("existing skill directory left untouched: %s", link)
		}
		if e = os.Remove(link); e != nil {
			return e
		}
		if e = linkSkill(skill, link); e != nil {
			return errors.Join(e, linkSkill(old, link))
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return linkSkill(skill, link)
}

func replaceGenerated(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".runner-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
