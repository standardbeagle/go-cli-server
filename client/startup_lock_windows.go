//go:build windows

package client

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func lockStartupFile(f *os.File) error {
	var overlapped windows.Overlapped
	err := windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0,
		1,
		0,
		&overlapped,
	)
	if err == nil {
		return nil
	}
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errStartupLockHeld
	}
	return err
}

func unlockStartupFile(f *os.File) error {
	var overlapped windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &overlapped)
}

// releaseStartupLock releases the lock and removes the lock file. Windows does
// not remove an open file, so this handle is closed first. For the same reason
// the removal fails, harmlessly, when another client has the file open: its lock
// is never taken away.
func releaseStartupLock(f *os.File, lockPath string) {
	if f == nil {
		return
	}
	_ = unlockStartupFile(f)
	f.Close()
	_ = os.Remove(lockPath)
}
