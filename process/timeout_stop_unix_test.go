//go:build !windows

package process

import (
	"testing"
	"time"
)

func TestTimeoutKillsCleanupInNewSession(t *testing.T) {
	needSetsid(t)
	pm := NewProcessManager(ManagerConfig{
		DefaultTimeout:  time.Second,
		GracefulTimeout: 500 * time.Millisecond,
	})
	proc := startShell(t, pm, `trap 'setsid sh -c "$0" & wait' TERM
tail -f /dev/null & wait`, `echo pid=$$.; exec tail -f /dev/null`)

	select {
	case <-proc.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the program did not end at its time limit")
	}
	pid := printedPID(t, proc)
	if !hasReleasedResources(proc.PID()) {
		t.Error("the program survived its time limit")
	}
	waitUntil(t, "the clean-up command in its own session to end", func() bool {
		return hasReleasedResources(pid)
	})
}
