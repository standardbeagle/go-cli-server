package process

import (
	"context"
	"testing"
	"time"
)

// A caller finds an ended process, does something else, and removes its key.
// Another caller has started the replacement by then: the key is the
// replacement's, and removing it left a process that nothing could stop.
func TestRemove_KeepsAReplacementThatRuns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pm := NewProcessManager(ManagerConfig{})
	defer func() { _ = pm.Shutdown(ctx) }()
	cfg := sleeper("dev", t.TempDir())
	first, err := pm.StartCommand(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.StopProcess(ctx, first); err != nil {
		t.Fatal(err)
	}
	result, err := pm.StartOrReuse(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	for name, remove := range map[string]func() bool{
		"RemoveByPath": func() bool { return pm.RemoveByPath(cfg.ID, cfg.ProjectPath) },
		"Remove":       func() bool { return pm.Remove(cfg.ID) },
	} {
		if remove() {
			t.Errorf("%s says it removed a process that runs", name)
		}
		if got, _ := pm.GetByPath(cfg.ID, cfg.ProjectPath); got != result.Process {
			t.Fatalf("after %s the registry has lost the running process", name)
		}
	}

	if err := pm.StopProcess(ctx, result.Process); err != nil {
		t.Fatal(err)
	}
	if !pm.RemoveByPath(cfg.ID, cfg.ProjectPath) {
		t.Error("an ended process was not removed")
	}
}
