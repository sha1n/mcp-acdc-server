//go:build unix

package testkit

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/app"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

// LaunchUnderTest is one stdio launch of the runner in a goroutine, with the
// test playing the host on the other end of its stdin and stdout.
type LaunchUnderTest struct {
	t      testing.TB
	stdin  *io.PipeWriter
	stdout *bufio.Reader
	// stdoutPipe is the host end of stdout, owned by the harness: closing it
	// fails a launch write that nobody reads.
	stdoutPipe *io.PipeReader
	stderr     *lockedBuffer
	cancel     context.CancelFunc
	done       chan struct{}
	err        error
	// identity is computed before the launch starts: content edited later
	// in the test must not change the identity the launch ran with.
	identity string
}

// errLaunchReturned closes host stdin once the launch has returned. It wraps
// io.ErrClosedPipe for callers that treat any closed host stream alike, and
// is distinct from every other closure, so WriteLineUnlessEnded can tell a
// launch that ended from host stdin closed too early.
var errLaunchReturned = fmt.Errorf("%w: the launch returned", io.ErrClosedPipe)

type lineResult struct {
	line []byte
	err  error
}

// Launch starts a launch with args whose spawn seam starts in-process shared
// servers.
func (h *SharedServerHarness) Launch(args ...string) *LaunchUnderTest {
	h.t.Helper()
	l := StartLaunch(h.t, h.SessionProxyParams(args), h.Binary, args...)
	h.addLaunch(l)
	return l
}

func (h *SharedServerHarness) addLaunch(l *LaunchUnderTest) {
	h.launchesMu.Lock()
	defer h.launchesMu.Unlock()
	h.launches = append(h.launches, l)
}

// Launches returns every launch started with Launch so far.
func (h *SharedServerHarness) Launches() []*LaunchUnderTest {
	h.launchesMu.Lock()
	defer h.launchesMu.Unlock()
	return slices.Clone(h.launches)
}

// FallbackWarnings counts the fallback warnings written so far by every
// launch started with Launch. A session answers only after its warning is
// written, so once a session has been answered a zero count means no launch
// that has answered was served by a fallback per-session server.
func (h *SharedServerHarness) FallbackWarnings() int {
	h.launchesMu.Lock()
	defer h.launchesMu.Unlock()
	count := 0
	for _, l := range h.launches {
		count += len(l.FallbackWarnings())
	}
	return count
}

// StartLaunch runs the runner with params and args. It owns the host streams
// of params: both the session proxy streams and the per-session transport
// are wired to the same pipes. When a passing test ends, host stdin is closed
// and the launch must return within SharedServerDeadline; when the test has
// failed, or the launch misses that deadline, the launch is torn down.
func StartLaunch(t testing.TB, params app.RunParams, binary identity.Binary, args ...string) *LaunchUnderTest {
	t.Helper()
	return startLaunch(t, params, binary, nil, args...)
}

func startLaunch(t testing.TB, params app.RunParams, binary identity.Binary, gate *LaunchGate, args ...string) *LaunchUnderTest {
	t.Helper()
	flags := LaunchFlags(t, args)
	hostIn, launchIn := io.Pipe()
	launchOut, hostOut := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	l := &LaunchUnderTest{
		t:          t,
		stdin:      launchIn,
		stdout:     bufio.NewReader(launchOut),
		stdoutPipe: launchOut,
		stderr:     &lockedBuffer{},
		cancel:     cancel,
		done:       make(chan struct{}),
		identity:   launchIdentity(flags, binary),
	}
	params.Stdin = hostIn
	params.Stdout = hostOut
	params.CustomIOTransport = &mcp.IOTransport{Reader: hostIn, Writer: hostOut}
	params.Stderr = l.stderr

	gate.join()
	go func() {
		defer close(l.done)
		defer cancel()
		gate.await()
		l.err = app.RunWithDeps(ctx, params, flags, binary)
		// Unblocks host reads and writes still pending on the ended launch.
		hostIn.CloseWithError(errLaunchReturned)
		hostOut.CloseWithError(io.EOF)
	}()
	t.Cleanup(func() {
		// A test that fails before releasing its gate would otherwise leave
		// the launch parked forever and fail the return deadline below.
		gate.Release()
		l.end()
	})
	return l
}

func (l *LaunchUnderTest) end() {
	if !l.t.Failed() {
		l.CloseStdin()
		if ended, _ := l.waitWithin(SharedServerDeadline); ended {
			return
		}
		l.t.Errorf("launch did not return within %s of host stdin EOF", SharedServerDeadline)
	}
	l.tearDown()
}

