//go:build unix

package app

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// browseSignalsTestChildArg makes this test binary a helper that installs
	// the shared browse signal handler, so the real process end is observed
	// from outside.
	browseSignalsTestChildArg = "-acdc-browse-signals-test-child"
	// browseSignalsBoundEnv replaces the helper's cleanup bound, so a test can
	// tell an exit on a second signal or in finish from one at the bound.
	browseSignalsBoundEnv = "ACDC_APP_TEST_BROWSE_SIGNALS_BOUND"

	// browseSignalsModeBrowse runs RunBrowse in shared mode with freeze
	// candidates; its arguments are the content and endpoint directories.
	browseSignalsModeBrowse = "browse"
	// browseSignalsModeBlocked stands in for a Browse that ignores its
	// context and never returns.
	browseSignalsModeBlocked = "blocked"
	// browseSignalsModeReturns stands in for a Browse that returns at once.
	browseSignalsModeReturns = "returns"
	// browseSignalsModeBarrier stands in for a Browse that has returned, and
	// calls finish only once the test writes a byte on its stdin.
	browseSignalsModeBarrier = "barrier"
	// browseSignalsModeHonoursCtx stands in for a Browse that returns, printing
	// browseSignalsReturned, when its context ends.
	browseSignalsModeHonoursCtx = "honours-ctx"

	browseSignalsInstalled = "installed"
	browseSignalsCancelled = "cancelled"
	browseSignalsReturned  = "returned"
	browseSignalsFinished  = "finished"

	// browseSignalsChildWatchdog ends a helper that no signal ended with
	// browseSignalsChildSurvived.
	browseSignalsChildWatchdog = 10 * time.Second
	browseSignalsChildSurvived = 3
	browseSignalsChildFailed   = 2
	browseSignalsConnectWait   = "20s"
	browseSignalsMarkerWithin  = 5 * time.Second
)

// runBrowseSignalsChild is the helper side of the browse signal tests. It
// prints browseSignalsInstalled once the handler is installed,
// browseSignalsCancelled when its context ends and browseSignalsFinished once
// finish has returned.
func runBrowseSignalsChild(args []string) int {
	if len(args) == 0 {
		return browseSignalsChildFailed
	}
	time.AfterFunc(browseSignalsChildWatchdog, func() { os.Exit(browseSignalsChildSurvived) })
	if args[0] == browseSignalsModeBrowse {
		return runSignalledBrowse(args[1:])
	}
	bound := sharedBrowseCleanupBound
	if v := os.Getenv(browseSignalsBoundEnv); v != "" {
		parsed, err := time.ParseDuration(v)
		if err != nil {
			return browseSignalsChildFailed
		}
		bound = parsed
	}
	if args[0] == browseSignalsModeQueued || args[0] == browseSignalsModeCaptured {
		return runQueuedBrowseSignals(args[0], args[1:], bound)
	}
	ctx, finish := handleSharedBrowseSignals(context.Background(), bound)
	fmt.Println(browseSignalsInstalled)
	go func() {
		<-ctx.Done()
		fmt.Println(browseSignalsCancelled)
	}()
	switch args[0] {
	case browseSignalsModeBlocked:
		time.Sleep(2 * browseSignalsChildWatchdog)
	case browseSignalsModeReturns:
	case browseSignalsModeBarrier:
		fmt.Println(browseSignalsReturned)
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			return browseSignalsChildFailed
		}
	case browseSignalsModeHonoursCtx:
		<-ctx.Done()
		fmt.Println(browseSignalsReturned)
	default:
		return browseSignalsChildFailed
	}
	finish()
	fmt.Println(browseSignalsFinished)
	return 0
}

