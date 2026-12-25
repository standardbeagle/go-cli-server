//go:build !windows && !darwin

package process

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"syscall"
)

// processIdentity returns an opaque token capturing the OS-level identity of a
// process so a recycled PID can be distinguished from the original. On Linux it
// combines the process start time (field 22 of /proc/<pid>/stat, monotonic in
// jiffies since boot) with the owning uid. Returns "" when identity cannot be
// determined (no /proc, or the process is already gone): that proves nothing,
// so a caller must not kill on the strength of it.
func processIdentity(pid int) string {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	s := string(data)
	// comm (field 2) is parenthesized and may contain spaces/parens; anchor on
	// the last ')'. After ") " the fields are state(f3), ppid(f4), ... The
	// starttime is field 22 → index 19 in the post-')' slice.
	idx := strings.LastIndexByte(s, ')')
	if idx < 0 || idx+2 >= len(s) {
		return ""
	}
	fields := strings.Fields(s[idx+2:])
	if len(fields) < 20 {
		return ""
	}
	starttime := fields[19]

	uid := "?"
	if fi, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid = fmt.Sprintf("%d", st.Uid)
		}
	}
	return starttime + ":" + uid
}

// isZombie reports whether /proc says the process is in state Z. On a system
// without procfs it conservatively reports false, so callers fall back to their
// timeout rather than assuming an exit that may not have happened.
func isZombie(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	// The comm field is parenthesized and may contain spaces; state follows it.
	close := bytes.LastIndexByte(data, ')')
	if close < 0 || close+2 >= len(data) {
		return false
	}
	return data[close+2] == 'Z'
}
