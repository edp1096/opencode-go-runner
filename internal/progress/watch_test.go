package progress

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCancelFileAndClose(t *testing.T) {
	dir := t.TempDir()
	cancelFile := filepath.Join(dir, "cancel.json")
	write := func(ids ...string) {
		t.Helper()
		b, err := json.Marshal(ids)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cancelFile, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a")
	r, err := New(context.Background(), &bytes.Buffer{}, []string{"a", "b", "c"}, cancelFile)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			r.Close()
		}
	})
	waitDone := func(id string) {
		t.Helper()
		select {
		case <-r.Context(id).Done():
		case <-time.After(3 * time.Second):
			t.Fatalf("context for %q not canceled", id)
		}
	}
	alive := func(id string) {
		t.Helper()
		select {
		case <-r.Context(id).Done():
			t.Fatalf("context for %q canceled early", id)
		default:
		}
	}
	waitDone("a")
	alive("b")
	alive("c")
	write("a", "b")
	waitDone("b")
	alive("c")
	r.Close()
	closed = true
	waitDone("c")
}
