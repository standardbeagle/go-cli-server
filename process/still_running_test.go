package process

import (
	"context"
	"errors"
	"slices"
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
	pm.reapedHook = func(*ManagedProcess) { <-die }
	pm.released = func(int) bool { return false }
	waits := 0
	pm.after = func(time.Duration) <-chan time.Time {
		waits++
		expired := make(chan time.Time, 1)
		expired <- time.Time{}
		return expired
	}
	cfg := sleeper("dev", t.TempDir())
	proc, err := pm.StartCommand(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	noPatience, giveUp := context.WithCancel(ctx)
	giveUp() // straight to the kill
	if err := pm.StopProcess(noPatience, proc); !errors.Is(err, ErrStillRunning) {
		t.Errorf("the stop that killed it: %v; want ErrStillRunning", err)
	}
	waits = 0
	if err := pm.StopProcess(ctx, proc); !errors.Is(err, ErrStillRunning) || waits != 2 {
		t.Errorf("a second stop: %v after %d waits; want ErrStillRunning after 2, one for the first stop and one for its own kill", err, waits)
	}
	if _, err := pm.StartOrReuse(ctx, cfg); !errors.Is(err, ErrStillRunning) {
		t.Errorf("starting its replacement: %v; want ErrStillRunning", err)
	}
	if ids, err := pm.StopByProjectPath(ctx, cfg.ProjectPath); len(ids) != 0 || !errors.Is(err, ErrStillRunning) {
		t.Errorf("stopping its project: %v stopped, %v; want none and ErrStillRunning", ids, err)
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

// held starts a process whose end the manager does not learn of until die is
// closed, and begins to stop it. waiting gets one value for each stop, or start
// of a replacement, that begins to wait for it.
func held(t *testing.T, ctx context.Context, pm *ProcessManager, cfg ProcessConfig) (*ManagedProcess, chan struct{}, chan struct{}) {
	t.Helper()
	die, waiting := make(chan struct{}), make(chan struct{}, 8)
	pm.released = func(int) bool { return false }
	pm.after = func(d time.Duration) <-chan time.Time {
		waiting <- struct{}{}
		return time.After(d)
	}
	pm.reapedHook = func(p *ManagedProcess) {
		if p.ID == cfg.ID {
			<-die
		}
	}
	proc, err := pm.StartCommand(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	noPatience, giveUp := context.WithCancel(ctx)
	giveUp() // straight to the kill
	go func() { _ = pm.StopProcess(noPatience, proc) }()
	receive(t, ctx, waiting)
	return proc, die, waiting
}

func receive[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal("timed out")
		panic("unreachable")
	}
}

func sleeper(id, project string) ProcessConfig {
	argv := sleepCommand(120)
	return ProcessConfig{ID: id, ProjectPath: project, Command: argv[0], Args: argv[1:]}
}

// Two callers replace a process while it is being stopped. Both removed the key
// once it was gone, the second one the first one's new process: two ran, one of
// them unknown to the manager.
func TestStartOrReuse_TwoWaitingForAStopStartOneReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pm := NewProcessManager(ManagerConfig{})
	defer func() { _ = pm.Shutdown(ctx) }()
	cfg := sleeper("dev", t.TempDir())
	_, die, waiting := held(t, ctx, pm, cfg)
	started := make(chan *ManagedProcess, 2)
	for range 2 {
		go func() {
			result, err := pm.StartOrReuse(ctx, cfg)
			if err != nil {
				t.Error(err)
				started <- nil
				return
			}
			started <- result.Process
		}()
		receive(t, ctx, waiting)
	}
	close(die)
	if a, b := receive(t, ctx, started), receive(t, ctx, started); a != b {
		t.Errorf("two replacements were started: %v and %v", a, b)
	}
}

// StopAll waits for its slowest process. One that ended first may have been
// replaced by then, and the replacement's key was removed.
func TestStopAll_KeepsAReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pm := NewProcessManager(ManagerConfig{})
	defer func() { _ = pm.Shutdown(ctx) }()
	_, die, waiting := held(t, ctx, pm, sleeper("slow", t.TempDir()))
	quick := sleeper("quick", t.TempDir())
	first, err := pm.StartCommand(ctx, quick)
	if err != nil {
		t.Fatal(err)
	}

	stopped := make(chan error, 1)
	go func() { stopped <- pm.StopAll(ctx) }()
	receive(t, ctx, waiting) // it has its list
	receive(t, ctx, first.Done())
	result, err := pm.StartOrReuse(ctx, quick)
	if err != nil {
		t.Fatal(err)
	}
	close(die)
	if err := receive(t, ctx, stopped); err != nil {
		t.Fatal(err)
	}
	if got, _ := pm.GetByPath(quick.ID, quick.ProjectPath); got != result.Process {
		t.Error("the registry lost the replacement")
	}
}

// A process that is being started has no pid yet, so there was nothing to stop:
// it was left alone, and it ran once the stop was over.
func TestStopByProjectPath_WithdrawsAStartUnderWay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pm := NewProcessManager(ManagerConfig{})
	defer func() { _ = pm.Shutdown(ctx) }()
	registered, spawn := make(chan struct{}), make(chan struct{})
	pm.startGuardHook = func() { close(registered); <-spawn }
	cfg := sleeper("dev", t.TempDir())
	proc := NewManagedProcess(cfg)
	started := make(chan error, 1)
	go func() { started <- pm.Start(ctx, proc) }()
	receive(t, ctx, registered)
	ids, err := pm.StopByProjectPath(ctx, cfg.ProjectPath)
	if err != nil || !slices.Contains(ids, cfg.ID) {
		t.Errorf("%v stopped, %v; want %s", ids, err, cfg.ID)
	}
	close(spawn)
	if err := receive(t, ctx, started); !errors.Is(err, ErrInvalidState) {
		t.Errorf("the start: %v; want ErrInvalidState, it was stopped first", err)
	}
	if pid := proc.PID(); pid > 0 {
		t.Errorf("it runs as pid %d after the stop", pid)
	}
	if state := proc.State(); state != StateStopped || pm.TotalFailed() != 0 {
		t.Errorf("it is %s with %d failures; want stopped with none", state, pm.TotalFailed())
	}
	receive(t, ctx, proc.Done())
}
