package process

import (
	"context"
	"testing"
	"time"
)

func TestStopProcess_StartFinishesAfterFailedSwap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pm := NewProcessManager(ManagerConfig{})
	defer pm.Shutdown(ctx)
	proc := NewManagedProcess(sleeper("dev", t.TempDir()))

	registered, spawn := make(chan struct{}), make(chan struct{})
	started := make(chan error, 1)
	pm.startGuardHook = func() { close(registered); <-spawn }
	pm.stopRetryHook = func() {
		close(spawn)
		if err := receive(t, ctx, started); err != nil {
			t.Fatal(err)
		}
		if state := proc.State(); state != StateRunning {
			t.Fatalf("before retry: got %s, want running", state)
		}
	}

	go func() { started <- pm.Start(ctx, proc) }()
	receive(t, ctx, registered)
	if err := pm.StopProcess(ctx, proc); err != nil {
		t.Fatal(err)
	}
	if state := proc.State(); state != StateStopped {
		t.Fatalf("after stop: got %s, want stopped", state)
	}
}
