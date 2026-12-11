//go:build unix

package binary

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
)

// reportReapDiagnosticsOnFailure registers a cleanup that, when the test has
// failed, logs what a timeout alone does not tell: the proxy's child
// processes, its stderr and the endpoint and log directories. Register it
// after the launch, so it runs before the launch is stopped.
func reportReapDiagnosticsOnFailure(t *testing.T, env *testkit.BinaryEnv, launch *testkit.BinaryLaunch) {
	t.Helper()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		var b strings.Builder
		fmt.Fprintf(&b, "reap diagnostics\n--- child processes of the proxy %d (pid ppid stat command)\n%s", launch.PID(), describeChildren(launch.PID()))
		fmt.Fprintf(&b, "--- proxy stderr\n%s\n", launch.Stderr())
		fmt.Fprintf(&b, "--- endpoint directory %s\n%s", env.EndpointDir(), describeDir(env.EndpointDir(), false))
		fmt.Fprintf(&b, "--- log directory %s\n%s", env.LogDir(), describeDir(env.LogDir(), true))
		t.Log(b.String())
	})
}

func describeChildren(pid int) string {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,stat=,command=").Output()
	if err != nil {
		return fmt.Sprintf("ps: %v\n", err)
	}
	var b strings.Builder
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.Fields(line); len(fields) >= 3 && fields[1] == strconv.Itoa(pid) {
			fmt.Fprintf(&b, "%s\n", strings.TrimSpace(line))
		}
	}
	if b.Len() == 0 {
		return "(none)\n"
	}
	return b.String()
}

// describeDir lists every entry under dir with its mode and size, and with
// withContents the content of each regular file.
func describeDir(dir string, withContents bool) string {
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			fmt.Fprintf(&b, "%s: %v\n", path, err)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			fmt.Fprintf(&b, "%s: %v\n", path, err)
			return nil
		}
		fmt.Fprintf(&b, "%s %d %s\n", info.Mode(), info.Size(), path)
		if withContents && info.Mode().IsRegular() {
			data, _ := os.ReadFile(path)
			fmt.Fprintf(&b, "%s\n", data)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(&b, "%v\n", err)
	}
	return b.String()
}
