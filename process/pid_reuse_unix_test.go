//go:build !windows

package process

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// reusablePIDs makes pm see another process at the pid that is stored in the
// result. The process that really has the pid stands for that other one.
func reusablePIDs(pm *ProcessManager) *atomic.Int64 {
	var reused atomic.Int64
	pm.identity = func(pid int) string {
		if int64(pid) == reused.Load() {
			return "another process"
		}
		return processIdentity(pid)
	}
	return &reused
}

// A program can be gone while the manager still counts it as running:
// exec.Cmd.Wait reaps it and then waits for whoever holds its output. If the
// system has given its pid to another process by then, neither that process,
// nor its group, nor its children may get a signal.
func TestStop_SparesAnotherProcessThatGotThePID(t *testing.T) {
	for name, stop := range map[string]func(*ProcessManager, *ManagedProcess) error{
		"stop": func(pm *ProcessManager, proc *ManagedProcess) error {
			return pm.StopProcess(context.Background(), proc)
		},
		"stop that kills at once": func(pm *ProcessManager, proc *ManagedProcess) error {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return pm.StopProcess(ctx, proc)
		},
		"time limit": func(_ *ProcessManager, proc *ManagedProcess) error {
			return proc.cmd.Cancel() // what os/exec calls then
		},
	} {
		t.Run(name, func(t *testing.T) {
			pm := NewProcessManager(ManagerConfig{GracefulTimeout: 100 * time.Millisecond})
			reused := reusablePIDs(pm)
			release := filepath.Join(t.TempDir(), "release")
			proc := NewManagedProcess(ProcessConfig{
				ID: "shell", ProjectPath: t.TempDir(), Command: "sh", Args: []string{"-c", `trap 'echo root-asked' TERM
sh -c 'trap "echo child-asked" TERM; echo pid=$$.; while [ ! -e "$0" ]; do sleep 0.05; done' "$0" &
while [ ! -e "$0" ]; do sleep 0.05; done`, release},
			})
			// os/exec kills the program itself when its context ends. It would not
			// if it had reaped it, as it has in what this test stands for.
			t.Cleanup(proc.cancel)
			proc.cancel = nil
			if err := pm.Start(context.Background(), proc); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the child", func() bool { return printed(proc, "pid=") == 1 })
			child := printedPID(t, proc)

			reused.Store(int64(proc.PID()))
			if err := stop(pm, proc); err != nil {
				t.Errorf("the program is gone, and the stop says: %v", err)
			}
			for who, pid := range map[string]int{"the other process": proc.PID(), "its child": child} {
				if hasReleasedResources(pid) {
					t.Errorf("%s was killed", who)
				}
			}

			// A shell reports the signals it got before it goes on.
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-proc.Done():
			case <-time.After(20 * time.Second):
				t.Fatal("the program did not end")
			}
			if root, child := printed(proc, "root-asked"), printed(proc, "child-asked"); root+child != 0 {
				t.Errorf("the other process was asked to stop %d times and its child %d times, want never", root, child)
			}
		})
	}
}

// The program has ended and nobody else has its pid: what it left in its group
// still gets the stop. The system gives no pid out while a group has its number.
func TestStop_ReachesTheGroupOfAReapedProgram(t *testing.T) {
	for name, tc := range map[string]struct {
		trap  string
		grace time.Duration
	}{
		"asks it":  {trap: `trap "echo asked; exit 0" TERM`, grace: 20 * time.Second},
		"kills it": {trap: `trap "" TERM`, grace: 100 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			// WaitDelay is what keeps the program running in the manager's eyes.
			pm := NewProcessManager(ManagerConfig{GracefulTimeout: 20 * time.Second})
			proc := startShell(t, pm, `sh -c "$0; echo pid=\$\$.; while :; do sleep 0.05; done" &
while [ ! -e "$1" ]; do sleep 0.05; done`, tc.trap, filepath.Join(t.TempDir(), "release"))
			waitUntil(t, "the child", func() bool { return printed(proc, "pid=") == 1 })
			child := printedPID(t, proc)
			if err := os.WriteFile(proc.cmd.Args[4], nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the program to be reaped", func() bool { return !isProcessAlive(proc.PID()) })
			pm.config.GracefulTimeout = tc.grace

			if err := pm.StopProcess(context.Background(), proc); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the child to end", func() bool { return hasReleasedResources(child) })
			if want := tc.grace > time.Second; (printed(proc, "asked") == 1) != want {
				t.Errorf("the child ended after being asked: %v, want %v", !want, want)
			}
		})
	}
}

// A program that starts one with privileges, such as ping, gets another owner. It
// is still the same process, and a stop still ends it.
func TestStop_EndsAProgramThatChangedItsOwner(t *testing.T) {
	pm := NewProcessManager(ManagerConfig{GracefulTimeout: 20 * time.Second})
	var changed atomic.Bool
	pm.identity = func(pid int) string {
		identity := processIdentity(pid)
		if identity != "" && changed.Load() {
			identity += "1"
		}
		return identity
	}
	proc := startShell(t, pm, `trap 'echo asked; exit 0' TERM; echo ready; while :; do sleep 0.05; done`)
	waitUntil(t, "the program", func() bool { return printed(proc, "ready") == 1 })
	changed.Store(true)

	if err := pm.StopProcess(context.Background(), proc); err != nil {
		t.Fatal(err)
	}
	if printed(proc, "asked") != 1 {
		t.Error("the program was not asked to stop")
	}
}

// The tracker's scan of a pid that another process has by now would record that
// process's children as the program's, and the clean-up kills those.
func TestScan_SkipsAnotherProcessThatGotThePID(t *testing.T) {
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	tracker := NewFilePIDTracker(FilePIDTrackerConfig{Path: filepath.Join(t.TempDir(), "pids.json")})
	if err := tracker.saveLocked(PIDTracking{Processes: []TrackedProcess{
		{ID: "ended", PID: os.Getpid(), Identity: "the program that had this pid"},
	}}); err != nil {
		t.Fatal(err)
	}

	tracker.scanDescendants()

	if got := tracker.GetVerifiedDescendants(os.Getpid()); len(got) != 0 {
		t.Errorf("recorded %v, the children of another process", got)
	}
}
