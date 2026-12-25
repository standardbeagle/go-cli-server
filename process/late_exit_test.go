package process

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/standardbeagle/go-cli-server/script"
)

// An ended process is held right before its end is recorded, and its
// replacement starts. The old one's end must not touch the records by then:
// they describe the replacement.
func TestLateExit_LeavesTheReplacementsRecordsAlone(t *testing.T) {
	for name, code := range map[string]int{"clean exit": 0, "failure": 3} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			tracker := NewFilePIDTracker(FilePIDTrackerConfig{Path: filepath.Join(t.TempDir(), "pids.json")})
			pm := NewProcessManager(ManagerConfig{PIDTracker: tracker})
			scripts := script.NewRegistry()
			pm.SetScriptRegistry(scripts)
			project := t.TempDir()
			entry, err := scripts.Register("dev", project, &script.Config{Run: "dev"})
			if err != nil {
				t.Fatal(err)
			}

			ended, release := make(chan *ManagedProcess), make(chan struct{})
			pm.exitGuardHook = func(proc *ManagedProcess) {
				select {
				case ended <- proc:
					<-release
				case <-release: // the replacement, at the end of the test
				}
			}
			start := func(argv []string) *ManagedProcess {
				t.Helper()
				res, err := pm.StartOrReuse(ctx, ProcessConfig{
					ID: entry.ProcessID, ProjectPath: project, Command: argv[0], Args: argv[1:],
				})
				if err != nil {
					t.Fatal(err)
				}
				return res.Process
			}

			old := start(exitCommand(code))
			select {
			case <-ended:
			case <-ctx.Done():
				t.Fatal("the first process did not end")
			}
			replacement := start(sleepCommand(120))
			defer func() { _ = pm.StopProcess(ctx, replacement) }()
			if replacement == old {
				t.Fatal("the ended process was reused")
			}
			close(release)
			select {
			case <-old.Done():
			case <-ctx.Done():
				t.Fatal("the first process's end was not recorded")
			}

			if got := entry.State(); got != script.StateRunning {
				t.Errorf("the script shows as %v while its replacement runs", got)
			}
			tracked := tracker.Load().Processes
			if len(tracked) != 1 || tracked[0].PID != replacement.PID() {
				t.Errorf("the orphan file holds %+v; want only the replacement, pid %d", tracked, replacement.PID())
			}
		})
	}
}
