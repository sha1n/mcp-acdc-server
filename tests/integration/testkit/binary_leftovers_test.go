//go:build unix

package testkit

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	leftoverFixtureEnv = "ACDC_TESTKIT_LEFTOVER_FIXTURE"
	leftoverScanTick   = 50 * time.Millisecond
)

// TestLeftoverFixtureProcess is the body of a process the leftover scans
// find, not a test: it echoes stdin lines, which proves it alive, and ends at
// stdin EOF.
func TestLeftoverFixtureProcess(t *testing.T) {
	if os.Getenv(leftoverFixtureEnv) != "1" {
		t.Skip("runs only as the fixture process of the leftover scan tests")
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fmt.Println(scanner.Text())
	}
	os.Exit(0)
}

type leftoverFixture struct {
	path   string
	pid    int
	stdin  *os.File
	lines  *bufio.Scanner
	stdout *os.File
	exited chan struct{}
	state  *os.ProcessState
}

// startLeftoverFixture runs a copy of the test binary at the path of an
// environment copy, so the real patterns match it.
func startLeftoverFixture(t *testing.T, deadline time.Time) *leftoverFixture {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "acdc-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	binDir := filepath.Join(root, "b")
	require.NoError(t, os.Mkdir(binDir, 0o700))
	self, err := os.Executable()
	require.NoError(t, err)
	path := filepath.Join(binDir, "acdc-mcp")
	require.NoError(t, copyExecutable(self, path))

	cmd := exec.Command(path, "-test.run=^TestLeftoverFixtureProcess$")
	cmd.Env = append(os.Environ(), leftoverFixtureEnv+"=1")
	childIn, stdin, err := os.Pipe()
	require.NoError(t, err)
	stdout, childOut, err := os.Pipe()
	require.NoError(t, err)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = childIn, childOut, os.Stderr
	require.NoError(t, cmd.Start())
	_ = childIn.Close()
	_ = childOut.Close()
	f := &leftoverFixture{path: path, pid: cmd.Process.Pid, stdin: stdin, stdout: stdout, lines: bufio.NewScanner(stdout), exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		f.state = cmd.ProcessState
		close(f.exited)
	}()
	t.Cleanup(func() {
		_ = f.stdin.Close()
		select {
		case <-f.exited:
		case <-time.After(time.Until(deadline)):
			t.Errorf("the leftover fixture pid %d did not end at stdin EOF; left running", f.pid)
		}
		_ = f.stdout.Close()
	})
	// A round trip proves the exec done: until then the listing may show the
	// argv of the test binary.
	f.requireAlive(t, deadline)
	return f
}

// requireAlive proves the process alive by a round trip through it.
func (f *leftoverFixture) requireAlive(t *testing.T, deadline time.Time) {
	t.Helper()
	_, err := fmt.Fprintln(f.stdin, "ping")
	require.NoError(t, err, "the leftover fixture is gone")
	require.NoError(t, f.stdout.SetReadDeadline(deadline))
	require.True(t, f.lines.Scan(), "the leftover fixture is gone: %v", f.lines.Err())
	require.Equal(t, "ping", f.lines.Text())
}

// end closes the fixture's stdin and returns once it has exited unsignalled.
func (f *leftoverFixture) end(t *testing.T, deadline time.Time) {
	t.Helper()
	require.NoError(t, f.stdin.Close())
	select {
	case <-f.exited:
	case <-time.After(time.Until(deadline)):
		t.Fatalf("the leftover fixture pid %d did not end at stdin EOF", f.pid)
	}
	status, ok := f.state.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.False(t, status.Signaled(), "the leftover fixture was signalled: %v", status.Signal())
}

func listOnly(pid int) func() ([]suiteProcess, error) {
	return func() ([]suiteProcess, error) {
		all, err := listSuiteProcesses()
		if err != nil {
			return nil, err
		}
		var kept []suiteProcess
		for _, p := range all {
			if p.PID == pid {
				kept = append(kept, p)
			}
		}
		return kept, nil
	}
}

func reportedLines(buf *bytes.Buffer) []string {
	return strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
}

func TestRunScan_ReportsForeignLeftoversAndSignalsNothing(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	fixture := startLeftoverFixture(t, deadline)
	var buf bytes.Buffer

	n, err := reportSuspected(&buf, listOnly(fixture.pid), suspectedPatterns())

	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{
		fmt.Sprintf("binary tier: suspected leftover of another run: pid %d %s (not signalled)", fixture.pid, fixture.path),
	}, reportedLines(&buf))
	fixture.requireAlive(t, deadline)
}

func TestRunScan_WaitsForThisRunsProcessesWithinTheSettle(t *testing.T) {
	deadline := time.Now().Add(guardTestBudget)
	fixture := startLeftoverFixture(t, deadline)
	binaries := []string{fixture.path}
	var buf bytes.Buffer

	n, err := reportRun(&buf, listSuiteProcesses, binaries, 300*time.Millisecond, leftoverScanTick)

	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{
		fmt.Sprintf("binary tier: leftover of this run: pid %d %s (not signalled)", fixture.pid, fixture.path),
	}, reportedLines(&buf))
	fixture.requireAlive(t, deadline)

	fixture.end(t, deadline)
	buf.Reset()
	n, err = reportRun(&buf, listSuiteProcesses, binaries, 5*time.Second, leftoverScanTick)

	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.Empty(t, buf.String())
}

func TestRunScan_IgnoresProcessesOutsideItsPaths(t *testing.T) {
	outside := []suiteProcess{
		{PID: 1001, Argv0: "/opt/homebrew/bin/acdc-mcp"},
		{PID: 1002, Argv0: "/usr/local/bin/acdc-mcp"},
		{PID: 1003, Argv0: "acdc-mcp"},
		{PID: 1004, Argv0: "/tmp/acdc-x/acdc-mcp"},
		{PID: 1005, Argv0: "/tmp/acdc-x/b/acdc-mcp-corpus"},
		{PID: os.Getpid(), Argv0: "/tmp/acdc-x/b/acdc-mcp"},
	}
	control := suiteProcess{PID: 1006, Argv0: "/tmp/acdc-x/b/acdc-mcp"}
	tests := []struct {
		name      string
		processes []suiteProcess
		want      []string
	}{
		{name: "outside its paths", processes: outside},
		{
			name:      "with a control entry",
			processes: append(append([]suiteProcess{}, outside...), control),
			want:      []string{"binary tier: suspected leftover of another run: pid 1006 /tmp/acdc-x/b/acdc-mcp (not signalled)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			list := func() ([]suiteProcess, error) { return tt.processes, nil }

			n, err := reportSuspected(&buf, list, suspectedPatterns())

			require.NoError(t, err)
			assert.Equal(t, len(tt.want), n)
			if tt.want == nil {
				assert.Empty(t, buf.String())
			} else {
				assert.Equal(t, tt.want, reportedLines(&buf))
			}
		})
	}
}
