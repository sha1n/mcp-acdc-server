//go:build unix

package app

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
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

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

const candidateSessionWithin = 15 * time.Second

// recordedAttempts collects every attempt a test's spawn returned.
type recordedAttempts struct {
	mu       sync.Mutex
	attempts []sessionproxy.Attempt
}

func (r *recordedAttempts) add(a sessionproxy.Attempt) sessionproxy.Attempt {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attempts = append(r.attempts, a)
	return a
}

func (r *recordedAttempts) all() []sessionproxy.Attempt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sessionproxy.Attempt(nil), r.attempts...)
}

// awaitAllRetired abandons every recorded attempt and waits for each to
// retire, so no candidate outlives the test.
func (r *recordedAttempts) awaitAllRetired(t *testing.T) {
	t.Helper()
	for _, a := range r.all() {
		abandonAndAwait(t, a)
	}
}

// candidateSessionRun is a session proxy run whose host stdin the test ends.
type candidateSessionRun struct {
	stdin *io.PipeWriter
	logs  *lockedBuffer
	done  chan error
}

// runCandidateSession runs runSessionProxy with settings and spawn, against
// the endpoint directory endpointDir.
func runCandidateSession(t *testing.T, ctx context.Context, settings *config.Settings, binary identity.Binary, endpointDir string, spawn func(string, time.Time) sessionproxy.Attempt, configure ...func(*RunParams)) *candidateSessionRun {
	t.Helper()
	params := sessionProxyTestParams(t, settings, nil)
	params.EndpointDir = func() (string, error) { return endpointDir, nil }
	params.SpawnSharedServer = spawn
	for _, f := range configure {
		f(&params)
	}
	hostStdin, stdinWriter := io.Pipe()
	t.Cleanup(func() { _ = stdinWriter.Close() })
	params.Stdin = hostStdin
	run := &candidateSessionRun{stdin: stdinWriter, logs: &lockedBuffer{}, done: make(chan error, 1)}
	logger := slog.New(slog.NewTextHandler(run.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	go func() { run.done <- runSessionProxy(ctx, logger, params, settings, binary) }()
	return run
}

func (r *candidateSessionRun) awaitReturn(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(candidateSessionWithin):
		require.FailNow(t, "the session proxy did not return", "logs:\n%s", r.logs.String())
		return nil
	}
}

// serveReadyLine listens on the identity's socket and answers the first
// connection's hello with a ready line, then holds the connection until the
// proxy closes it or stop closes. It runs off the test goroutine, so it
// reports errors rather than failing the test.
func serveReadyLine(t *testing.T, endpointDir, id string, stop <-chan struct{}) {
	ep, err := endpoint.OpenEndpoint(endpointDir)
	if err != nil {
		t.Errorf("failed to open the endpoint: %v", err)
		return
	}
	socketPath, err := ep.SocketPath(id)
	if err != nil {
		t.Errorf("failed to resolve the socket path: %v", err)
		return
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Errorf("failed to serve the identity: %v", err)
		return
	}
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		select {
		case <-stop:
		case <-closed:
		}
		_ = listener.Close()
	}()
	ready, err := sharedserver.EncodeReadyLine("session-1", "/tmp/acdc-candidate-test.log")
	if err != nil {
		t.Errorf("failed to encode the ready line: %v", err)
		return
	}
	conn, err := listener.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	go func() {
		select {
		case <-stop:
		case <-closed:
		}
		_ = conn.Close()
	}()
	if _, err := sharedserver.ReadHelloLine(bufio.NewReader(conn)); err != nil {
		return
	}
	if _, err := conn.Write(ready); err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, conn)
}

func candidateSessionSettings(t *testing.T, connectWait time.Duration) *config.Settings {
	t.Helper()
	settings := sessionProxyTestSettings(t, "stdio", config.ServerModeShared)
	settings.SharedServer.ConnectWait = connectWait
	return settings
}

