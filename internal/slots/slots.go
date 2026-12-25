//go:build linux || darwin

package slots

import (
	"fmt"
	"os"
	"path/filepath"
)

// Keep files in place. The OS releases locks when a process exits.
func TrySlot(dir, group string, n int) (*os.File, error) {
	for i := range n {
		f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%s-%d.lock", group, i)), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		ok, err := lock(f)
		if ok {
			return f, nil
		}
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	return nil, nil
}
