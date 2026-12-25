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

func isLegacyTemplate(path string, data []byte) bool {
	switch filepath.Base(path) {
	case "runner.name":
		return true
	case "SKILL.md":
		switch fmt.Sprintf("%x", sha256.Sum256(data)) {
		case "6f1e07bcf7e122a20cf575ed8c8f408b5782df509c28abcecb9e42350c3f4d0a",
			"63519fc21dfb34fe0a2e9b744d9ae934c74bc93ee8fb2366df734bd14254cb4e",
			"9f498dbb84837737deefc585f3e3a488cb1acc3e66163db9358d05746be6f3c4",
			"e458d6e6e982bdaca2b478b2c87ea96bd0d868d28136a6f3c26980b99656f3d5",
			"a48bc5e06980f73c51b57a9a52d75c9af58aa5ec388081d1eb3e6d0088b37a84",
			"76a7f1d3ca1100b9e741ee63bb4c91bf19a47457c67bd0ba0d973fc79e5dbae3",
			"4c749d22d15da5e1638721aaa7beab95a0d90369917be6a9f14b9ed264090f7f",
			"8393bbef05ba72c6a26df4ae5a62cae0ac7480cfa7580294b8e24947b8fdc2c8",
			"375d476e1d8b38fb5608a6e5ef5dc1ca458356bcd9261cf97c039d2a7184fb30",
			"836c4438bce1c49b80cf80768394c5a9c809c05e6ea0671df22fbdb15c0ea8c7":
			return true
		}
	}
	return false
}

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
		if isLegacyTemplate(path, old) {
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
