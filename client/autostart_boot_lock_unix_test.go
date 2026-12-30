//go:build unix

package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitForHub derives a timeout from the caller's context after startHub returns.
type bootWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (c bootWaitContext) Deadline() (time.Time, bool) {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return c.Context.Deadline()
}

func TestAutoStartBootLock(t *testing.T) {
	if os.Getenv("GO_TEST_BOOT_DAEMON") == "1" {
		path := os.Args[len(os.Args)-1]
		control, err := net.Dial("unix", path+".ctl")
		if err != nil {
			t.Fatal(err)
		}
		defer control.Close()
		control.SetDeadline(time.Now().Add(15 * time.Second))
		fmt.Fprintln(control, os.Getpid())
		var signal [1]byte
		if _, err := control.Read(signal[:]); err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		control.Read(signal[:]) // Parent closes the connection after both clients connect.
		return
	}

	t.Setenv("GO_TEST_BOOT_DAEMON", "1")
	path := filepath.Join(shortSocketDir(t), "hub")
	control, err := net.ListenUnix("unix", &net.UnixAddr{Name: path + ".ctl", Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	deadline := time.Now().Add(10 * time.Second)
	control.SetDeadline(deadline)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	cfg := AutoStartConfig{
		SocketPath:    path,
		HubPath:       os.Args[0],
		HubArgs:       []string{"-test.run=^TestAutoStartBootLock$", "--", path},
		RetryInterval: 5 * time.Millisecond,
	}
	connect := func(c *AutoStartConn) <-chan error {
		t.Helper()
		t.Cleanup(func() { c.Close() })
		waiting := make(chan struct{}, 1)
		done := make(chan error, 1)
		go func() { done <- c.ConnectContext(bootWaitContext{ctx, waiting}) }()
		select {
		case <-waiting:
		case err := <-done:
			t.Fatalf("returned before startup wait: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return done
	}

	first := NewAutoStartConn(cfg)
	a := connect(first)
	daemon, err := control.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	daemon.SetDeadline(deadline)
	var pid int
	if _, err := fmt.Fscanln(daemon, &pid); err != nil {
		t.Fatal(err)
	}

	cfg.ProcessMatcher = func(candidate int) bool { return candidate == pid }
	second := NewAutoStartConn(cfg)
	b := connect(second)
	if second.startedHub {
		select {
		case <-first.hubExited:
			t.Fatalf("second client started another daemon, first exited: %v", first.hubExitErr)
		default:
			t.Fatal("second client started another daemon")
		}
	}
	if _, err := daemon.Write([]byte{1}); err != nil {
		t.Fatalf("first daemon did not survive startup: %v", err)
	}
	for _, result := range []<-chan error{a, b} {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	lock, err := acquireStartupLock(path + ".startup.lock")
	if err != nil {
		t.Fatalf("startup lock still held: %v", err)
	}
	releaseStartupLock(lock, path+".startup.lock")
}

// A client that is told to stop while its hub boots gives up the wait, not the
// hub. It released the startup lock too, and the next client killed the booting
// hub as a zombie and started another.
func TestAutoStartBootLock_HeldAfterACancelledWait(t *testing.T) {
	path := filepath.Join(shortSocketDir(t), "hub")
	booting := AutoStartConfig{
		SocketPath:    path,
		HubPath:       "/bin/sleep",
		HubArgs:       []string{"35"}, // outlives StartTimeout
		StartTimeout:  30 * time.Second,
		RetryInterval: 5 * time.Millisecond,
	}
	c := NewAutoStartConn(booting)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	waiting := make(chan struct{}, 1)
	done := make(chan error, 1)
	parent, giveUp := context.WithCancel(ctx)
	go func() { done <- c.ConnectContext(bootWaitContext{parent, waiting}) }()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	giveUp()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("the cancelled wait: %v; want context.Canceled", err)
	}

	lockPath := path + ".startup.lock"
	if lock, err := acquireStartupLock(lockPath); !errors.Is(err, errStartupLockHeld) {
		releaseStartupLock(lock, lockPath)
		t.Errorf("the startup lock while the hub boots: %v; want it held", err)
	}

	// The hub answers: nobody can take it for a zombie any more.
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for {
		lock, err := acquireStartupLock(lockPath)
		if err == nil {
			releaseStartupLock(lock, lockPath)
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("the startup lock once the hub answers: %v; want it free", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
}
