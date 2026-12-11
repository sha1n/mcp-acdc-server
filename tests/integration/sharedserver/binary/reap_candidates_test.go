//go:build unix

package binary

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/testutil/slogtext"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/require"
)

const reapedChildrenWait = 5 * time.Second

// Every candidate loses the held lock and exits, as an extra candidate of a
// slow cold start does, until the connect wait ends in the per-session
// fallback. The proxy reaps every candidate it started, so once the fallback
// serves, the live proxy has no child process left, not even a zombie.
func TestSessionProxy_ReapsLosingCandidates(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	args := sharedLaunchArgs(testkit.CreateTestContentDir(t, nil),
		"--shared-server-linger", "1s", "--shared-server-connect-wait", "3s")
	endpoints := env.EndpointHarness(t)
	endpoints.Binary = identity.Binary{Version: "dev", Build: "unknown", Executable: env.Binary}
	endpoints.HoldLock(endpoints.Identity(args))

	launch := env.Start(t, args...)
	reportReapDiagnosticsOnFailure(t, env, launch)
	_, err := launch.AwaitStderrRecord(slogtext.Record{
		"level": "WARN", "msg": "Shared server unavailable, continuing as a per-session server", "cause": "connect_wait",
	}, deadline)
	require.NoError(t, err)
	handshake(t, launch, deadline)

	var children []string
	reaped := pollUntil(time.Now().Add(reapedChildrenWait), 50*time.Millisecond, func() bool {
		children = childProcesses(t, launch.PID())
		return len(children) == 0
	})
	require.True(t, reaped, "child processes (pid ppid stat) of the live session proxy %d: %v", launch.PID(), children)
	endSession(t, launch, deadline)
}

// pollUntil evaluates done on the test goroutine, unlike assert.Eventually,
// so a condition that is slow under load still counts and may call require.
func pollUntil(deadline time.Time, interval time.Duration, done func() bool) bool {
	for {
		if done() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(interval)
	}
}

// childProcesses lists "pid ppid stat" of every process whose parent is pid,
// zombies included; ps reports the same columns on Linux and macOS.
func childProcesses(t *testing.T, pid int) []string {
	t.Helper()
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,stat=").Output()
	require.NoError(t, err)
	var children []string
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[1] == strconv.Itoa(pid) {
			children = append(children, strings.TrimSpace(line))
		}
	}
	return children
}
