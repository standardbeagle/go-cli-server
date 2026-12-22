//go:build windows

package client

import (
	"os/exec"
	"testing"
)

// A hub on its starter's console is shut down when that terminal closes, and
// one with no console opens a window for every console program it starts. The
// values are the Win32 constants, spelled out.
func TestHubStartsOnItsOwnHiddenConsole(t *testing.T) {
	cmd := exec.Command("hub.exe")
	setSysProcAttr(cmd)
	flags := cmd.SysProcAttr.CreationFlags
	if flags&0x08000000 == 0 {
		t.Error("CREATE_NO_WINDOW is not set: closing the terminal would stop the hub")
	}
	if flags&0x00000200 == 0 {
		t.Error("CREATE_NEW_PROCESS_GROUP is not set: Ctrl+C in the terminal would reach the hub")
	}
	if flags&0x00000008 != 0 {
		t.Error("DETACHED_PROCESS is set: the hub's console children would open windows")
	}
}
