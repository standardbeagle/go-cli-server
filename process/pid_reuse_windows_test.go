//go:build windows

package process

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The system may give a pid out again as soon as Wait has let go of the process.
// The clean-up after the old process must then leave the new one's job alone:
// closing it ends everything in it.
func TestCleanup_SparesTheJobOfAProcessThatGotThePID(t *testing.T) {
	for name, code := range map[string]int{"clean exit": 0, "failure": 3} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			pm := NewProcessManager(ManagerConfig{})
			defer func() { _ = pm.Shutdown(ctx) }()

			reaped, replacement := make(chan struct{}), make(chan int)
			pm.reapedHook = func(proc *ManagedProcess) {
				if proc.ID != "old" {
					return
				}
				close(reaped)
				pid := <-replacement // as if the system had given both the same one
				proc.cmd.Process.Pid = pid
				proc.pid.Store(int32(pid))
			}
			argv := exitCommand(code)
			old, err := pm.StartCommand(ctx, ProcessConfig{ID: "old", ProjectPath: t.TempDir(), Command: argv[0], Args: argv[1:]})
			if err != nil {
				t.Fatal(err)
			}
			receive(t, ctx, reaped)
			current, err := pm.StartCommand(ctx, sleeper("new", t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(current.PID()))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(handle)
			replacement <- current.PID()
			receive(t, ctx, old.Done())

			// A closed job ends its processes without a word to anyone, so this
			// gives it a moment: a negative check has no event to wait for.
			if ev, err := windows.WaitForSingleObject(handle, 500); err != nil || ev != uint32(windows.WAIT_TIMEOUT) {
				t.Fatalf("the new process ended with the old one's clean-up (wait=%d err=%v)", ev, err)
			}
		})
	}
}

// CTRL_BREAK goes to a pid, so another process that has it must not get one. The
// kill goes to the job, which is still the program's.
func TestStop_SparesAnotherProcessThatGotThePID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pm := NewProcessManager(ManagerConfig{})
	pids := make(chan string, 1)
	pids <- "the program"
	pm.identity = func(int) string {
		select {
		case first := <-pids: // at the spawn
			return first
		default:
			return "another process"
		}
	}
	proc, err := pm.StartCommand(ctx, sleeper("dev", t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.signalProcess(proc, syscall.SIGTERM); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("asking it to stop: %v; want ErrProcessDone and no CTRL_BREAK", err)
	}
	if err := pm.StopProcess(ctx, proc); err != nil {
		t.Errorf("stop: %v", err)
	}
	receive(t, ctx, proc.Done())
	// The job is closed and the pid released by now.
	if err := pm.signalProcess(proc, syscall.SIGKILL); err != nil {
		t.Errorf("a kill once it has ended: %v", err)
	}
}