func TestSessionProxy_FrozenFirstCandidateIsKilledAndTheSecondAttaches(t *testing.T) {
	t.Setenv(candidateModeEnv, candidateModeFromArgs)
	t.Setenv(candidateReadyEnv, "")
	t.Setenv("GOCOVERDIR", "")
	executable := testExecutable(t)
	endpointDir := sessionProxyTestEndpointDir(t)
	stop := make(chan struct{})
	var serving sync.WaitGroup
	t.Cleanup(func() {
		close(stop)
		serving.Wait()
	})
	var recorded recordedAttempts
	t.Cleanup(func() { recorded.awaitAllRetired(t) })
	var spawns atomic.Int32
	var serve sync.Once
	spawn := func(id string, grantBy time.Time) sessionproxy.Attempt {
		mode := "claim-exit"
		if spawns.Add(1) == 1 {
			mode = "freeze"
		}
		a := recorded.add(startCandidate(executable, []string{mode}, id, grantBy))
		if mode == "claim-exit" {
			serving.Add(1)
			go func() {
				defer serving.Done()
				select {
				case <-a.Granted():
					serve.Do(func() { serveReadyLine(t, endpointDir, id, stop) })
				case <-stop:
				}
			}()
		}
		return a
	}

	run := runCandidateSession(t, context.Background(), candidateSessionSettings(t, 5*time.Second), sessionProxyTestBinary, endpointDir, spawn)

	require.Eventually(t, func() bool { return strings.Contains(run.logs.String(), "Attached to the shared server") },
		candidateSessionWithin, 10*time.Millisecond, "the session never attached")
	require.NoError(t, run.stdin.Close())
	_ = run.awaitReturn(t)
	attempts := recorded.all()
	require.GreaterOrEqual(t, len(attempts), 2)
	first := awaitRetired(t, attempts[0])
	assert.Equal(t, sessionproxy.RetiredGrantExpired, first.Reason)
	requireKilled(t, first)
}

func TestSessionProxy_StdinEOFAndSIGTERMKillTheUncommittedCandidate(t *testing.T) {
	tests := []struct {
		name string
		end  func(run *candidateSessionRun, cancel context.CancelFunc)
	}{
		{name: "host stdin EOF", end: func(run *candidateSessionRun, _ context.CancelFunc) { _ = run.stdin.Close() }},
		// The SIGTERM handler cancels the context discovery runs under; the
		// test cancels it directly rather than signal itself.
		{name: "cancellation as by SIGTERM", end: func(_ *candidateSessionRun, cancel context.CancelFunc) { cancel() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ready := newReadiness(t)
			t.Setenv(candidateModeEnv, "freeze")
			t.Setenv("GOCOVERDIR", "")
			executable := testExecutable(t)
			var recorded recordedAttempts
			t.Cleanup(func() { recorded.awaitAllRetired(t) })
			var killed atomic.Bool
			spawn := func(id string, grantBy time.Time) sessionproxy.Attempt {
				return recorded.add(startCandidateWith(executable, nil, id, grantBy, attemptHooks{onKill: func() { killed.Store(true) }}))
			}
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			run := runCandidateSession(t, ctx, candidateSessionSettings(t, 30*time.Second), sessionProxyTestBinary, sessionProxyTestEndpointDir(t), spawn)
			ready.awaitReadiness(t)
			tt.end(run, cancel)
			_ = run.awaitReturn(t)

			assert.True(t, killed.Load(), "the kill was not issued before the session proxy returned")
			attempts := recorded.all()
			require.NotEmpty(t, attempts)
			last := awaitRetired(t, attempts[len(attempts)-1])
			assert.Equal(t, sessionproxy.RetiredAbandoned, last.Reason)
			requireKilled(t, last)
			ready.awaitGone(t, 2*time.Second)
		})
	}
}

// legacyParserScript stands in for a binary that predates the handoff flag: it
// rejects the flag and records every other launch's arguments.
const legacyParserScript = `#!/bin/sh
if [ "$3" = "--shared-server-handoff=1" ]; then
	exit 1
fi
printf '%s\n' "$@" >> "$ACDC_APP_TEST_SCRIPT_RECORD"
exit 0
`

const scriptRecordEnv = "ACDC_APP_TEST_SCRIPT_RECORD"

func TestSessionProxy_LegacyParserAtTheSpawnPathIsNeverRetriedWithoutTheHandoff(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "acdc-mcp")
	require.NoError(t, os.WriteFile(script, []byte(legacyParserScript), 0o700))
	controlRecord := filepath.Join(dir, "control")
	spawnRecord := filepath.Join(dir, "spawned")
	control := exec.Command(script, "--"+sharedServerIdentityFlag, spawnTestIdentity)
	control.Env = append(environWithout(scriptRecordEnv), scriptRecordEnv+"="+controlRecord)
	require.NoError(t, control.Run(), "the script accepts a launch without the handoff")
	require.FileExists(t, controlRecord)
	t.Setenv(scriptRecordEnv, spawnRecord)
	var recorded recordedAttempts
	t.Cleanup(func() { recorded.awaitAllRetired(t) })
	spawn := func(id string, grantBy time.Time) sessionproxy.Attempt {
		return recorded.add(startCandidate(script, nil, id, grantBy))
	}

	run := runCandidateSession(t, context.Background(), candidateSessionSettings(t, time.Second), sessionProxyTestBinary, sessionProxyTestEndpointDir(t), spawn)
	err := run.awaitReturn(t)

	assert.ErrorIs(t, err, errSessionProxyTestCreate, "the session falls back to a per-session server")
	attempts := recorded.all()
	require.NotEmpty(t, attempts)
	for _, a := range attempts {
		assert.Equal(t, sessionproxy.RetiredDenied, awaitRetired(t, a).Reason)
	}
	assert.NoFileExists(t, spawnRecord, "a launch was retried without the handoff")
	fellBack := false
	for _, line := range strings.Split(run.logs.String(), "\n") {
		if strings.Contains(line, "level=WARN") && strings.Contains(line, "cause=connect_wait") {
			fellBack = true
		}
	}
	assert.True(t, fellBack, "the session did not fall back at the connect wait:\n%s", run.logs.String())
}