// runSignalledBrowse runs a shared-mode browse with the CLI's signal handler
// whose every candidate is a freeze fixture, so only a kill ends one.
func runSignalledBrowse(args []string) int {
	if len(args) != 2 {
		return browseSignalsChildFailed
	}
	contentDir, endpointDir := args[0], args[1]
	executable, err := os.Executable()
	if err != nil {
		return browseSignalsChildFailed
	}
	// Set here, not by the test: in the helper's own environment it would
	// make the helper a candidate fixture.
	if err := os.Setenv(candidateModeEnv, "freeze"); err != nil {
		return browseSignalsChildFailed
	}
	flags := pflag.NewFlagSet("browse", pflag.ContinueOnError)
	RegisterBrowseFlags(flags)
	if err := flags.Parse([]string{
		"--content-dir", contentDir, "--server-mode", string(config.ServerModeShared),
		"--shared-server-connect-wait", browseSignalsConnectWait, "--" + noOpenFlag,
	}); err != nil {
		return browseSignalsChildFailed
	}
	params := RunParams{
		LoadSettings:  config.LoadSettingsWithFlags,
		ValidSettings: config.ValidateSettings,
		EndpointDir:   func() (string, error) { return endpointDir, nil },
		Stderr:        os.Stderr,
		Stdout:        os.Stdout,
		SpawnSharedServer: func(id string, grantBy time.Time) sessionproxy.Attempt {
			return startCandidate(executable, nil, id, grantBy)
		},
		SharedBrowseSignals: HandleSharedBrowseSignals,
	}
	if err := RunBrowse(context.Background(), params, flags, identity.Binary{Version: "test"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// browseSignalsChild is a started helper, its stdout lines as they come and
// its stderr.
type browseSignalsChild struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan string
	mu     sync.Mutex
	seen   []string
	stderr bytes.Buffer
	done   chan struct{}
}

// startBrowseSignalsChild starts the helper; a non-empty ignore names the
// signal the helper inherits as ignored, as with the shell trap "" ignore.
func startBrowseSignalsChild(t *testing.T, ignore string, args ...string) *browseSignalsChild {
	t.Helper()
	// A helper under -cover is a coverage-instrumented copy of this binary;
	// without a coverage dir it emits nothing at exit.
	t.Setenv("GOCOVERDIR", "")
	executable := testExecutable(t)
	args = append([]string{browseSignalsTestChildArg}, args...)
	c := &browseSignalsChild{lines: make(chan string, 64), done: make(chan struct{})}
	if ignore != "" {
		// An ignored disposition survives exec, so the helper starts with the
		// signal ignored, as SIGINT is for a background job of a
		// non-interactive shell.
		ignoreExec := `trap "" ` + ignore + `; exec "$0" "$@"`
		c.cmd = exec.Command("sh", append([]string{"-c", ignoreExec, executable}, args...)...)
	} else {
		c.cmd = exec.Command(executable, args...)
	}
	c.cmd.Stderr = &c.stderr
	stdin, err := c.cmd.StdinPipe()
	require.NoError(t, err)
	c.stdin = stdin
	stdout, err := c.cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, c.cmd.Start())
	read := make(chan struct{})
	go func() {
		defer close(read)
		defer close(c.lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			c.mu.Lock()
			c.seen = append(c.seen, scanner.Text())
			c.mu.Unlock()
			c.lines <- scanner.Text()
		}
	}()
	go func() {
		// Every read from the stdout pipe completes before Wait closes it.
		<-read
		_ = c.cmd.Wait()
		close(c.done)
	}()
	t.Cleanup(func() {
		select {
		case <-c.done:
		default:
			_ = c.cmd.Process.Kill()
			<-c.done
		}
	})
	return c
}

// awaitLine requires the helper to print marker within.
func (c *browseSignalsChild) awaitLine(t *testing.T, marker string, within time.Duration) {
	t.Helper()
	timeout := time.After(within)
	for {
		select {
		case line, ok := <-c.lines:
			if !ok {
				<-c.done
				require.FailNow(t, "the helper ended before printing "+marker, c.describe())
			}
			if line == marker {
				return
			}
		case <-timeout:
			require.FailNow(t, "the helper did not print "+marker, c.describe())
		}
	}
}

func (c *browseSignalsChild) signal(t *testing.T, sig syscall.Signal) {
	t.Helper()
	require.NoError(t, c.cmd.Process.Signal(sig))
}

func (c *browseSignalsChild) release(t *testing.T) {
	t.Helper()
	_, err := c.stdin.Write([]byte{1})
	require.NoError(t, err)
}

// awaitExit requires the helper to end within and returns its state.
func (c *browseSignalsChild) awaitExit(t *testing.T, within time.Duration) *os.ProcessState {
	t.Helper()
	select {
	case <-c.done:
		return c.cmd.ProcessState
	case <-time.After(within):
		require.FailNow(t, fmt.Sprintf("the helper did not end within %v", within), c.describe())
		return nil
	}
}

func (c *browseSignalsChild) printed(marker string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Contains(c.seen, marker)
}

// describe is valid once the helper has ended.
func (c *browseSignalsChild) describe() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := "running"
	select {
	case <-c.done:
		state = c.cmd.ProcessState.String()
	default:
	}
	stderr := ""
	if state != "running" {
		stderr = c.stderr.String()
	}
	return fmt.Sprintf("state: %s\nstdout:\n%s\nstderr:\n%s", state, strings.Join(c.seen, "\n"), stderr)
}

// requireSignaledBy requires the helper to have been killed by sig rather
// than to have exited.
func (c *browseSignalsChild) requireSignaledBy(t *testing.T, state *os.ProcessState, sig syscall.Signal) {
	t.Helper()
	ws, ok := state.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	require.True(t, ws.Signaled(), "the helper exited instead of being killed by %v\n%s", sig, c.describe())
	assert.Equal(t, sig, ws.Signal())
}

var browseSignalCases = []struct {
	name string
	sig  syscall.Signal
}{
	{name: "SIGINT", sig: syscall.SIGINT},
	{name: "SIGTERM", sig: syscall.SIGTERM},
}

