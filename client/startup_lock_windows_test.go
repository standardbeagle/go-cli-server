//go:build windows

package client

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// The lock file is removed after the lock is released, so clients open it while
// it is being removed. Each of them must get the lock, alone, or be told it is
// held: any other error would fail its Connect.
func TestStartupLockSurvivesConcurrentRemoval(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "hub.sock.startup.lock")
	var holders, acquired atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				f, err := acquireStartupLock(lockPath)
				if errors.Is(err, errStartupLockHeld) {
					continue
				}
				if err != nil {
					t.Errorf("acquireStartupLock() error = %v", err)
					return
				}
				acquired.Add(1)
				if n := holders.Add(1); n != 1 {
					t.Errorf("%d clients hold the startup lock", n)
				}
				holders.Add(-1)
				releaseStartupLock(f, lockPath)
			}
		}()
	}
	wg.Wait()
	if acquired.Load() == 0 {
		t.Error("no client ever got the lock")
	}
}

// Only a refusal that passes is waited out: one that lasts is reported.
func TestStartupLockReportsALastingRefusal(t *testing.T) {
	lockPath := t.TempDir() // a directory cannot be opened as the lock file
	f, err := acquireStartupLock(lockPath)
	if err == nil {
		releaseStartupLock(f, lockPath)
		t.Fatal("acquireStartupLock() succeeded on a directory")
	}
	if errors.Is(err, errStartupLockHeld) {
		t.Fatalf("acquireStartupLock() error = %v, want the refusal itself", err)
	}
}
