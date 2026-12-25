package process

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A process that outlives its kill, as one stuck in a system call does. Every
// way to stop or replace it ends with an answer that says so, and it stays in
// the registry until it is gone.
func TestStop_SaysWhenAProcessSurvivesItsKill(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pm := NewProcessManager(ManagerConfig{})
	die := make(chan struct{})
	pm.exitGuardHook = func(*ManagedProcess) { <-die }
	pm.released = func(int) bool { return false }
	pm.after = func(time.Duration) <-chan time.Time {
		expired := make(chan time.Time, 1)
		expired <- time.Time{}
		return expired
	}
	argv := sleepCommand(120)
	cfg := ProcessConfig{ID: "dev", ProjectPath: t.TempDir(), Command: argv[0], Args: argv[1:]}
	proc, err := pm.StartCommand(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	noPatience, giveUp := context.WithCancel(ctx)
	giveUp() // straight to the kill
	if err := pm.StopProcess(noPatience, proc); !errors.Is(err, ErrStillRunning) {
		t.Errorf("the stop that killed it: %v; want ErrStillRunning", err)
	}
	if err := pm.StopProcess(ctx, proc); !errors.Is(err, ErrStillRunning) {
		t.Errorf("a second stop: %v; want ErrStillRunning", err)
	}
	if _, err := pm.StartOrReuse(ctx, cfg); !errors.Is(err, ErrStillRunning) {
		t.Errorf("starting its replacement: %v; want ErrStillRunning", err)
	}
	if ids, _ := pm.StopByProjectPath(ctx, cfg.ProjectPath); len(ids) != 0 {
		t.Errorf("stopping its project reports %v as stopped", ids)
	}
	if got, _ := pm.GetByPath(cfg.ID, cfg.ProjectPath); got != proc {
		t.Error("the registry lost the live process")
	}

	close(die)
	select {
	case <-proc.Done():
	case <-ctx.Done():
		t.Fatal("the process did not end")
	}
	if err := pm.StopProcess(ctx, proc); err != nil {
		t.Errorf("stopping it once it is gone: %v", err)
	}
}
