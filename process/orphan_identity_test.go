package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// orphanFile is the tracking file a crashed daemon left, and a live process.
func orphanFile(t *testing.T) (*FilePIDTracker, *exec.Cmd, <-chan struct{}) {
	t.Helper()
	tracker := NewFilePIDTracker(FilePIDTrackerConfig{Path: filepath.Join(t.TempDir(), "pids.json")})
	if err := tracker.SetDaemonPID(1 << 30); err != nil {
		t.Fatal(err)
	}
	argv := sleepCommand(120)
	cmd := exec.Command(argv[0], argv[1:]...)
	setProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := resumeStartedProcess(cmd); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })
	return tracker, cmd, exited
}

// The pid in the file names another process by now: the one that had it is
// gone, and the system gave the pid away again.
func TestCleanupOrphans_SparesAProcessThatGotTheSamePID(t *testing.T) {
	for name, stored := range map[string]string{
		"the file holds the dead process's identity": processIdentity(os.Getpid()) + "-dead",
		"the file holds no identity":                 "",
	} {
		t.Run(name, func(t *testing.T) {
			tracker, stranger, exited := orphanFile(t)
			pid := stranger.Process.Pid
			if err := tracker.Add("dev", pid, pid, "/project"); err != nil {
				t.Fatal(err)
			}
			tracking := tracker.Load()
			tracking.Processes[0].Identity = stored
			if err := tracker.saveLocked(tracking); err != nil {
				t.Fatal(err)
			}

			killed, err := tracker.CleanupOrphans(os.Getpid())
			if err != nil || killed != 0 {
				t.Errorf("CleanupOrphans = %d, %v; want 0 kills", killed, err)
			}
			select {
			case <-exited:
				t.Error("an unrelated process was killed")
			default: // a kill still under way shows in the count
			}
		})
	}
}

// On every system: an identity that is never captured would spare all orphans.
func TestCleanupOrphans_KillsTheProcessItTracked(t *testing.T) {
	tracker, orphan, exited := orphanFile(t)
	pid := orphan.Process.Pid
	if err := tracker.Add("dev", pid, pid, "/project"); err != nil {
		t.Fatal(err)
	}
	if killed, err := tracker.CleanupOrphans(os.Getpid()); err != nil || killed != 1 {
		t.Errorf("CleanupOrphans = %d, %v; want 1 kill", killed, err)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the orphan is still running")
	}
}
