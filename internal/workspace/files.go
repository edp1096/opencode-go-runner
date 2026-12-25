package workspace

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	agentFileLimit   = 64 << 10
	agentFileMissing = "missing"
)

func agentFilePathValid(path string) bool {
	return validateAgentPath(path) == nil
}

func agentFileHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func agentFileMode(info os.FileInfo) os.FileMode {
	return info.Mode().Perm()
}

func agentFileTextValid(data []byte) error {
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return errors.New("file is binary or not valid UTF-8")
	}
	return nil
}

func (e *Env) agentFileCanRead(path string) bool {
	if e == nil || validateAgentPath(path) != nil {
		return false
	}
	return slices.Contains(e.Spec.Read, path) || slices.Contains(e.Spec.Write, path)
}

func (e *Env) agentFileCanWrite(path string) bool {
	if e == nil || validateAgentPath(path) != nil {
		return false
	}
	return slices.Contains(e.Spec.Write, path)
}

func (e *Env) agentFileCheckParents(path string) error {
	parts := strings.Split(path, "/")
	prefix := ""
	for i := 0; i < len(parts)-1; i++ {
		if i > 0 {
			prefix += "/"
		}
		prefix += parts[i]
		info, err := e.Root.Lstat(prefix)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("symlink path component is not allowed")
		}
		if !info.IsDir() {
			return errors.New("parent path component is not a directory")
		}
	}
	return nil
}

func (e *Env) agentFileReadCurrent(path string) ([]byte, os.FileInfo, bool, error) {
	if err := e.agentFileCheckParents(path); err != nil {
		return nil, nil, false, err
	}
	linfo, err := e.Root.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return nil, nil, false, errors.New("symlink target is not allowed")
	}
	if !linfo.Mode().IsRegular() {
		return nil, nil, false, errors.New("target is not a regular file")
	}

	f, err := e.Root.Open(path)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, nil, false, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		return nil, nil, false, errors.New("file changed during access")
	}

	data, err := io.ReadAll(io.LimitReader(f, agentFileLimit+1))
	if err != nil {
		return nil, nil, false, err
	}
	if len(data) > agentFileLimit {
		return nil, nil, false, errors.New("file exceeds 64 KiB")
	}
	if err := agentFileTextValid(data); err != nil {
		return nil, nil, false, err
	}
	return data, info, true, nil
}

func (e *Env) agentFileCurrentVersion(path string) (string, os.FileInfo, error) {
	data, info, exists, err := e.agentFileReadCurrent(path)
	if err != nil {
		return "", nil, err
	}
	if !exists {
		return agentFileMissing, nil, nil
	}
	return agentFileHash(data), info, nil
}

func (e *Env) readFile(path string) (string, error) {
	if !e.agentFileCanRead(path) {
		return "", errors.New("path is not readable")
	}

	data, _, exists, err := e.agentFileReadCurrent(path)
	if err != nil {
		return "", err
	}
	if e.Versions == nil {
		e.Versions = make(map[string]string)
	}
	if !exists {
		e.Versions[path] = agentFileMissing
		return "", os.ErrNotExist
	}

	e.Versions[path] = agentFileHash(data)
	return string(data), nil
}

func (e *Env) agentFileCommit(path, content, expected string) error {
	if len(content) > agentFileLimit {
		return errors.New("file exceeds 64 KiB")
	}
	if err := agentFileTextValid([]byte(content)); err != nil {
		return err
	}

	current, info, err := e.agentFileCurrentVersion(path)
	if err != nil {
		return err
	}
	if current != expected {
		return errors.New("file changed since it was read")
	}

	mode := os.FileMode(0644)
	if info != nil {
		mode = agentFileMode(info)
	}

	dir := ""
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		dir = path[:i+1]
	}
	if dir != "" {
		if err := e.Root.MkdirAll(strings.TrimSuffix(dir, "/"), 0755); err != nil {
			return err
		}
		if err := e.agentFileCheckParents(path); err != nil {
			return err
		}
	}

	var tmp string
	var f *os.File
	for attempts := 0; attempts < 8; attempts++ {
		tmp = dir + ".agent-tmp-" + rand.Text()
		f, err = e.Root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	if f == nil {
		return errors.New("cannot create temporary file")
	}

	committed := false
	defer func() {
		if !committed {
			_ = f.Close()
			_ = e.Root.Remove(tmp)
		}
	}()

	if n, err := io.WriteString(f, content); err != nil {
		return err
	} else if n != len(content) {
		return io.ErrShortWrite
	}
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	current, _, err = e.agentFileCurrentVersion(path)
	if err != nil {
		return err
	}
	if current != expected {
		return errors.New("file changed since it was read")
	}

	if err := e.Root.Rename(tmp, path); err != nil {
		return err
	}
	committed = true

	if e.Versions == nil {
		e.Versions = make(map[string]string)
	}
	e.Versions[path] = agentFileHash([]byte(content))
	return nil
}

func (e *Env) writeFile(path, content string) error {
	if !e.agentFileCanWrite(path) {
		return errors.New("path is not writable")
	}
	expected, seen := e.Versions[path]
	if !seen {
		return errors.New("read the file before writing")
	}
	if len(content) > agentFileLimit {
		return errors.New("file exceeds 64 KiB")
	}
	return e.agentFileCommit(path, content, expected)
}

func (e *Env) editFile(path, old, newText string) error {
	if !e.agentFileCanWrite(path) {
		return errors.New("path is not writable")
	}
	if old == "" {
		return errors.New("old text must not be empty")
	}
	if len(newText) > agentFileLimit {
		return errors.New("file exceeds 64 KiB")
	}

	expected, seen := e.Versions[path]
	if !seen {
		return errors.New("read the file before editing")
	}

	data, _, exists, err := e.agentFileReadCurrent(path)
	if err != nil {
		return err
	}
	if !exists {
		return os.ErrNotExist
	}
	if agentFileHash(data) != expected {
		return errors.New("file changed since it was read")
	}

	text := string(data)
	if strings.Count(text, old) != 1 {
		return errors.New("old text must occur exactly once")
	}
	updated := strings.Replace(text, old, newText, 1)
	if len(updated) > agentFileLimit {
		return errors.New("file exceeds 64 KiB")
	}
	return e.agentFileCommit(path, updated, expected)
}
