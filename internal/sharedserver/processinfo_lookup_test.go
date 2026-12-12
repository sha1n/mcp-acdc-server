//go:build darwin || linux

package sharedserver

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testProcessInitialized bounds from above the start time of this test
// process: package variables are initialized after it started.
var testProcessInitialized = time.Now()

// startTimeSlack covers the coarsest start time an OS reports: Linux derives
// it from a boot time in whole seconds and clock ticks.
const startTimeSlack = 2 * time.Second

const (
	// helperProcessEnv makes TestProcessInfoHelper_RunsOnlyAsAChildProcess
	// act as the child process of a test; its value is the directory of the
	// socket to serve with no status, or "-" to serve none.
	helperProcessEnv = "ACDC_SHAREDSERVER_TEST_HELPER"
	helperReady      = "ready"
)

// TestProcessInfoHelper_RunsOnlyAsAChildProcess is the body of the child
// process of startHelperProcess, not a test of its own: it holds the
// arguments under test in its argument vector, optionally serves a socket
// that gives no status, and blocks until its stdin closes.
func TestProcessInfoHelper_RunsOnlyAsAChildProcess(t *testing.T) {
	socketDir := os.Getenv(helperProcessEnv)
	if socketDir == "" {
		t.Skip("runs only as the child process of the process info tests")
	}
	if socketDir != "-" {
		startFakeServer(t, socketDir, testIdentity, answerHello(""))
	}
	fmt.Println(helperReady)
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// startHelperProcess starts a child process whose argument vector ends with
// args and returns its PID once it is ready; it serves a socket that gives
// no status in socketDir unless socketDir is "". It is killed in cleanup.
func startHelperProcess(t *testing.T, socketDir string, args ...string) int {
	t.Helper()
	if socketDir == "" {
		socketDir = "-"
	}
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestProcessInfoHelper_RunsOnlyAsAChildProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), helperProcessEnv+"="+socketDir)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	// The line proves the exec done: before it the OS may report the
	// arguments of the forked test process.
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, helperReady+"\n", line)
	return cmd.Process.Pid
}

func TestProcessInfo_ReportsTheStartTimeAndContentDirOfALiveProcess(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		args []string
	}{
		{name: "separate value", args: []string{"--content-dir", dir}},
		{name: "joined value", args: []string{"--content-dir=" + dir}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := time.Now()
			pid := startHelperProcess(t, "", tt.args...)
			after := time.Now()

			startedAt, contentDir := processInfo(pid)

			assert.Equal(t, dir, contentDir)
			require.False(t, startedAt.IsZero(), "the start time of a live process is known")
			assert.WithinRange(t, startedAt, before.Add(-startTimeSlack), after.Add(startTimeSlack))
		})
	}
}

func TestProcessInfo_ARelativeContentDirIsUnknown(t *testing.T) {
	pid := startHelperProcess(t, "", "--content-dir", "docs")

	startedAt, contentDir := processInfo(pid)

	assert.Empty(t, contentDir)
	assert.False(t, startedAt.IsZero(), "the start time does not depend on the content dir")
}

func TestProcessInfo_AProcessWithoutAContentDirHasOnlyAStartTime(t *testing.T) {
	startedAt, contentDir := processInfo(os.Getpid())

	assert.Empty(t, contentDir)
	assert.WithinRange(t, startedAt, testProcessInitialized.Add(-time.Hour), testProcessInitialized.Add(startTimeSlack))
}

func TestProcessInfo_AProcessThatDoesNotExistIsUnknown(t *testing.T) {
	gone := exec.Command("sh", "-c", "exit 0")
	require.NoError(t, gone.Run())

	for name, pid := range map[string]int{
		"exited and reaped": gone.Process.Pid,
		"beyond any PID":    math.MaxInt32,
		"zero":              0,
		"negative":          -1,
	} {
		t.Run(name, func(t *testing.T) {
			startedAt, contentDir := processInfo(pid)

			assert.True(t, startedAt.IsZero(), "start time %v", startedAt)
			assert.Empty(t, contentDir)
		})
	}
}

// The fake server runs in this test process, which has no --content-dir
// argument.
func TestProbeServers_ANoStatusServerHasTheStartTimeOfItsProcess(t *testing.T) {
	dir := newProbeTestDir(t)
	startFakeServer(t, dir, testIdentity, answerHello(""))

	probes := probeServers(t, dir)

	require.Len(t, probes, 1)
	require.Equal(t, ProbeNoStatus, probes[0].State)
	require.Equal(t, os.Getpid(), probes[0].PID)
	assert.WithinRange(t, probes[0].ProcessStartedAt, testProcessInitialized.Add(-time.Hour), testProcessInitialized.Add(startTimeSlack))
	assert.Empty(t, probes[0].ProcessContentDir)
}

func TestProbeServers_ANoStatusServerHasTheContentDirOfItsProcess(t *testing.T) {
	dir := newProbeTestDir(t)
	contentDir := t.TempDir()
	before := time.Now()
	pid := startHelperProcess(t, dir, "--content-dir", contentDir)
	after := time.Now()

	probes := probeServers(t, dir)

	require.Len(t, probes, 1)
	require.Equal(t, ProbeNoStatus, probes[0].State)
	require.Equal(t, pid, probes[0].PID)
	assert.Equal(t, contentDir, probes[0].ProcessContentDir)
	assert.WithinRange(t, probes[0].ProcessStartedAt, before.Add(-startTimeSlack), after.Add(startTimeSlack))
}
