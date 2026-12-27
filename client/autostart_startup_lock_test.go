package client

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A client that finds the startup lock held must wait for the hub the lock's
// holder is starting: it neither fails on the lock nor starts a hub itself.
func TestConnectWaitsOnHeldStartupLock(t *testing.T) {
	dir := shortSocketDir(t)
	socketPath := filepath.Join(dir, "hub.sock")
	lockPath := socketPath + ".startup.lock"
	lock, err := acquireStartupLock(lockPath)
	if err != nil {
		t.Fatalf("acquireStartupLock() error = %v", err)
	}
	defer releaseStartupLock(lock, lockPath)

	// No hub ever comes up here, so a client that waits ends at StartTimeout.
	// HubPath does not exist, so a client that starts a hub fails on that.
	conn := NewAutoStartConn(AutoStartConfig{
		SocketPath:    socketPath,
		HubPath:       filepath.Join(dir, "no-such-hub"),
		StartTimeout:  50 * time.Millisecond,
		RetryInterval: 5 * time.Millisecond,
	})
	err = conn.Connect()
	if err == nil {
		t.Fatal("Connect() succeeded with no hub running")
	}
	if want := "timeout waiting for hub to start"; !strings.Contains(err.Error(), want) {
		t.Fatalf("Connect() error = %q, want it to contain %q", err, want)
	}
}
