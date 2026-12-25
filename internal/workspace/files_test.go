package workspace

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openFileToolsTestEnv(t *testing.T, workspace string, spec Access) *Env {
	t.Helper()
	root, err := os.OpenRoot(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Errorf("close root: %v", err)
		}
	})
	return &Env{Root: root, Spec: spec, Versions: map[string]string{}}
}

func fileToolsTestHash(s string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s)))
}

func TestAgentToolsWriteRequiresReadAndAllowsMissingCreation(t *testing.T) {
	workspace := t.TempDir()
	env := openFileToolsTestEnv(t, workspace, Access{Write: []string{"new.txt"}})

	if err := env.writeFile("new.txt", "created"); err == nil {
		t.Fatal("write without prior read succeeded")
	}
	_, _ = env.readFile("new.txt")
	if got := env.Versions["new.txt"]; got != "missing" {
		t.Fatalf("missing file version = %q, want missing", got)
	}
	if err := env.writeFile("new.txt", "created"); err != nil {
		t.Fatalf("write after reading missing file: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(workspace, "new.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "created" {
		t.Fatalf("content = %q, want created", got)
	}
}

func TestAgentToolsStaleWriteRejected(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, "file.txt")
	if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	env := openFileToolsTestEnv(t, workspace, Access{
		Read:  []string{"file.txt"},
		Write: []string{"file.txt"},
	})

	got, err := env.readFile("file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != "before" {
		t.Fatalf("read = %q, want before", got)
	}
	if err := os.WriteFile(path, []byte("changed externally"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := env.writeFile("file.txt", "overwritten"); err == nil {
		t.Fatal("stale write succeeded")
	}
	gotBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBytes) != "changed externally" {
		t.Fatalf("content changed after stale write: %q", gotBytes)
	}
}

func TestAgentToolsRejectsSymlinkEscape(t *testing.T) {
	workspace := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside-data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	created := filepath.Join(outsideDir, "created.txt")
	if err := os.Symlink(created, filepath.Join(workspace, "dangling.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	env := openFileToolsTestEnv(t, workspace, Access{
		Write: []string{"link.txt", "dangling.txt"},
	})
	if _, err := env.readFile("link.txt"); err == nil {
		t.Fatal("read followed escaping symlink")
	}

	env.Versions["link.txt"] = fileToolsTestHash("outside-data")
	if err := env.writeFile("link.txt", "pwned"); err == nil {
		t.Fatal("write followed escaping symlink")
	}

	env.Versions["dangling.txt"] = "missing"
	if err := env.writeFile("dangling.txt", "pwned"); err == nil {
		t.Fatal("write created file outside root through dangling symlink")
	}

	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "outside-data" {
		t.Fatalf("outside file changed: %q", got)
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Fatalf("outside target exists or stat failed: %v", err)
	}
}

func TestAgentToolsRejectsDisallowedPaths(t *testing.T) {
	workspace := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "listed.txt"), []byte("listed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "secret.txt"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(workspace, outside)
	if err != nil {
		t.Fatal(err)
	}
	rel = filepath.ToSlash(rel)

	env := openFileToolsTestEnv(t, workspace, Access{
		Read:  []string{"listed.txt"},
		Write: []string{"listed.txt"},
	})
	if _, err := env.readFile("secret.txt"); err == nil {
		t.Fatal("read unlisted file succeeded")
	}
	if _, err := env.readFile(rel); err == nil {
		t.Fatal("read traversal path succeeded")
	}
	if _, err := env.readFile(outside); err == nil {
		t.Fatal("read absolute outside path succeeded")
	}

	env.Versions["secret.txt"] = fileToolsTestHash("secret")
	env.Versions[rel] = fileToolsTestHash("outside-secret")
	env.Versions[outside] = fileToolsTestHash("outside-secret")

	if err := env.writeFile("secret.txt", "changed"); err == nil {
		t.Fatal("write unlisted file succeeded")
	}
	if err := env.writeFile(rel, "changed"); err == nil {
		t.Fatal("write traversal path succeeded")
	}
	if err := env.writeFile(outside, "changed"); err == nil {
		t.Fatal("write absolute outside path succeeded")
	}

	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "outside-secret" {
		t.Fatalf("outside file changed: %q", got)
	}
	got, err = os.ReadFile(filepath.Join(workspace, "secret.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "secret" {
		t.Fatalf("unlisted file changed: %q", got)
	}
}

func TestAgentToolsEditRequiresUniqueReplacement(t *testing.T) {
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "edit.txt"), []byte("alpha beta"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "dup.txt"), []byte("x x"), 0600); err != nil {
		t.Fatal(err)
	}
	env := openFileToolsTestEnv(t, workspace, Access{
		Write: []string{"edit.txt", "dup.txt"},
	})

	if _, err := env.readFile("edit.txt"); err != nil {
		t.Fatal(err)
	}
	if err := env.editFile("edit.txt", "beta", "gamma"); err != nil {
		t.Fatalf("edit: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(workspace, "edit.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "alpha gamma" {
		t.Fatalf("edited content = %q", got)
	}

	if _, err := env.readFile("dup.txt"); err != nil {
		t.Fatal(err)
	}
	if err := env.editFile("dup.txt", "x", "y"); err == nil {
		t.Fatal("non-unique replacement succeeded")
	}
	got, err = os.ReadFile(filepath.Join(workspace, "dup.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "x x" {
		t.Fatalf("content changed after rejected edit: %q", got)
	}
}

func TestAgentToolsSearchOnlyListedFiles(t *testing.T) {
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "listed.txt"), []byte("visible needle\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "hidden.txt"), []byte("hidden needle secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	env := openFileToolsTestEnv(t, workspace, Access{Read: []string{"listed.txt"}})

	out, err := env.search("needle")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "hidden") || strings.Contains(out, "hidden.txt") {
		t.Fatalf("search leaked unlisted file: %q", out)
	}
	if strings.TrimSpace(out) == "" {
		t.Fatal("search returned no result for listed file")
	}
}
