package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentSearchRefusesListedSymlinkToUnlistedSibling(t *testing.T) {
	dir := t.TempDir()
	const secret = "UNLISTED_SIBLING_SECRET_MARKER"
	if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("secret.txt", filepath.Join(dir, "link.txt")); err != nil {
		if os.IsPermission(err) || errors.Is(err, os.ErrPermission) || strings.Contains(strings.ToLower(err.Error()), "privilege") {
			t.Skipf("cannot create symlink: %v", err)
		}
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	env := &Env{
		Root:     root,
		Spec:     Access{Read: []string{"link.txt"}},
		Versions: map[string]string{},
	}
	out, err := env.search(secret)
	if err == nil {
		t.Fatalf("search through listed symlink succeeded, output %q", out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("search leaked unlisted sibling content: %q", out)
	}
}

func TestAgentEditRequiresPriorRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doc.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	env := &Env{
		Root:     root,
		Spec:     Access{Write: []string{"doc.txt"}},
		Versions: map[string]string{},
	}
	if err := env.editFile("doc.txt", "old", "new"); err == nil {
		t.Fatal("edit succeeded before the file was read")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old" {
		t.Fatalf("failed edit changed file to %q", data)
	}

	if _, err := env.readFile("doc.txt"); err != nil {
		t.Fatal(err)
	}
	if err := env.editFile("doc.txt", "old", "new"); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("edit produced %q, want %q", data, "new")
	}
}

func TestAgentToolArgumentsRejectDuplicateKeys(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "doc.txt"), []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	env := &Env{
		Root:     root,
		Spec:     Access{Read: []string{"doc.txt"}},
		Versions: map[string]string{},
	}
	ctx := context.Background()

	out, err := env.Execute(ctx, testToolCall("read_file", `{"path":"doc.txt"}`))
	if err != nil {
		t.Fatalf("valid call failed: %v", err)
	}
	if !strings.Contains(out, "content") {
		t.Fatalf("valid read returned %q", out)
	}

	if _, err := env.Execute(ctx, testToolCall("read_file", `{"path":"doc.txt","path":"doc.txt"}`)); err == nil {
		t.Fatal("duplicate object keys were accepted")
	}
}
