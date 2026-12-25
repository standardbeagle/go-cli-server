package process

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const zombieLeaderEnv = "GO_CLI_SERVER_TEST_ZOMBIE_LEADER"

// In the child of the test below: ends the main thread and leaves the others.
func init() {
	if os.Getenv(zombieLeaderEnv) == "" {
		return
	}
	runtime.LockOSThread() // init runs on the main thread
	go func() {
		time.Sleep(time.Minute)
		os.Exit(0)
	}()
	_, _, _ = syscall.Syscall(syscall.SYS_EXIT, 0, 0, 0)
}

// A process whose main thread has ended shows as a zombie while its other
// threads run, or are stuck in a system call after a kill. It counted as gone.
func TestIsZombie_NotWhileAnotherThreadRuns(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), zombieLeaderEnv+"=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	stat := func() string {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		return string(data)
	}
	until(t, "the main thread to end", func() bool { return strings.Contains(stat(), ") Z ") })
	if isZombie(pid) {
		t.Errorf("counts as gone while its threads run: %s", stat())
	}
	_ = cmd.Process.Kill()
	until(t, "the process to end", func() bool { return isZombie(pid) }) // it is not reaped yet
	_ = cmd.Wait()
}

func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
