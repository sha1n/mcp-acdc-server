//go:build unix

package app

import (
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

const (
	// candidateModeEnv makes this test binary a candidate fixture of the
	// named mode; every mode uses handoffFD as its handoff.
	candidateModeEnv = "ACDC_APP_TEST_CANDIDATE_MODE"
	// candidateModeFromArgs takes the mode from the first argument after the
	// handoff flag, so one test can start candidates of different modes.
	candidateModeFromArgs = "from-args"
	candidateResultEnv    = "ACDC_APP_TEST_RESULT"
	// candidateReadyEnv names a Unix socket the fixture connects to without
	// close-on-exec and writes its readiness byte on. The connection lives as
	// long as the fixture, or the process it execs, so EOF after the
	// readiness byte proves that process is gone.
	candidateReadyEnv = "ACDC_APP_TEST_READY"
	candidateDelayEnv = "ACDC_APP_TEST_DELAY"
	// candidateHoldEnv names a Unix socket a claim-hold fixture reads until
	// the test closes it. Stdin cannot hold it: a candidate's stdin is
	// /dev/null.
	candidateHoldEnv = "ACDC_APP_TEST_HOLD"

	candidateExitEarlyStatus   = 3
	candidateFixtureFailed     = 4
	candidateFixtureWatchdog   = 5
	candidateRetireWithin      = 10 * time.Second
	candidateFreezeSeconds     = "60"
	candidateDefaultClaimDelay = "0s"
)

// runCandidateFixture runs the fixture mode with fd 3 as its handoff and
// returns its exit status.
func runCandidateFixture(mode string) int {
	if mode == "real" {
		return runHandoffCandidateChild(os.Args[1:])
	}
	time.AfterFunc(spawnChildWatchdog, func() { os.Exit(candidateFixtureWatchdog) })
	if mode == candidateModeFromArgs {
		// argv: executable, identity flag, identity, handoff flag, mode.
		if len(os.Args) < 5 {
			return candidateFixtureFailed
		}
		mode = os.Args[4]
	}
	if mode == "report-fds" {
		return reportSocketFDs()
	}
	if mode == "exit-early" {
		return candidateExitEarlyStatus
	}
	if err := unix.SetNonblock(handoffFD, false); err != nil {
		return candidateFixtureFailed
	}
	if err := runHandoffFixture(mode); err != nil {
		return candidateFixtureFailed
	}
	return 0
}

func runHandoffFixture(mode string) error {
	switch mode {
	case "claim-exit":
		return claimAndRecordReply()
	case "claim-hold":
		return claimAndHold()
	case "freeze":
		return freeze()
	case "late-claim":
		delay, err := time.ParseDuration(envOr(candidateDelayEnv, candidateDefaultClaimDelay))
		if err != nil {
			return err
		}
		time.Sleep(delay)
		return claimAndRecordReply()
	case "wrong-byte":
		if _, err := unix.Write(handoffFD, []byte{'X'}); err != nil {
			return err
		}
		_, _ = unix.Read(handoffFD, make([]byte, 1))
		return nil
	default:
		return errors.New("unknown candidate fixture mode " + mode)
	}
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// claimAndRecordReply claims, reads the spawner's one-byte reply, if any,
// into the result file, and ends.
func claimAndRecordReply() error {
	if _, err := unix.Write(handoffFD, []byte{handoffClaim}); err != nil {
		return err
	}
	reply := make([]byte, 1)
	n, err := unix.Read(handoffFD, reply)
	if err != nil || n == 0 {
		return nil
	}
	if path := os.Getenv(candidateResultEnv); path != "" {
		return os.WriteFile(path, reply, 0o600)
	}
	return nil
}

// claimAndHold connects to the hold socket before it claims, so a granted
// fixture cannot miss the release.
func claimAndHold() error {
	hold, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return err
	}
	if err := unix.Connect(hold, &unix.SockaddrUnix{Name: os.Getenv(candidateHoldEnv)}); err != nil {
		return err
	}
	if _, err := unix.Write(handoffFD, []byte{handoffClaim}); err != nil {
		return err
	}
	reply := make([]byte, 1)
	if n, err := unix.Read(handoffFD, reply); err != nil || n == 0 || reply[0] != handoffGrant {
		return errors.New("the candidate was not granted")
	}
	if err := signalReadiness(); err != nil {
		return err
	}
	// The test closes its listener to release the hold, which ends this read
	// with EOF or a reset.
	_, _ = unix.Read(hold, make([]byte, 1))
	return nil
}

// freeze stands in for a candidate frozen before it reaches the exchange: the
// process it execs keeps the handoff and the readiness connection open and never
// claims.
func freeze() error {
	if err := signalReadiness(); err != nil {
		return err
	}
	return syscall.Exec("/bin/sleep", []string{"sleep", candidateFreezeSeconds}, os.Environ())
}

// signalReadiness writes the readiness byte, if a readiness socket is set, on
// a connection it leaves open and inheritable.
func signalReadiness() error {
	path := os.Getenv(candidateReadyEnv)
	if path == "" {
		return nil
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return err
	}
	if err := unix.Connect(fd, &unix.SockaddrUnix{Name: path}); err != nil {
		return err
	}
	_, err = unix.Write(fd, []byte{1})
	return err
}

func reportSocketFDs() int {
	var sockets []string
	for fd := 0; fd < 256; fd++ {
		var stat unix.Stat_t
		if unix.Fstat(fd, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFSOCK {
			sockets = append(sockets, strconv.Itoa(fd))
		}
	}
	if err := os.WriteFile(os.Getenv(candidateResultEnv), []byte(strings.Join(sockets, "\n")), 0o600); err != nil {
		return candidateFixtureFailed
	}
	return 0
}

// readiness is the test's end of the fixtures' readiness socket.
type readiness struct {
	listener *net.UnixListener
	conn     net.Conn
}

// newReadiness listens on the socket every fixture started later in the test
// finds through its environment.
func newReadiness(t *testing.T) *readiness {
	t.Helper()
	// The test's own temp dir can exceed the platform's socket path limit.
	dir, err := os.MkdirTemp("/tmp", "acdc-ready-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	require.NoError(t, err)
	r := &readiness{listener: listener}
	t.Cleanup(func() {
		_ = listener.Close()
		if r.conn != nil {
			_ = r.conn.Close()
		}
	})
	t.Setenv(candidateReadyEnv, path)
	return r
}

// awaitReadiness accepts the first fixture's connection and reads its
// readiness byte.
func (r *readiness) awaitReadiness(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(candidateRetireWithin)
	require.NoError(t, r.listener.SetDeadline(deadline))
	conn, err := r.listener.Accept()
	require.NoError(t, err, "the fixture never connected")
	r.conn = conn
	require.NoError(t, conn.SetReadDeadline(deadline))
	_, err = io.ReadFull(conn, make([]byte, 1))
	require.NoError(t, err, "the fixture never signalled readiness")
}

// awaitGone requires the fixture's connection to reach EOF within, which
// after the readiness byte means every process holding it has died.
func (r *readiness) awaitGone(t *testing.T, within time.Duration) {
	t.Helper()
	require.NoError(t, r.conn.SetReadDeadline(time.Now().Add(within)))
	_, err := io.Copy(io.Discard, r.conn)
	require.NoError(t, err, "a process still holds the fixture's readiness connection")
}

// holdSocket keeps claim-hold fixtures running until it is released. The
// fixtures' connections wait in its backlog unaccepted, so closing it
// releases every one of them.
type holdSocket struct {
	listener *net.UnixListener
	once     sync.Once
}

func newHoldSocket(t *testing.T) *holdSocket {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "acdc-hold-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	require.NoError(t, err)
	t.Setenv(candidateHoldEnv, path)
	h := &holdSocket{listener: listener}
	t.Cleanup(h.release)
	return h
}

func (h *holdSocket) release() { h.once.Do(func() { _ = h.listener.Close() }) }

// attemptProbe observes an attempt through its hooks.
type attemptProbe struct {
	bound       chan struct{}
	attempt     *candidateAttempt
	waits       atomic.Int32
	kills       atomic.Int32
	pid         atomic.Int64
	stateAtWait atomic.Int32
}

func newAttemptProbe() *attemptProbe {
	return &attemptProbe{bound: make(chan struct{})}
}

// bind hands the probe its attempt; hooks that need the attempt wait for it,
// since they may run before startCandidateWith returns.
func (p *attemptProbe) bind(a *candidateAttempt) *candidateAttempt {
	p.attempt = a
	close(p.bound)
	return a
}

func (p *attemptProbe) await() *candidateAttempt {
	<-p.bound
	return p.attempt
}

func (p *attemptProbe) hooks() attemptHooks {
	return attemptHooks{wait: p.reapingWait, onKill: p.countKill}
}

func (p *attemptProbe) countKill() { p.kills.Add(1) }

// reapingWait records the state and PID under the attempt's mutex, then reaps
// through the attempt's own process handle, the only waiter, and reports the
// status as cmd.Wait does.
func (p *attemptProbe) reapingWait() (*os.ProcessState, error) {
	a := p.await()
	a.mu.Lock()
	state, process := a.state, a.process
	a.mu.Unlock()
	p.stateAtWait.Store(int32(state))
	p.waits.Add(1)
	p.pid.Store(int64(process.Pid))
	ps, err := process.Wait()
	if err == nil && !ps.Success() {
		err = &exec.ExitError{ProcessState: ps}
	}
	return ps, err
}

// requireReapedOnce requires the probe's single wait to have reaped the
// candidate: no child of that PID is left.
func (p *attemptProbe) requireReapedOnce(t *testing.T) {
	t.Helper()
	require.Equal(t, int32(1), p.waits.Load(), "the candidate is waited for exactly once")
	_, err := unix.Wait4(int(p.pid.Load()), nil, unix.WNOHANG, nil)
	assert.ErrorIs(t, err, unix.ECHILD, "the candidate was reaped")
}

// startFixture starts this test binary as a candidate fixture of mode. A
// cleanup abandons the attempt and waits for its retirement, so a failing
// test leaves no candidate behind.
func startFixture(t *testing.T, mode string, grantBy time.Time, hooks attemptHooks, probe *attemptProbe) *candidateAttempt {
	t.Helper()
	t.Setenv(candidateModeEnv, mode)
	// A child under -cover is a coverage-instrumented copy of this binary;
	// without a coverage dir it emits nothing at exit.
	t.Setenv("GOCOVERDIR", "")
	a := startCandidateWith(testExecutable(t), nil, spawnTestIdentity, grantBy, hooks)
	if probe != nil {
		probe.bind(a)
	}
	t.Cleanup(func() { abandonAndAwait(t, a) })
	return a
}

func testExecutable(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	return executable
}

func abandonAndAwait(t *testing.T, a sessionproxy.Attempt) {
	t.Helper()
	a.Abandon()
	select {
	case <-a.Retired():
	case <-time.After(candidateRetireWithin):
		t.Errorf("the attempt never retired")
	}
}

func awaitRetired(t *testing.T, a sessionproxy.Attempt) sessionproxy.Retirement {
	t.Helper()
	select {
	case <-a.Retired():
		return a.Retirement()
	case <-time.After(candidateRetireWithin):
		require.FailNow(t, "the attempt never retired")
		return sessionproxy.Retirement{}
	}
}

func requireGranted(t *testing.T, a sessionproxy.Attempt) {
	t.Helper()
	select {
	case <-a.Granted():
	case <-time.After(candidateRetireWithin):
		require.FailNow(t, "the attempt was never granted")
	}
}

func assertNeverGranted(t *testing.T, a sessionproxy.Attempt) {
	t.Helper()
	select {
	case <-a.Granted():
		assert.Fail(t, "an ungranted attempt's Granted closed")
	default:
	}
}

// waitStatus returns the wait status a Retirement.Err carries.
func waitStatus(t *testing.T, err error) syscall.WaitStatus {
	t.Helper()
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	ws, ok := exitErr.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	return ws
}

func requireKilled(t *testing.T, r sessionproxy.Retirement) {
	t.Helper()
	ws := waitStatus(t, r.Err)
	require.True(t, ws.Signaled(), "the candidate was not killed: %v", r.Err)
	assert.Equal(t, syscall.SIGKILL, ws.Signal())
}

// barrier blocks a hook until the test releases it, and reports when the
// hook was reached.
type barrier struct {
	reached chan struct{}
	release chan struct{}
	freed   sync.Once
}

func newBarrier(t *testing.T) *barrier {
	b := &barrier{reached: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(b.free)
	return b
}

func (b *barrier) hook() {
	close(b.reached)
	<-b.release
}

func (b *barrier) free() { b.freed.Do(func() { close(b.release) }) }

func (b *barrier) awaitReached(t *testing.T) {
	t.Helper()
	select {
	case <-b.reached:
	case <-time.After(candidateRetireWithin):
		require.FailNow(t, "the hook was never reached")
	}
}

func farGrantDeadline() time.Time { return time.Now().Add(spawnChildWatchdog) }

func TestAttempt_GrantsOnClaimAndNeverSignalsAfterwards(t *testing.T) {
	result := filepath.Join(t.TempDir(), "result")
	t.Setenv(candidateResultEnv, result)
	probe := newAttemptProbe()

	a := startFixture(t, "claim-exit", farGrantDeadline(), attemptHooks{onKill: probe.countKill}, nil)

	requireGranted(t, a)
	r := awaitRetired(t, a)
	assert.Equal(t, sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant}, r)
	data, err := os.ReadFile(result)
	require.NoError(t, err)
	assert.Equal(t, string(handoffGrant), string(data))
	assert.Zero(t, probe.kills.Load(), "a granted candidate is never signalled")
}

func TestAttempt_AbandonAfterReadinessKillsAndReapsOnce(t *testing.T) {
	ready := newReadiness(t)
	probe := newAttemptProbe()
	a := startFixture(t, "freeze", farGrantDeadline(), probe.hooks(), probe)
	ready.awaitReadiness(t)

	a.Abandon()

	r := awaitRetired(t, a)
	assert.Equal(t, sessionproxy.RetiredAbandoned, r.Reason)
	requireKilled(t, r)
	probe.requireReapedOnce(t)
	ready.awaitGone(t, 2*time.Second)
	assertNeverGranted(t, a)
}

func TestAttempt_ClaimAtOrAfterTheGrantDeadlineIsDenied(t *testing.T) {
	t.Run("a claim judged at the deadline", func(t *testing.T) {
		t.Setenv(candidateDelayEnv, "100ms")
		grantBy := farGrantDeadline()

		a := startFixture(t, "late-claim", grantBy, attemptHooks{now: func() time.Time { return grantBy }}, nil)

		r := awaitRetired(t, a)
		assert.Equal(t, sessionproxy.RetiredGrantExpired, r.Reason)
		requireKilled(t, r)
		assertNeverGranted(t, a)
	})
	t.Run("no claim before the read deadline", func(t *testing.T) {
		t.Setenv(candidateReadyEnv, "")
		grantBy := time.Now().Add(300 * time.Millisecond)

		a := startFixture(t, "freeze", grantBy, attemptHooks{}, nil)

		r := awaitRetired(t, a)
		assert.False(t, time.Now().Before(grantBy), "the attempt retired before its grant deadline")
		assert.Equal(t, sessionproxy.RetiredGrantExpired, r.Reason)
		requireKilled(t, r)
		assertNeverGranted(t, a)
	})
}

func TestAttempt_GrantAndAbandonLinearizeUnderTheMutex(t *testing.T) {
	for i := range 50 {
		t.Run("abandon before the decision "+strconv.Itoa(i), func(t *testing.T) {
			decision := newBarrier(t)
			a := startFixture(t, "claim-exit", farGrantDeadline(), attemptHooks{beforeDecision: decision.hook}, nil)
			decision.awaitReached(t)

			a.Abandon()
			decision.free()

			r := awaitRetired(t, a)
			assert.Equal(t, sessionproxy.RetiredAbandoned, r.Reason)
			assertNeverGranted(t, a)
		})
		t.Run("abandon after the grant "+strconv.Itoa(i), func(t *testing.T) {
			a := startFixture(t, "claim-exit", farGrantDeadline(), attemptHooks{}, nil)
			requireGranted(t, a)

			a.Abandon()

			assert.Equal(t, sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant}, awaitRetired(t, a))
		})
	}
}

func TestAttempt_GrantWriteFailureClosesTheEndAndSendsNoSignal(t *testing.T) {
	result := filepath.Join(t.TempDir(), "result")
	t.Setenv(candidateResultEnv, result)
	probe := newAttemptProbe()
	hooks := attemptHooks{
		beforeGrant: func() { _ = probe.await().parent.Close() },
		onKill:      probe.countKill,
	}

	a := startFixture(t, "claim-exit", farGrantDeadline(), hooks, probe)

	requireGranted(t, a)
	assert.Equal(t, sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant}, awaitRetired(t, a))
	assert.Zero(t, probe.kills.Load(), "a granted candidate is never signalled")
	assert.NoFileExists(t, result, "the candidate read EOF instead of a grant")
}

func TestAttempt_StartFailureClosesBothEnds(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	// The first socket conn of the process initialises the poller, whose
	// descriptors would otherwise count as a leak.
	warmUpPoller(t)
	before := openFDCount(t)

	a := startCandidate(missing, nil, spawnTestIdentity, farGrantDeadline())

	r := awaitRetired(t, a)
	assert.Equal(t, sessionproxy.RetiredStartFailed, r.Reason)
	require.ErrorIs(t, r.Err, fs.ErrNotExist)
	assert.Equal(t, before, openFDCount(t), "every descriptor of the attempt is closed")
	assertNeverGranted(t, a)
}

func warmUpPoller(t *testing.T) {
	t.Helper()
	a, b := streamSocketpair(t)
	require.NoError(t, connOfFD(t, a).Close())
	require.NoError(t, connOfFD(t, b).Close())
}

func openFDCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	require.NoError(t, err)
	return len(entries)
}

