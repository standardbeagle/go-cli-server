//go:build !windows

package process

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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

// printedPID is the pid the program printed as "pid=N.".
func printedPID(t *testing.T, proc *ManagedProcess) int {
	t.Helper()
	out, _ := proc.Stdout()
	_, after, _ := strings.Cut(string(out), "pid=")
	number, _, _ := strings.Cut(after, ".")
	pid, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("no pid in %q", out)
	}
	identity := processIdentity(pid)
	t.Cleanup(func() {
		if identity != "" && processIdentity(pid) == identity {
			_ = signalKill(pid)
		}
	})
	return pid
}

func needSetsid(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is not installed")
	}
}

func printed(proc *ManagedProcess, text string) int {
	out, _ := proc.Stdout()
	return strings.Count(string(out), text)
}

// cleanUpScript cleans up until the file $0 exists.
const cleanUpScript = `echo cleaning; while [ ! -e "$0" ]; do sleep 0.05; done; echo cleaned`

// finishCleanUp lets the clean-up command end and fails if a signal did before.
func finishCleanUp(t *testing.T, proc *ManagedProcess, release string) {
	t.Helper()
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-proc.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the program did not end")
	}
	// A shell that is asked twice cleans up again: the second one may finish.
	if started, finished := printed(proc, "cleaning"), printed(proc, "cleaned"); started != 1 || finished != 1 {
		t.Errorf("the clean-up command started %d times and finished %d times, want once each", started, finished)
	}
}

// A program that starts a command to clean up when it is asked to stop: that
// command runs by the time the stop turns to the descendants, and must finish.
func TestGracefulStop_LetsTheCleanUpCommandFinish(t *testing.T) {
	for name, program := range map[string]string{
		"started by the program": `trap 'sh -c "$1" "$0"; exit 0' TERM
echo ready
while :; do sleep 0.05; done`,
		"in a session of its own": `trap 'setsid sh -c "$1" "$0" & wait; exit 0' TERM
echo ready
while :; do sleep 0.05; done`,
		"a child that leaves the group": `trap : TERM
sh -c 'trap "exec setsid sh -c \"\$1\" \"\$0\"" TERM; echo ready; while :; do sleep 0.05; done' "$0" "$1" &
while [ ! -e "$0" ]; do sleep 0.05; done
wait`,
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(program, "setsid") {
				needSetsid(t)
			}
			pm := NewProcessManager(ManagerConfig{})
			release := filepath.Join(t.TempDir(), "release")
			proc := startShell(t, pm, program, release, cleanUpScript)
			waitUntil(t, "the program", func() bool { return printed(proc, "ready") == 1 })
			pm.groupAskedHook = func() {
				waitUntil(t, "the clean-up command", func() bool { return printed(proc, "cleaning") == 1 })
			}

			if err := pm.signalProcessGroup(proc.PID(), syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			finishCleanUp(t, proc, release)
		})
	}
}

// A time limit that passes while a stop waits for the clean-up.
func TestGracefulStop_TimeLimitDoesNotAskAgain(t *testing.T) {
	pm := NewProcessManager(ManagerConfig{GracefulTimeout: 20 * time.Second})
	release := filepath.Join(t.TempDir(), "release")
	proc := startShell(t, pm, `trap 'sh -c "$1" "$0"; exit 0' TERM
echo ready
while :; do sleep 0.05; done`, release, cleanUpScript)
	waitUntil(t, "the program", func() bool { return printed(proc, "ready") == 1 })

	stopped := make(chan error, 1)
	go func() { stopped <- pm.StopProcess(context.Background(), proc) }()
	waitUntil(t, "the clean-up command", func() bool { return printed(proc, "cleaning") == 1 })
	if err := proc.cmd.Cancel(); err != nil { // what os/exec calls then
		t.Fatal(err)
	}
	finishCleanUp(t, proc, release)
	if err := <-stopped; err != nil {
		t.Error(err)
	}
}

// The kill after the grace period also reaches a command in a session of its
// own that was started since the stop began.
func TestForcedStop_ReachesACommandStartedDuringTheGracePeriod(t *testing.T) {
	needSetsid(t)
	pm := NewProcessManager(ManagerConfig{GracefulTimeout: 100 * time.Millisecond})
	proc := startShell(t, pm, `trap 'setsid sh -c "trap : TERM; echo pid=\$\$.; while :; do sleep 0.05; done" &' TERM
echo ready
while :; do sleep 0.05; done`)
	waitUntil(t, "the program", func() bool { return printed(proc, "ready") == 1 })
	pm.groupAskedHook = func() {
		waitUntil(t, "the command", func() bool { return printed(proc, "pid=") == 1 })
	}

	if err := pm.StopProcess(context.Background(), proc); err != nil {
		t.Fatal(err)
	}
	pid := printedPID(t, proc)
	waitUntil(t, "the command to be killed", func() bool { return hasReleasedResources(pid) })
}

// A time limit ended the parent of a descendant in a session of its own: a stop
// that follows cannot find it by walking down from the program any more.
func TestForcedStop_ReachesADescendantATimeLimitOrphaned(t *testing.T) {
	needSetsid(t)
	pm := NewProcessManager(ManagerConfig{GracefulTimeout: 100 * time.Millisecond})
	proc := startShell(t, pm, `trap : TERM
sh -c 'setsid sh -c "trap : TERM; echo pid=\$\$.; while :; do sleep 0.05; done" & wait' &
while :; do sleep 0.05; done`)
	waitUntil(t, "the descendant", func() bool { return printed(proc, "pid=") == 1 })
	pid := printedPID(t, proc)
	if err := proc.cmd.Cancel(); err != nil { // what os/exec calls at the time limit
		t.Fatal(err)
	}
	waitUntil(t, "its parent to end", func() bool { return !slices.Contains(findAllDescendants(proc.PID()), pid) })

	if err := pm.StopProcess(context.Background(), proc); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the descendant to be killed", func() bool { return hasReleasedResources(pid) })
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
	needSetsid(t)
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
