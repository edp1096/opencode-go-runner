package main

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strconv"
)

// Windows permits locking beyond EOF. Reserve offsets 0..65535 for global slots
// and a separate block of 65536 offsets per session. No file data is written.
func trySlot(dir, group string, n int) (*os.File, error) {
	var base uint64
	if group != "global" {
		hash, err := strconv.ParseUint(group[:11], 16, 64)
		if err != nil {
			return nil, err
		}
		base = (hash | 1<<44) << 16
	}
	f, err := os.OpenFile(filepath.Join(dir, "runner.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for i := range n {
		off := base + uint64(i)
		ov := windows.Overlapped{Offset: uint32(off), OffsetHigh: uint32(off >> 32)}
		err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
		if err == nil {
			return f, nil
		}
		if err != windows.ERROR_LOCK_VIOLATION {
			f.Close()
			return nil, err
		}
	}
	f.Close()
	return nil, nil
}