// realCandidateArgs are the launch arguments every real candidate of env is
// started with, after the identity and handoff flags.
func realCandidateArgs(env candidateEnv) []string {
	return []string{"--content-dir", env.contentDir, "--shared-server-linger", "1s"}
}

// useRealCandidates makes every candidate started later in the test run the
// production startup path against env's directories.
func useRealCandidates(t *testing.T, env candidateEnv) {
	t.Helper()
	t.Setenv(candidateModeEnv, "real")
	t.Setenv(handoffSettingsMarkerEnv, env.marker)
	t.Setenv(handoffEndpointDirEnv, env.endpointDir)
	t.Setenv(handoffLogDirEnv, env.logDir)
	t.Setenv("GOCOVERDIR", "")
}

func lockPath(t *testing.T, endpointDir, id string) string {
	t.Helper()
	ep, err := endpoint.OpenEndpoint(endpointDir)
	require.NoError(t, err)
	path, err := ep.LockPath(id)
	require.NoError(t, err)
	return path
}

// awaitEndedUnreaped waits until the candidate's child has exited while its
// attempt has not reaped it yet, which shows the child ended on its own.
func awaitEndedUnreaped(t *testing.T, a *candidateAttempt) {
	t.Helper()
	a.mu.Lock()
	pid := a.process.Pid
	a.mu.Unlock()
	deadline := time.Now().Add(candidateSessionWithin)
	for {
		out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		require.NoError(t, err, "the unreaped child must still be listed")
		if strings.HasPrefix(strings.TrimSpace(string(out)), "Z") {
			return
		}
		require.True(t, time.Now().Before(deadline), "the child of PID %d never ended on its own: %s", pid, out)
		time.Sleep(20 * time.Millisecond)
	}
}

// attachSession attaches a session to the shared server at socketPath and
// returns its connection once the ready line has arrived. While it is open,
// the shared server cannot linger out.
func attachSession(t *testing.T, socketPath string) net.Conn {
	t.Helper()
	deadline := time.Now().Add(candidateSessionWithin)
	conn, err := net.Dial("unix", socketPath)
	// The socket file exists from bind, before the server listens on it.
	for errors.Is(err, syscall.ECONNREFUSED) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		conn, err = net.Dial("unix", socketPath)
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	hello, err := sharedserver.EncodeHelloLine(sharedserver.HelloSession)
	require.NoError(t, err)
	require.NoError(t, conn.SetDeadline(time.Now().Add(candidateSessionWithin)))
	_, err = conn.Write(hello)
	require.NoError(t, err)
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	require.NoError(t, err, "the shared server did not answer the session hello")
	_, err = sharedserver.DecodeReadyLine(line)
	require.NoError(t, err)
	return conn
}

func TestSessionProxy_APausedSpawnerDoesNotBlockAnotherProxy(t *testing.T) {
	env := newCandidateEnv(t)
	useRealCandidates(t, env)
	executable := testExecutable(t)
	paused := make(chan struct{})
	releaseA := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseA) }) }
	pauseA := attemptHooks{beforeGrant: func() {
		close(paused)
		<-releaseA
	}}

	a := startCandidateWith(executable, realCandidateArgs(env), env.id, farGrantDeadline(), pauseA)
	t.Cleanup(func() { abandonAndAwait(t, a) })
	t.Cleanup(release)
	select {
	case <-paused:
	case <-time.After(candidateRetireWithin):
		require.FailNow(t, "A was never about to be granted")
	}
	// B's linger has to outlast its bind until the session below attaches,
	// which a loaded runner can delay past 1 s; the session then holds B.
	bArgs := []string{"--content-dir", env.contentDir, "--shared-server-linger", "3s"}
	b := startCandidate(executable, bArgs, env.id, farGrantDeadline())
	t.Cleanup(func() { abandonAndAwait(t, b) })

	requireGranted(t, b)
	awaitSharedServerSocket(t, env.socketFile())
	session := attachSession(t, env.socketFile())
	lock, err := os.OpenFile(lockPath(t, env.endpointDir, env.id), os.O_RDWR, 0)
	require.NoError(t, err)
	defer func() { _ = lock.Close() }()
	assert.ErrorIs(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB), unix.EWOULDBLOCK, "B's child holds the identity lock")
	awaitEndedUnreaped(t, a)
	require.NoError(t, session.Close())
	release()

	assert.Equal(t, sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant}, awaitRetired(t, a), "A's child denies itself at its exchange cap")
	select {
	case <-b.Retired():
		assert.Equal(t, sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant}, b.Retirement(), "B's child ends at linger expiry")
	case <-time.After(candidateSessionWithin):
		require.FailNow(t, "B's child never ended at linger expiry")
	}
	logData, err := os.ReadFile(env.logFile())
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(logData), sharedServerStartupEntry), "only B's child started a shared server")
}

