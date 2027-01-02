package hub_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/standardbeagle/go-cli-server/hub"
	"github.com/standardbeagle/go-cli-server/protocol"
)

// hijackHub runs a hub whose TAKE command is handler, and returns a connection to it.
func hijackHub(t *testing.T, cfg hub.Config, handler hub.CommandHandler) (*hub.Hub, net.Conn) {
	t.Helper()
	cfg.SocketPath = filepath.Join(hub.ShortSocketDir(t), "hub.sock")
	h := hub.New(cfg)
	if err := h.RegisterCommand(hub.CommandDefinition{Verb: "TAKE", Handler: handler}); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Stop(context.Background()) })
	conn, err := net.Dial("unix", cfg.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second)) // bounds a failure, never paces the test
	return h, conn
}

// The handler gets the bytes the parser had read ahead, and after the takeover the
// hub adds nothing: no STATUS frame, no deadline, no frame of the handler's own.
func TestHijack_HandlerOwnsEveryByte(t *testing.T) {
	const quiet = 150 * time.Millisecond // several status intervals and read timeouts
	var second, frame error
	_, conn := hijackHub(t, hub.Config{StatusInterval: 10 * time.Millisecond, ReadTimeout: 30 * time.Millisecond, WriteTimeout: 30 * time.Millisecond},
		func(_ context.Context, c *hub.Connection, _ *protocol.Command) error {
			raw, err := c.Hijack()
			if err != nil {
				return err
			}
			_, second = c.Hijack()
			frame = c.WriteOK("not for this stream")
			lines := bufio.NewReader(raw)
			for range 2 {
				line, err := lines.ReadString('\n')
				if err != nil {
					return err
				}
				if _, err := io.WriteString(raw, "got "+line); err != nil {
					return err
				}
			}
			return nil
		})
	// The command and the first line in one write, so the parser reads both.
	if _, err := io.WriteString(conn, "TAKE;;one\n"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(quiet) // a negative check: nothing may arrive, and no deadline may pass
	if _, err := io.WriteString(conn, "two\n"); err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(conn) // the hub closes the connection once the handler has returned
	if err != nil || string(all) != "got one\ngot two\n" {
		t.Fatalf("read %q, %v", all, err)
	}
	if !errors.Is(second, hub.ErrHijacked) || !errors.Is(frame, hub.ErrHijacked) {
		t.Errorf("second takeover: %v, frame after it: %v, want ErrHijacked", second, frame)
	}
}

// A stopping hub ends a takeover that waits for its peer.
func TestHijack_HubStopEndsIt(t *testing.T) {
	taken, ended := make(chan struct{}), make(chan error, 1)
	h, conn := hijackHub(t, hub.Config{}, func(_ context.Context, c *hub.Connection, _ *protocol.Command) error {
		raw, err := c.Hijack()
		if err != nil {
			return err
		}
		close(taken)
		_, err = raw.Read(make([]byte, 1))
		ended <- err
		return nil
	})
	if _, err := io.WriteString(conn, "TAKE;;"); err != nil {
		t.Fatal(err)
	}
	<-taken
	if n := h.ClientCount(); n != 1 {
		t.Errorf("%d clients during the takeover, want 1", n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := h.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err == nil {
		t.Error("the read went on")
	}
}
