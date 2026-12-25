package slots

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

type winSlot struct {
	handle windows.Handle
}

func (s *winSlot) Close() error {
	if s == nil || s.handle == 0 {
		return nil
	}
	h := s.handle
	s.handle = 0
	return windows.CloseHandle(h)
}

// TrySlot claims a per-slot named kernel event in the Local namespace so
// isolation works without touching disk. Events are destroyed when the last
// handle closes (process crash included), so slot ownership is automatically
// released. Slot 0..n-1 is tried; nil,nil means all slots are busy.
func TrySlot(dir, group string, n int) (*winSlot, error) {
	sum := sha256.Sum256([]byte(strings.ToLower(dir)))
	dirHash := hex.EncodeToString(sum[:])
	for i := range n {
		namePtr, err := windows.UTF16PtrFromString(
			"Local\\go-runner-" + dirHash + "-" + group + "-" + strconv.Itoa(i))
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateEvent(nil, 0, 0, namePtr)
		if err != nil {
			if err == windows.ERROR_ALREADY_EXISTS {
				windows.CloseHandle(h)
				continue
			}
			return nil, err
		}
		return &winSlot{handle: h}, nil
	}
	return nil, nil
}
