package hub

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/standardbeagle/go-cli-server/socket"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp(shortSocketRoot(), "gcs-")
	if err != nil {
		fmt.Printf("skipping hub socket integration tests: %v\n", err)
		os.Exit(0)
	}

	ln, err := socket.Listen("unix", filepath.Join(dir, "probe.sock"))
	if err != nil {
		_ = os.RemoveAll(dir)
		fmt.Printf("skipping hub socket integration tests: %v\n", err)
		os.Exit(0)
	}
	_ = ln.Close()
	_ = os.RemoveAll(dir) // os.Exit would skip a deferred call

	os.Exit(m.Run())
}

// shortSocketRoot is where tests put their Unix sockets. t.TempDir() nests under
// $TMPDIR and a directory named after the test, and a socket path must fit
// sockaddr_un (108 bytes on Linux, 104 on macOS, whose $TMPDIR alone takes 49).
func shortSocketRoot() string {
	if runtime.GOOS == "windows" {
		return os.TempDir()
	}
	return "/tmp"
}

// shortSocketDir is a fresh 0700 directory for a test's sockets, removed when
// the test ends.
func shortSocketDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp(shortSocketRoot(), "gcs-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove socket directory: %v", err)
		}
	})
	return dir
}

// ShortSocketDir is shortSocketDir for the tests in package hub_test.
var ShortSocketDir = shortSocketDir
