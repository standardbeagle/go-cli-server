//go:build !windows

package process

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func startShell(t *testing.T, pm *ProcessManager, script string, args ...string) *ManagedProcess {
	t.Helper()
	proc, err := pm.StartCommand(context.Background(), ProcessConfig{
		ID: "shell", ProjectPath: t.TempDir(), Command: "sh", Args: append([]string{"-c", script}, args...),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pm.forceKill(proc) })
	return proc
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func printed(proc *ManagedProcess, text string) int {
	out, _ := proc.Stdout()
	return strings.Count(string(out), text)
}

// A program that starts a command to clean up when it is asked to stop: that
// command runs by the time the stop turns to the descendants, and must finish.
func TestGracefulStop_LetsTheCleanUpCommandFinish(t *testing.T) {
	pm := NewProcessManager(ManagerConfig{GracefulTimeout: 20 * time.Second})
	proc := startShell(t, pm, `trap 'sh -c "echo cleaning; sleep 0.5; echo cleaned"; exit 0' TERM
echo ready
while :; do sleep 0.05; done`)
	waitUntil(t, "the program", func() bool { return printed(proc, "ready") == 1 })
	pm.groupAskedHook = func() {
		waitUntil(t, "the clean-up command", func() bool { return printed(proc, "cleaning") == 1 })
	}

	if err := pm.StopProcess(context.Background(), proc); err != nil {
		t.Fatal(err)
	}
	if printed(proc, "cleaned") != 1 {
		t.Error("the stop ended the program's clean-up command")
	}
}

// Many programs take a second SIGTERM as "stop at once".
func TestGracefulStop_AsksEachProcessOnce(t *testing.T) {
	pm := NewProcessManager(ManagerConfig{})
	release := filepath.Join(t.TempDir(), "release")
	proc := startShell(t, pm, `sh -c 'trap "echo child-asked" TERM; echo ready; while [ ! -e "$0" ]; do sleep 0.05; done; echo child-ends' "$0" &
trap 'echo root-asked' TERM
echo ready
while [ ! -e "$0" ]; do sleep 0.05; done
while [ ! -e "$0.end" ]; do sleep 0.05; done`, release)
	waitUntil(t, "both processes", func() bool { return printed(proc, "ready") == 2 })
	// A signal that is still pending would swallow a second one.
	pm.groupAskedHook = func() {
		waitUntil(t, "the first signal", func() bool {
			return printed(proc, "root-asked") >= 1 && printed(proc, "child-asked") >= 1
		})
	}

	if err := pm.signalProcessGroup(proc.PID(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	// A shell reports the signals it got before it goes on.
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the child to end", func() bool { return printed(proc, "child-ends") == 1 })
	if err := os.WriteFile(release+".end", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-proc.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the program did not end")
	}
	if root, child := printed(proc, "root-asked"), printed(proc, "child-asked"); root != 1 || child != 1 {
		t.Errorf("the program was asked %d times and its child %d times, want once each", root, child)
	}
}

// A descendant in a session of its own does not get the group's signal.
func TestGracefulStop_AsksADescendantOutsideTheGroup(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is not installed")
	}
	pm := NewProcessManager(ManagerConfig{GracefulTimeout: 20 * time.Second})
	proc := startShell(t, pm, `trap : TERM
setsid sh -c 'trap "echo escaped-asked; exit 0" TERM; echo ready; while :; do sleep 0.05; done' &
while [ ! -e "$0" ]; do sleep 0.05; done`, filepath.Join(t.TempDir(), "release"))
	waitUntil(t, "the descendant", func() bool { return printed(proc, "ready") == 1 })

	if err := pm.signalProcessGroup(proc.PID(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the descendant to be asked", func() bool { return printed(proc, "escaped-asked") == 1 })
}