// tearDown ends a launch that host stdin EOF cannot end, such as one blocked
// writing answers it owes to a host that stopped reading.
func (l *LaunchUnderTest) tearDown() {
	l.cancel()
	_ = l.stdin.CloseWithError(io.ErrClosedPipe)
	_ = l.stdoutPipe.CloseWithError(io.ErrClosedPipe)
	if ended, _ := l.waitWithin(SharedServerDeadline); !ended {
		l.t.Errorf("launch did not return within %s of its teardown", SharedServerDeadline)
	}
}

// WriteLine writes one host line; a newline is appended.
func (l *LaunchUnderTest) WriteLine(line string) {
	l.t.Helper()
	_, err := io.WriteString(l.stdin, line+"\n")
	require.NoError(l.t, err)
}

// WriteLineUnlessEnded writes one host line as WriteLine does, except that a
// launch that ended without reading it does not fail the test. Use it only
// where the launch may end before it reads host stdin, which the launch never
// promises to read.
func (l *LaunchUnderTest) WriteLineUnlessEnded(line string) {
	l.t.Helper()
	_, err := io.WriteString(l.stdin, line+"\n")
	if errors.Is(err, errLaunchReturned) {
		return
	}
	require.NoError(l.t, err)
}

// ReadLine returns the next complete line the launch wrote to host stdout,
// including its newline.
func (l *LaunchUnderTest) ReadLine() []byte {
	l.t.Helper()
	result := make(chan lineResult, 1)
	go func() {
		line, err := l.stdout.ReadBytes('\n')
		result <- lineResult{line: line, err: err}
	}()
	select {
	case r := <-result:
		require.NoError(l.t, r.err)
		return r.line
	case <-time.After(SharedServerDeadline):
		l.t.Fatalf("no host stdout line within %s", SharedServerDeadline)
		return nil
	}
}

// ReadToEOF returns every byte the launch writes to host stdout until the
// launch ends.
func (l *LaunchUnderTest) ReadToEOF() []byte {
	l.t.Helper()
	result := make(chan lineResult, 1)
	go func() {
		rest, err := io.ReadAll(l.stdout)
		result <- lineResult{line: rest, err: err}
	}()
	select {
	case r := <-result:
		require.NoError(l.t, r.err)
		return r.line
	case <-time.After(SharedServerDeadline):
		l.t.Fatalf("host stdout did not end within %s", SharedServerDeadline)
		return nil
	}
}

// Connect initializes an MCP client session over the host streams. Closing
// the session closes host stdin.
func (l *LaunchUnderTest) Connect(ctx context.Context) *mcp.ClientSession {
	l.t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "in-process-host", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: io.NopCloser(l.stdout), Writer: l.stdin}, nil)
	require.NoError(l.t, err)
	l.t.Cleanup(func() {
		if err := session.Close(); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			l.t.Logf("client session closed with: %v", err)
		}
	})
	return session
}

// CloseStdin delivers EOF on host stdin.
func (l *LaunchUnderTest) CloseStdin() {
	if err := l.stdin.Close(); err != nil {
		l.t.Errorf("failed to close host stdin: %v", err)
	}
}

// Wait returns the launch result, failing the test if the launch has not
// returned within d.
func (l *LaunchUnderTest) Wait(d time.Duration) error {
	l.t.Helper()
	ended, err := l.waitWithin(d)
	require.True(l.t, ended, "launch did not return within %s", d)
	return err
}

// Ended reports whether the launch has returned.
func (l *LaunchUnderTest) Ended() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// Stderr returns what the launch has written to its stderr so far.
func (l *LaunchUnderTest) Stderr() string { return l.stderr.String() }

// SharedServerIdentity returns the server identity of the launch's content
// when it started, or "" when its settings do not load.
func (l *LaunchUnderTest) SharedServerIdentity() string { return l.identity }

func launchIdentity(flags *pflag.FlagSet, binary identity.Binary) string {
	settings, err := config.LoadSettingsWithFlags(flags)
	if err != nil {
		return ""
	}
	id, err := identity.Compute(settings, binary)
	if err != nil {
		return ""
	}
	return id
}

func (l *LaunchUnderTest) waitWithin(d time.Duration) (bool, error) {
	select {
	case <-l.done:
		return true, l.err
	case <-time.After(d):
		return false, nil
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
