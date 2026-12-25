//go:build darwin

package process

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// processIdentity returns the start time and owning uid the kernel keeps for
// pid, or "" when there is no such process. See identity_proc.go.
func processIdentity(pid int) string {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid {
		return ""
	}
	start := info.Proc.P_starttime
	return fmt.Sprintf("%d.%06d:%d", start.Sec, start.Usec, info.Eproc.Ucred.Uid)
}