func TestSessionProxy_ReapsEveryLockLosingCandidateWhileRunning(t *testing.T) {
	env := newCandidateEnv(t)
	useRealCandidates(t, env)
	executable := testExecutable(t)
	flags := pflag.NewFlagSet("proxy", pflag.ContinueOnError)
	RegisterFlags(flags)
	require.NoError(t, flags.Parse([]string{"--content-dir", env.contentDir}))
	settings, err := config.LoadSettingsWithFlags(flags)
	require.NoError(t, err)
	settings.Transport = "stdio"
	settings.ServerMode = config.ServerModeShared
	settings.SharedServer.ConnectWait = 3 * time.Second
	binary := identity.Binary{Version: "test"}
	id, err := identity.Compute(settings, binary)
	require.NoError(t, err)
	lock, err := os.OpenFile(lockPath(t, env.endpointDir, id), os.O_CREATE|os.O_RDWR, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Close() })
	require.NoError(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	var recorded recordedAttempts
	t.Cleanup(func() { recorded.awaitAllRetired(t) })
	var probesMu sync.Mutex
	probes := map[sessionproxy.Attempt]*attemptProbe{}
	spawn := func(id string, grantBy time.Time) sessionproxy.Attempt {
		probe := newAttemptProbe()
		a := probe.bind(startCandidateWith(executable, realCandidateArgs(env), id, grantBy, probe.hooks()))
		probesMu.Lock()
		probes[a] = probe
		probesMu.Unlock()
		return recorded.add(a)
	}

	// The fallback builds the in-process server while the proxy still runs,
	// so the reaps counted there were done by the running proxy.
	var snapshot *reapSnapshot
	takeSnapshot := func(p *RunParams) {
		fallback := p.CreateServer
		p.CreateServer = func(ctx context.Context, logger *slog.Logger, settings *config.Settings, version string) (Components, error) {
			probesMu.Lock()
			snapshot = snapshotReaps(recorded.all(), probes)
			probesMu.Unlock()
			return fallback(ctx, logger, settings, version)
		}
	}

	run := runCandidateSession(t, context.Background(), settings, binary, env.endpointDir, spawn, takeSnapshot)
	err = run.awaitReturn(t)

	assert.ErrorIs(t, err, errSessionProxyTestCreate, "the session falls back once the connect wait ends")
	require.NotNil(t, snapshot, "the session never fell back")
	require.GreaterOrEqual(t, len(snapshot.reaped), 2, "lock-losing candidates were not reaped while the proxy ran")
	for _, r := range snapshot.reaped {
		assert.Equal(t, int32(1), r.waits, "the candidate is waited for exactly once")
		assert.ErrorIs(t, r.wait4Err, unix.ECHILD, "the candidate was reaped")
	}
}

// reapSnapshot is what a session proxy had reaped at one instant.
type reapSnapshot struct {
	reaped []reapRecord
}

// reapRecord is one attempt that had retired after its grant: how often it
// had been waited for, and whether any child of its PID was left.
type reapRecord struct {
	waits    int32
	wait4Err error
}

func snapshotReaps(attempts []sessionproxy.Attempt, probes map[sessionproxy.Attempt]*attemptProbe) *reapSnapshot {
	snapshot := &reapSnapshot{}
	for _, a := range attempts {
		select {
		case <-a.Retired():
		default:
			continue
		}
		if a.Retirement() != (sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant}) {
			continue
		}
		probe := probes[a]
		_, err := unix.Wait4(int(probe.pid.Load()), nil, unix.WNOHANG, nil)
		snapshot.reaped = append(snapshot.reaped, reapRecord{waits: probe.waits.Load(), wait4Err: err})
	}
	return snapshot
}
