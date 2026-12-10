//go:build windows

package process

import (
	"context"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procIsProcessInJob = kernel32.NewProc("IsProcessInJob")

func isProcessInJob(t *testing.T, process, job windows.Handle) bool {
	t.Helper()
	var result int32
	ret, _, err := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&result)))
	if ret == 0 {
		t.Fatalf("IsProcessInJob: %v", err)
	}
	return result != 0
}

// childPIDs lists the processes whose parent is pid.
func childPIDs(t *testing.T, pid uint32) []uint32 {
	t.Helper()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatalf("process snapshot: %v", err)
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var kids []uint32
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if entry.ParentProcessID == pid {
			kids = append(kids, entry.ProcessID)
		}
	}
	return kids
}

// TestStart_GrandchildSpawnedBeforeJobAssignIsInJob pins that a child cannot
// run before its job object is assigned. postSpawnHook holds Start for a second
// between the spawn and the assignment. When the child ran during that second
// (the job used to be assigned to an already-running process), cmd.exe started
// ping inside it, outside the job, and ping survived TerminateJobObject. With
// the child started suspended, ping can only be created after the job is in
// place, so it is a member.
func TestStart_GrandchildSpawnedBeforeJobAssignIsInJob(t *testing.T) {
	workDir := t.TempDir()
	pm := NewProcessManager(ManagerConfig{HealthCheckPeriod: 0})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = pm.Shutdown(ctx)
	})
	pm.postSpawnHook = func() { time.Sleep(time.Second) }

	proc := NewManagedProcess(ProcessConfig{
		ID: "job-assign", ProjectPath: workDir, WorkingDir: workDir,
		Command: "cmd.exe", Args: []string{"/c", "ping", "-n", "30", "127.0.0.1"},
	})
	if err := pm.Start(context.Background(), proc); err != nil {
		t.Fatalf("Start: %v", err)
	}
	pid := proc.cmd.Process.Pid

	val, ok := jobRegistry.Load(pid)
	if !ok {
		t.Fatalf("no job object registered for pid %d", pid)
	}
	job := val.(windows.Handle)

	var grandchild uint32
	deadline := time.Now().Add(15 * time.Second)
	for grandchild == 0 && time.Now().Before(deadline) {
		if kids := childPIDs(t, uint32(pid)); len(kids) > 0 {
			grandchild = kids[0]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if grandchild == 0 {
		t.Fatalf("cmd.exe (pid %d) started no child within 15s", pid)
	}

	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, grandchild)
	if err != nil {
		t.Fatalf("open grandchild %d: %v", grandchild, err)
	}
	defer windows.CloseHandle(h)

	if !isProcessInJob(t, h, job) {
		t.Fatalf("grandchild %d of pid %d is outside the job: the child ran before the job was assigned", grandchild, pid)
	}

	// And the job takes it down: terminating the job ends the grandchild.
	if err := windows.TerminateJobObject(job, 1); err != nil {
		t.Fatalf("TerminateJobObject: %v", err)
	}
	if ev, err := windows.WaitForSingleObject(h, 10_000); err != nil || ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("grandchild %d still running after TerminateJobObject (wait=%d err=%v)", grandchild, ev, err)
	}
}

// TestStart_ChildRunsAfterResume pins that a suspended start is resumed: an
// ordinary command runs to completion with its output.
func TestStart_ChildRunsAfterResume(t *testing.T) {
	workDir := t.TempDir()
	pm := NewProcessManager(ManagerConfig{HealthCheckPeriod: 0})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = pm.Shutdown(ctx)
	})

	proc := NewManagedProcess(ProcessConfig{
		ID: "resume", ProjectPath: workDir, WorkingDir: workDir,
		Command: "cmd.exe", Args: []string{"/c", "echo", "resumed"},
	})
	if err := pm.Start(context.Background(), proc); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-proc.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("child never finished: it was left suspended")
	}
	if code := proc.ExitCode(); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	out, _ := proc.Stdout()
	if want := "resumed"; !strings.Contains(string(out), want) {
		t.Fatalf("stdout %q does not contain %q", out, want)
	}
}