func TestAttempt_SpawnerEndsAreNotInheritedByAConcurrentExec(t *testing.T) {
	const concurrent = 20
	hold := newHoldSocket(t)
	t.Setenv(candidateModeEnv, "claim-hold")
	t.Setenv(candidateReadyEnv, "")
	t.Setenv("GOCOVERDIR", "")
	executable := testExecutable(t)
	reports := t.TempDir()
	start := make(chan struct{})
	attempts := make([]*candidateAttempt, concurrent)
	execErrs := make([]error, concurrent)
	var wg sync.WaitGroup
	for i := range concurrent {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			attempts[i] = startCandidate(executable, nil, spawnTestIdentity, farGrantDeadline())
		}()
		go func() {
			defer wg.Done()
			<-start
			cmd := exec.Command(executable)
			cmd.Env = append(environWithout(candidateModeEnv),
				candidateModeEnv+"=report-fds",
				candidateResultEnv+"="+filepath.Join(reports, strconv.Itoa(i)))
			execErrs[i] = cmd.Run()
		}()
	}

	close(start)
	wg.Wait()

	for _, a := range attempts {
		t.Cleanup(func() { abandonAndAwait(t, a) })
	}
	for i := range concurrent {
		require.NoError(t, execErrs[i])
		data, err := os.ReadFile(filepath.Join(reports, strconv.Itoa(i)))
		require.NoError(t, err)
		assert.Empty(t, string(data), "a concurrent exec inherited a socket")
	}
	for _, a := range attempts {
		requireGranted(t, a)
	}
	hold.release()
	for _, a := range attempts {
		assert.Equal(t, sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant}, awaitRetired(t, a))
	}
}

