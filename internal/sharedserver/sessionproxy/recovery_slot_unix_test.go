//go:build unix

package sessionproxy_test

import (
	"bufio"
	"net"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noRecoverySpawn is how long a test watches a recovery that must not spawn.
const noRecoverySpawn = 300 * time.Millisecond

// spawnedListener starts listening on the identity's socket at each spawn,
// standing in for a candidate that wins the lock and binds.
type spawnedListener struct {
	t          *testing.T
	socketPath string
	listeners  chan net.Listener
	accepted   chan net.Conn
}

func newSpawnedListener(t *testing.T, dir string) *spawnedListener {
	t.Helper()
	ep, err := endpoint.OpenEndpoint(dir)
	require.NoError(t, err)
	socketPath, err := ep.SocketPath(proxyTestIdentity)
	require.NoError(t, err)
	return &spawnedListener{t: t, socketPath: socketPath, listeners: make(chan net.Listener, 4), accepted: make(chan net.Conn, 4)}
}

func (s *spawnedListener) listen(int) {
	listener, err := net.Listen("unix", s.socketPath)
	if !assert.NoError(s.t, err) {
		return
	}
	s.t.Cleanup(func() { _ = listener.Close() })
	s.listeners <- listener
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			s.t.Cleanup(func() { _ = conn.Close() })
			s.accepted <- conn
		}
	}()
}

func (s *spawnedListener) nextConn() *fakeSharedConn {
	s.t.Helper()
	select {
	case conn := <-s.accepted:
		c := &fakeSharedConn{t: s.t, conn: conn, lines: bufio.NewReader(conn)}
		c.expectHello()
		return c
	case <-time.After(proxyTestDeadline):
		s.t.Fatal("the session proxy never connected")
		return nil
	}
}

func (s *spawnedListener) stop() {
	s.t.Helper()
	select {
	case listener := <-s.listeners:
		require.NoError(s.t, listener.Close())
	default:
		s.t.Fatal("no listener to stop")
	}
}

func awaitSpawned(t *testing.T, rec *sessionproxy.SpawnRecorder) *sessionproxy.FakeAttempt {
	t.Helper()
	select {
	case a := <-rec.Spawned():
		return a
	case <-time.After(proxyTestDeadline):
		t.Fatal("nothing was spawned")
		return nil
	}
}

func TestSession_RecoveryWaitsForTheSlotOfTheInitialDiscovery(t *testing.T) {
	dir := proxyTestEndpointDir(t)
	server := newSpawnedListener(t, dir)
	rec := sessionproxy.NewSpawnRecorder(time.Now, nil)
	rec.OnSpawn(server.listen)
	startProxy(t, sessionproxy.Config{EndpointDir: fixedEndpointDir(dir), Spawn: rec.Spawn})
	first := server.nextConn()
	first.sendReadyAs("first")
	initial := awaitSpawned(t, rec)
	select {
	case <-initial.AbandonCalled():
	case <-time.After(proxyTestDeadline):
		t.Fatal("the initial discovery never abandoned its candidate")
	}

	server.stop()
	first.crash()

	assert.Never(t, func() bool { return rec.Count() > 1 }, noRecoverySpawn, 10*time.Millisecond,
		"the recovery spawns nothing while the initial candidate holds the slot")
	initial.Retire(sessionproxy.Retirement{Reason: sessionproxy.RetiredAbandoned})
	second := server.nextConn()
	second.sendReadyAs("second")
	assert.Equal(t, 2, rec.Count())
}

func TestSession_FailedRecoveryAfterAFrozenCandidateAnswersHeldRequests(t *testing.T) {
	var rec *sessionproxy.SpawnRecorder
	o := startOutage(t, func(cfg *sessionproxy.Config) {
		cfg.ConnectWait = 300 * time.Millisecond
		rec = sessionproxy.NewSpawnRecorder(time.Now, func(int) *sessionproxy.FakeAttempt {
			a := sessionproxy.NewFakeAttempt()
			a.Retire(sessionproxy.Retirement{Reason: sessionproxy.RetiredGrantExpired})
			return a
		})
		cfg.Spawn = rec.Spawn
	})
	o.crash()
	o.hold(request("1"), request(`"two"`))
	o.release(proxyTestIdentity, nil)

	assert.Equal(t, crashError("1"), o.host.readLine())
	assert.Equal(t, crashError(`"two"`), o.host.readLine())
	err := failedRecoveryError(t, o.host.result(), "connect_wait")
	assert.ErrorIs(t, err, sessionproxy.ErrConnectWaitExpired)
	assert.Empty(t, o.remainingOutput())
	assert.Positive(t, rec.Count(), "the recovery spawned candidates")
}