func TestRunBrowse_SignalAbandonsTheCandidateAndExitsBySignal(t *testing.T) {
	for _, tc := range browseSignalCases {
		t.Run(tc.name, func(t *testing.T) {
			env := newCandidateEnv(t)
			ready := newReadiness(t)
			child := startBrowseSignalsChild(t, "", browseSignalsModeBrowse, env.contentDir, env.endpointDir)
			ready.awaitReadiness(t)

			child.signal(t, tc.sig)

			child.requireSignaledBy(t, child.awaitExit(t, browseSignalsMarkerWithin), tc.sig)
			ready.awaitGone(t, 2*time.Second)
		})
	}
}

func TestHandleSharedBrowseSignals_SecondSignalEndsAtOnce(t *testing.T) {
	for _, tc := range browseSignalCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(browseSignalsBoundEnv, "10s")
			child := startBrowseSignalsChild(t, "", browseSignalsModeBlocked)
			child.awaitLine(t, browseSignalsInstalled, browseSignalsMarkerWithin)
			child.signal(t, tc.sig)
			child.awaitLine(t, browseSignalsCancelled, 2*time.Second)

			child.signal(t, tc.sig)

			child.requireSignaledBy(t, child.awaitExit(t, time.Second), tc.sig)
		})
	}
}

func TestHandleSharedBrowseSignals_CleanupIsBounded(t *testing.T) {
	for _, tc := range browseSignalCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(browseSignalsBoundEnv, "")
			child := startBrowseSignalsChild(t, "", browseSignalsModeBlocked)
			child.awaitLine(t, browseSignalsInstalled, browseSignalsMarkerWithin)

			sent := time.Now()
			child.signal(t, tc.sig)

			state := child.awaitExit(t, 2*time.Second)
			elapsed := time.Since(sent)
			child.requireSignaledBy(t, state, tc.sig)
			assert.GreaterOrEqual(t, elapsed, sharedBrowseCleanupBound, "the helper ended before its cleanup bound")
		})
	}
}

func TestHandleSharedBrowseSignals_NoSignalReturnsNormally(t *testing.T) {
	child := startBrowseSignalsChild(t, "", browseSignalsModeReturns)

	state := child.awaitExit(t, browseSignalsMarkerWithin)

	require.Equal(t, 0, state.ExitCode(), child.describe())
	assert.True(t, child.printed(browseSignalsFinished), child.describe())
}

func TestHandleSharedBrowseSignals_ASignalBeforeFinishNeverReturns(t *testing.T) {
	for _, tc := range browseSignalCases {
		t.Run(tc.name, func(t *testing.T) {
			// A bound longer than the test leaves finish as the only way out.
			t.Setenv(browseSignalsBoundEnv, "10s")
			child := startBrowseSignalsChild(t, "", browseSignalsModeBarrier)
			child.awaitLine(t, browseSignalsReturned, browseSignalsMarkerWithin)
			child.signal(t, tc.sig)
			child.awaitLine(t, browseSignalsCancelled, 2*time.Second)

			child.release(t)

			child.requireSignaledBy(t, child.awaitExit(t, 2*time.Second), tc.sig)
			assert.False(t, child.printed(browseSignalsFinished), "finish returned after a signal\n%s", child.describe())
		})
	}
}

func TestHandleSharedBrowseSignals_InheritedIgnoredSIGINTExits130(t *testing.T) {
	child := startBrowseSignalsChild(t, "INT", browseSignalsModeHonoursCtx)
	child.awaitLine(t, browseSignalsInstalled, browseSignalsMarkerWithin)

	child.signal(t, syscall.SIGINT)

	state := child.awaitExit(t, browseSignalsMarkerWithin)
	ws, ok := state.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	require.False(t, ws.Signaled(), child.describe())
	assert.Equal(t, 128+int(syscall.SIGINT), state.ExitCode(), child.describe())
	assert.False(t, child.printed(browseSignalsFinished), "finish returned after a signal\n%s", child.describe())
}

// Go keeps an inherited ignore only for SIGHUP and SIGINT and installs its
// own SIGTERM handler, so no Go program can see an inherited SIGTERM ignore:
// the helper cleans up and ends by SIGTERM as if it had not been ignored.
func TestHandleSharedBrowseSignals_InheritedIgnoredSIGTERMStillEndsBySIGTERM(t *testing.T) {
	child := startBrowseSignalsChild(t, "TERM", browseSignalsModeHonoursCtx)
	child.awaitLine(t, browseSignalsInstalled, browseSignalsMarkerWithin)

	child.signal(t, syscall.SIGTERM)

	child.requireSignaledBy(t, child.awaitExit(t, browseSignalsMarkerWithin), syscall.SIGTERM)
	assert.True(t, child.printed(browseSignalsReturned), "the helper ended before its Browse returned on the cancellation\n%s", child.describe())
	assert.False(t, child.printed(browseSignalsFinished), "finish returned after a signal\n%s", child.describe())
}
