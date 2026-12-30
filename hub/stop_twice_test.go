package hub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The hub stops itself on a SHUTDOWN command, and its host stops it too. The
// host's call returned at once while the other was still stopping processes: the
// host exited, and left its processes and the socket's files behind.
func TestStop_WaitsForAStopUnderWay(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SocketPath = filepath.Join(shortSocketDir(t), "hub.sock")
	h := New(cfg)
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	h.wg.Add(1) // work the first stop waits for
	first := make(chan error, 1)
	go func() { first <- h.Stop(context.Background()) }()
	select {
	case <-h.ctx.Done(): // the first stop has begun
	case <-time.After(10 * time.Second):
		t.Fatal("the first stop did not begin")
	}

	impatient, giveUp := context.WithCancel(context.Background())
	giveUp()
	if err := h.Stop(impatient); !errors.Is(err, context.Canceled) {
		t.Errorf("a second stop whose context is over: %v; want context.Canceled", err)
	}

	second := make(chan error, 1)
	go func() { second <- h.Stop(context.Background()) }()
	select {
	case <-second:
		t.Fatal("the second stop returned while the first was still at work")
	case <-time.After(100 * time.Millisecond): // negative check: nothing to await
	}
	h.wg.Done()
	for _, stop := range []chan error{first, second} {
		select {
		case err := <-stop:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a stop did not return")
		}
	}
	if _, err := os.Stat(cfg.SocketPath + ".pid"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the pid file after the stop: %v; want none", err)
	}
}
