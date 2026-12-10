package process

import (
	"fmt"
	"runtime"
)

// exitCommand is a command that exits with code at once, on every platform.
func exitCommand(code int) []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd.exe", "/c", fmt.Sprintf("exit %d", code)}
	}
	if code == 0 {
		return []string{"true"}
	}
	return []string{"sh", "-c", fmt.Sprintf("exit %d", code)}
}

// echoLinesCommand prints line1..lineN, one per line, on every platform.
func echoLinesCommand(n int) []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd.exe", "/c", fmt.Sprintf("for /L %%i in (1,1,%d) do @echo line%%i", n)}
	}
	return []string{"sh", "-c", fmt.Sprintf("i=1; while [ $i -le %d ]; do echo line$i; i=$((i+1)); done", n)}
}

// sleepCommand runs for about seconds, on every platform.
func sleepCommand(seconds int) []string {
	if runtime.GOOS == "windows" {
		return []string{"ping", "-n", fmt.Sprint(seconds + 1), "127.0.0.1"}
	}
	return []string{"sleep", fmt.Sprint(seconds)}
}