func TestAttempt_WaitBeginsOnlyAfterLeavingPending(t *testing.T) {
	probe := newAttemptProbe()

	a := startFixture(t, "exit-early", farGrantDeadline(), probe.hooks(), probe)

	r := awaitRetired(t, a)
	assert.Equal(t, sessionproxy.RetiredDenied, r.Reason)
	assert.Equal(t, candidateExitEarlyStatus, waitStatus(t, r.Err).ExitStatus())
	probe.requireReapedOnce(t)
	assert.Equal(t, int32(attemptRetiring), probe.stateAtWait.Load(), "the wait began before the attempt left pending")
	assertNeverGranted(t, a)
}

func TestAttempt_AbandonDuringStartKillsWhenStartReturns(t *testing.T) {
	t.Setenv(candidateReadyEnv, "")
	started := newBarrier(t)

	a := startFixture(t, "freeze", farGrantDeadline(), attemptHooks{afterStart: started.hook}, nil)
	started.awaitReached(t)
	a.Abandon()
	started.free()

	r := awaitRetired(t, a)
	assert.Equal(t, sessionproxy.RetiredAbandoned, r.Reason)
	requireKilled(t, r)
	assertNeverGranted(t, a)
}

func TestAttempt_WaitErrorWithoutProcessStateNeverRetires(t *testing.T) {
	errWait := errors.New("wait failed without a status")
	probe := newAttemptProbe()
	reaped := make(chan bool, 1)
	hooks := attemptHooks{wait: func() (*os.ProcessState, error) {
		ps, err := probe.reapingWait()
		reaped <- ps != nil && err == nil
		return nil, errWait
	}}
	t.Setenv(candidateModeEnv, "claim-exit")
	t.Setenv("GOCOVERDIR", "")

	a := probe.bind(startCandidateWith(testExecutable(t), nil, spawnTestIdentity, farGrantDeadline(), hooks))

	select {
	case ok := <-reaped:
		require.True(t, ok, "the candidate was not reaped")
	case <-time.After(candidateRetireWithin):
		require.FailNow(t, "the attempt never waited for the candidate")
	}
	select {
	case <-a.Retired():
		assert.Fail(t, "an attempt whose exit cannot be proven retired")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestStartCandidate_TheChildLeadsItsOwnSession(t *testing.T) {
	deadline := time.Now().Add(spawnChildWatchdog)
	rendezvous := newSpawnRendezvous(t)
	executable := testExecutable(t)

	var a *candidateAttempt
	requireReturnsBeforeRelease(t, deadline, func() error {
		a = startCandidate(executable, nil, spawnTestIdentity, time.Now().Add(spawnChildWatchdog))
		return startError(a)
	})

	record := rendezvous.release(t, deadline)
	assert.True(t, record.SessionLeader, "the child is the leader of a session of its own")
	awaitRetired(t, a)
}
