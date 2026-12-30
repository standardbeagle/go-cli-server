//go:build unix

package socket

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// stoppingDaemon is a process that a hub's pid file names and whose socket is
// closed already. It ends by itself when finish is called; ended then gives how.
func stoppingDaemon(t *testing.T) (sockPath string, matcher func(int) bool, finish func(), ended chan error) {
	t.Helper()
	sockPath = filepath.Join(shortSocketDir(t), "hub.sock")
	cmd := exec.Command("/bin/sh", "-c", "read line; exit 0", sockPath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended = make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if err := os.WriteFile(sockPath+".pid", []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	return sockPath, func(pid int) bool { return pid == cmd.Process.Pid }, func() { _ = stdin.Close() }, ended
}

// starts are the two places that look for a leftover daemon before a new one.
func starts(t *testing.T) map[string]func(string, func(int) bool) {
	starts := map[string]func(string, func(int) bool){
		"Listen": func(path string, matcher func(int) bool) {
			m := NewManager(Config{Path: path, ProcessMatcher: matcher})
			if _, err := m.Listen(); err != nil {
				t.Errorf("Listen: %v", err)
				return
			}
			_ = m.Close()
		},
	}
	if runtime.GOOS == "linux" { // it looks in /proc
		starts["CleanupZombieDaemons"] = func(path string, matcher func(int) bool) {
			CleanupZombieDaemons(path, matcher)
		}
	}
	return starts
}

// A daemon closes its socket first and then stops its processes. The start of
// the next one took it for hung and killed it halfway, and the processes it had
// not stopped yet ran on.
func TestStart_WaitsForAStoppingDaemon(t *testing.T) {
	for name, start := range starts(t) {
		t.Run(name, func(t *testing.T) {
			path, matcher, finish, ended := stoppingDaemon(t)
			started := make(chan struct{})
			go func() { defer close(started); start(path, matcher) }()
			select {
			case err := <-ended:
				t.Fatalf("the stopping daemon was killed: %v", err)
			case <-started:
				t.Fatal("the start did not wait for the stopping daemon")
			case <-time.After(500 * time.Millisecond): // negative check: nothing to await
			}
			finish()
			if err := <-ended; err != nil {
				t.Errorf("the stopping daemon ended by %v, not by itself", err)
			}
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("the start still waits")
			}
		})
	}
}

// A daemon that does not end by itself is hung, and the start replaces it.
func TestStart_KillsAHungDaemon(t *testing.T) {
	defer func(d time.Duration) { stopWait = d }(stopWait)
	stopWait = 50 * time.Millisecond
	for name, start := range starts(t) {
		t.Run(name, func(t *testing.T) {
			path, matcher, _, ended := stoppingDaemon(t)
			start(path, matcher)
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				t.Fatal("the hung daemon still runs")
			}
		})
	}
}

func TestCleanup_CancelledSparesTheDaemon(t *testing.T) {
	path, matcher, finish, ended := stoppingDaemon(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n := CleanupZombieDaemonsContext(ctx, path, matcher); n != 0 {
		t.Errorf("a cancelled clean-up killed %d", n)
	}
	finish()
	if err := <-ended; err != nil {
		t.Errorf("the daemon ended by %v, not by itself", err)
	}
}
