package socket

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func restoreManager(t *testing.T) (*Manager, net.Listener) {
	t.Helper()
	dir, err := os.MkdirTemp("", "gcs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sm := NewManager(Config{Path: filepath.Join(dir, "m.sock")})
	ln, err := sm.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { sm.Close() })
	return sm, ln
}

func requirePIDFile(t *testing.T, sm *Manager) {
	t.Helper()
	data, err := os.ReadFile(sm.pidFile)
	if err != nil || string(data) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("pid file = %q, %v; want this process", data, err)
	}
}

func TestRestoreRebindsADeletedSocket(t *testing.T) {
	sm, old := restoreManager(t)
	if err := os.Remove(sm.Path()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sm.pidFile); err != nil {
		t.Fatal(err)
	}
	if IsRunning(sm.Path()) {
		t.Fatal("premise broken: the socket still answers after its file was deleted")
	}

	ln, err := sm.Restore()
	if err != nil || ln == nil {
		t.Fatalf("Restore = %v, %v; want a new listener", ln, err)
	}
	// Closing the old listener must not take the new socket with it.
	old.Close()
	if !IsRunning(sm.Path()) {
		t.Fatal("nothing answers on the restored socket")
	}
	requirePIDFile(t, sm)
}

func TestRestoreRewritesADeletedPIDFile(t *testing.T) {
	sm, _ := restoreManager(t)
	if err := os.Remove(sm.pidFile); err != nil {
		t.Fatal(err)
	}
	if ln, err := sm.Restore(); ln != nil || err != nil {
		t.Fatalf("Restore = %v, %v; want no new listener", ln, err)
	}
	requirePIDFile(t, sm)
}

func TestRestoreLeavesAPresentSocketAlone(t *testing.T) {
	sm, _ := restoreManager(t)
	if ln, err := sm.Restore(); ln != nil || err != nil {
		t.Fatalf("Restore = %v, %v; want nothing to do", ln, err)
	}
	if !IsRunning(sm.Path()) {
		t.Fatal("the socket no longer answers")
	}
}

func TestRestoreAfterCloseCreatesNothing(t *testing.T) {
	sm, _ := restoreManager(t)
	if err := sm.Close(); err != nil {
		t.Fatal(err)
	}
	if ln, err := sm.Restore(); ln != nil || err != nil {
		t.Fatalf("Restore = %v, %v; want nothing", ln, err)
	}
	if _, err := os.Lstat(sm.Path()); !os.IsNotExist(err) {
		t.Fatalf("Restore made a socket for a closed manager: %v", err)
	}
}
