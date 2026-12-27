//go:build unix

package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// failingHub writes a hub script that prints body to stderr and exits 1
// without ever listening.
func failingHub(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.sh")
	script := "#!/bin/sh\n" + body + "\nexit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// connectFailing auto-starts hub and returns Connect's error and the socket
// path it used.
func connectFailing(t *testing.T, hub, outputPath string) (string, error) {
	t.Helper()
	cfg := AutoStartConfig{
		SocketPath:    filepath.Join(shortSocketDir(t), "hub.sock"),
		HubPath:       hub,
		HubArgs:       []string{"x"},
		StartTimeout:  3 * time.Second,
		RetryInterval: 20 * time.Millisecond,
		MaxRetries:    25,
		OutputPath:    outputPath,
	}
	err := NewAutoStartConn(cfg).Connect()
	if err == nil {
		t.Fatal("Connect succeeded against a hub that never listens")
	}
	if !strings.HasPrefix(err.Error(), "max retries exceeded waiting for hub") {
		t.Fatalf("Connect did not wait for the hub: %v", err)
	}
	return cfg.SocketPath, err
}

func TestAutoStartErrorQuotesHubStderr(t *testing.T) {
	hub := failingHub(t, `echo "socket directory /tmp is not owned by you" >&2`)
	sock, err := connectFailing(t, hub, "")
	msg := err.Error()
	if !strings.HasPrefix(msg, "max retries exceeded waiting for hub") {
		t.Errorf("error lost its reason prefix: %q", msg)
	}
	if !strings.Contains(msg, "socket directory /tmp is not owned by you") {
		t.Errorf("error does not quote the hub's stderr: %q", msg)
	}
	if !strings.Contains(msg, sock+".output.log") {
		t.Errorf("error does not name the output file: %q", msg)
	}
	if !strings.Contains(msg, "exit status 1") {
		t.Errorf("error does not say how the hub exited: %q", msg)
	}
}

func TestAutoStartErrorQuotesOnlyTheTail(t *testing.T) {
	// 20000 bytes of filler, then the line that matters.
	hub := failingHub(t, `i=0; while [ $i -lt 400 ]; do printf '%050d\n' $i >&2; i=$((i+1)); done
echo "LAST-LINE-MARKER" >&2`)
	_, err := connectFailing(t, hub, "")
	msg := err.Error()
	if !strings.Contains(msg, "LAST-LINE-MARKER") {
		t.Errorf("error lost the end of the output: %q", msg)
	}
	if len(msg) > StartupOutputTail+512 {
		t.Errorf("error is %d bytes; the quoted output should be bounded to %d", len(msg), StartupOutputTail)
	}
	if !strings.Contains(msg, ":\n...") {
		t.Errorf("a cut tail should be marked: %q", msg[:min(len(msg), 200)])
	}
}

func TestAutoStartDiscardOutput(t *testing.T) {
	hub := failingHub(t, `echo "should not be captured" >&2`)
	sock, err := connectFailing(t, hub, DiscardHubOutput)
	if strings.Contains(err.Error(), "should not be captured") {
		t.Errorf("discarded output was quoted: %q", err)
	}
	if _, statErr := os.Stat(sock + ".output.log"); !os.IsNotExist(statErr) {
		t.Errorf("an output file was written though output is discarded: %v", statErr)
	}
}

func TestAutoStartOutputRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "out.log")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	hub := failingHub(t, `echo "boom" >&2`)
	_, err := connectFailing(t, hub, link)
	if !strings.Contains(err.Error(), "not captured") {
		t.Errorf("error should say the output was not captured: %q", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep me" {
		t.Errorf("symlink target was overwritten: %q", b)
	}
}

func TestReadOutputTailIgnoresStaleFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.log")
	if err := os.WriteFile(path, []byte("old hub output"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if tail, ok := readOutputTail(path, time.Now()); ok {
		t.Errorf("stale output quoted: %q", tail)
	}
	if tail, ok := readOutputTail(path, time.Time{}); !ok || tail != "old hub output" {
		t.Errorf("readOutputTail = %q, %v", tail, ok)
	}
}
