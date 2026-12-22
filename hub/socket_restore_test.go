package hub

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/standardbeagle/go-cli-server/client"
	"github.com/standardbeagle/go-cli-server/socket"
)

// A temp cleaner deletes a running hub's socket. The hub must become reachable
// again, keep the clients it had, and still stop cleanly.
func TestHubRestoresADeletedSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "gcs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cfg := DefaultConfig()
	cfg.SocketPath = filepath.Join(dir, "h.sock")
	cfg.SocketCheckInterval = 10 * time.Millisecond

	h := New(cfg)
	restored := make(chan error, 8)
	h.SetOnSocketRestored(func(err error) { restored <- err })
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = h.Stop(context.Background())
		}
	})

	before := client.NewConn(client.WithSocketPath(cfg.SocketPath))
	if err := before.EnsureConnected(); err != nil {
		t.Fatal(err)
	}
	defer before.Close()

	// Twice: the replacement listener must be replaceable too.
	for i := 0; i < 2; i++ {
		if err := os.Remove(cfg.SocketPath); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-restored:
			if err != nil {
				t.Fatalf("restore %d: %v", i, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("restore %d: the socket never came back", i)
		}
		if !socket.IsRunning(cfg.SocketPath) {
			t.Fatalf("restore %d: nothing answers on the restored socket", i)
		}
	}

	if err := before.Ping(); err != nil {
		t.Fatalf("a client connected before the delete was dropped: %v", err)
	}
	if h.shutdown.Load() {
		t.Fatal("replacing the listener shut the hub down")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stopped = true
	if err := h.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("Stop waited out its deadline: a goroutine outlived the hub")
	}
	if _, err := os.Lstat(cfg.SocketPath); !os.IsNotExist(err) {
		t.Fatalf("the socket outlived the hub: %v", err)
	}
}
