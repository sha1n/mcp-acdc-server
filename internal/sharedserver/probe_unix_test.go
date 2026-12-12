//go:build unix

package sharedserver

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// probeIdentity returns a valid identity that sorts by n.
func probeIdentity(n int) string {
	return fmt.Sprintf("%032x", n)
}

func newProbeTestDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(shortTempDir(t), "ep")
	require.NoError(t, os.Mkdir(dir, 0o700))
	return dir
}

// fakeServer listens on the socket of an identity and hands every connection
// to handle, standing in for a shared server of another binary version.
type fakeServer struct {
	listener *net.UnixListener
	handlers sync.WaitGroup
	mu       sync.Mutex
	conns    []*net.UnixConn
	received [][]byte
	stopped  chan struct{}
	stopOnce sync.Once
}

// startFakeServer serves until the test ends. handle may block on stopped;
// its connection is closed when it returns.
func startFakeServer(t *testing.T, dir, identity string, handle func(f *fakeServer, conn *net.UnixConn)) *fakeServer {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, identity+".sock"), Net: "unix"})
	require.NoError(t, err)
	f := &fakeServer{listener: listener, stopped: make(chan struct{})}
	f.handlers.Go(func() {
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, conn)
			f.mu.Unlock()
			select {
			case <-f.stopped:
				// stop may already have closed the connections it knew.
				_ = conn.Close()
			default:
			}
			f.handlers.Go(func() {
				defer func() { _ = conn.Close() }()
				handle(f, conn)
			})
		}
	})
	t.Cleanup(f.stop)
	return f
}

// stop ends every handler, including one blocked in a read.
func (f *fakeServer) stop() {
	f.stopOnce.Do(func() {
		close(f.stopped)
		_ = f.listener.Close()
		f.mu.Lock()
		for _, conn := range f.conns {
			_ = conn.Close()
		}
		f.mu.Unlock()
		f.handlers.Wait()
	})
}

// record keeps what one connection sent.
func (f *fakeServer) record(sent []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.received = append(f.received, sent)
}

func (f *fakeServer) accepted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.conns)
}

func (f *fakeServer) recorded() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.received...)
}

// readFakeHello reads the line a client sends first, as a server does before
// it answers. A client reads the peer PID before it writes, so waiting for
// the line also keeps the peer PID readable on macOS.
func readFakeHello(f *fakeServer, conn *net.UnixConn) ([]byte, bool) {
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	f.record(line)
	return line, err == nil
}

// answerHello replies to every hello with reply and closes.
func answerHello(reply string) func(*fakeServer, *net.UnixConn) {
	return func(f *fakeServer, conn *net.UnixConn) {
		if _, ok := readFakeHello(f, conn); ok {
			_, _ = io.WriteString(conn, reply)
		}
	}
}

// leaveStaleSocket leaves the socket file of a server that is gone.
func leaveStaleSocket(t *testing.T, dir, identity string) {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, identity+".sock"), Net: "unix"})
	require.NoError(t, err)
	listener.SetUnlinkOnClose(false)
	require.NoError(t, listener.Close())
}

func statusLineFor(t *testing.T, status StatusLine) string {
	t.Helper()
	line, err := EncodeStatusLine(status)
	require.NoError(t, err)
	return string(line)
}

func probeServers(t *testing.T, dir string) []Probe {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*serveTestDeadline)
	defer cancel()
	probes, err := ProbeServers(ctx, dir)
	require.NoError(t, err)
	return probes
}

type dirEntrySnapshot struct {
	Mode    fs.FileMode
	Size    int64
	ModTime time.Time
}

func snapshotDir(t *testing.T, dir string) map[string]dirEntrySnapshot {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	snapshot := make(map[string]dirEntrySnapshot, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		require.NoError(t, err)
		snapshot[entry.Name()] = dirEntrySnapshot{Mode: info.Mode(), Size: info.Size(), ModTime: info.ModTime()}
	}
	return snapshot
}

func TestProbeStates_AreTheReportedValues(t *testing.T) {
	assert.Equal(t, "ready", ProbeReady)
	assert.Equal(t, "building", ProbeBuilding)
	assert.Equal(t, "no-status", ProbeNoStatus)
	assert.Equal(t, "stale", ProbeStale)
	assert.Equal(t, "unreachable", ProbeUnreachable)
}

func TestProbeServers_AMissingDirectoryIsEmptyAndIsNotCreated(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), "ep")

	probes, err := ProbeServers(context.Background(), dir)

	require.NoError(t, err)
	assert.Empty(t, probes)
	assert.NoDirExists(t, dir)
}

func TestProbeServers_ADirectoryWithoutSocketsIsEmpty(t *testing.T) {
	dir := newProbeTestDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, probeIdentity(1)+".lock"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, probeIdentity(2)+".sock"), nil, 0o600), "a regular file is not a socket")

	probes, err := ProbeServers(context.Background(), dir)

	require.NoError(t, err)
	assert.Empty(t, probes)
}

func TestProbeServers_AnUnsafeDirectoryIsAnError(t *testing.T) {
	tests := []struct {
		name string
		dir  func(t *testing.T) string
	}{
		{name: "mode 0755", dir: func(t *testing.T) string {
			dir := newProbeTestDir(t)
			require.NoError(t, os.Chmod(dir, 0o755))
			return dir
		}},
		{name: "not a directory", dir: func(t *testing.T) string {
			path := filepath.Join(shortTempDir(t), "ep")
			require.NoError(t, os.WriteFile(path, nil, 0o700))
			return path
		}},
		{name: "relative", dir: func(t *testing.T) string {
			t.Chdir(shortTempDir(t))
			require.NoError(t, os.Mkdir("ep", 0o700))
			return "ep"
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tt.dir(t)

			probes, err := ProbeServers(context.Background(), dir)

			require.Error(t, err)
			assert.Empty(t, probes)
		})
	}
}

func TestProbeServers_ReportsReadyAndBuildingServersWithTheirStatusAndPID(t *testing.T) {
	dir := newProbeTestDir(t)
	building := startStatusTestServer(t, dir, probeIdentity(2), func(cfg *Config) {
		cfg.Status = StatusInfo{Version: "2.0.0"}
	})
	requestStatus(t, building.socketPath)
	startReadyStatusTestServer(t, dir, probeIdentity(1), func(cfg *Config) {
		cfg.Status = StatusInfo{Version: "1.0.0", Settings: map[string]any{"content_dir": "/srv/one"}}
	})

	probes := probeServers(t, dir)

	require.Len(t, probes, 2)
	ready, stillBuilding := probes[0], probes[1]
	assert.Equal(t, probeIdentity(1), ready.Identity)
	assert.Equal(t, ProbeReady, ready.State)
	assert.Equal(t, wantPeerPID(), ready.PID, "the PID is the kernel's peer PID of the socket")
	require.NotNil(t, ready.Status)
	assert.Equal(t, probeIdentity(1), ready.Status.Identity)
	assert.Equal(t, StatusReady, ready.Status.State)
	assert.Equal(t, "1.0.0", ready.Status.Version)
	assert.Equal(t, map[string]any{"content_dir": "/srv/one"}, ready.Status.Settings)
	assert.NotNil(t, ready.Status.Clients)
	assert.Empty(t, ready.Status.Clients, "a probe is not a client")

	assert.Equal(t, probeIdentity(2), stillBuilding.Identity)
	assert.Equal(t, ProbeBuilding, stillBuilding.State)
	assert.Equal(t, wantPeerPID(), stillBuilding.PID)
	require.NotNil(t, stillBuilding.Status)
	assert.Equal(t, StatusBuilding, stillBuilding.Status.State)
	assert.Equal(t, "2.0.0", stillBuilding.Status.Version)
}

func TestProbeServers_ReportsTheClientsOfAServer(t *testing.T) {
	dir := newProbeTestDir(t)
	s := startReadyStatusTestServer(t, dir, testIdentity, nil)
	_, _, ready := s.attachSession(t)
	awaitStatus(t, s.socketPath, "an attached session must be listed as a client", clientCount(1))

	probes := probeServers(t, dir)

	require.Len(t, probes, 1)
	require.NotNil(t, probes[0].Status)
	require.Len(t, probes[0].Status.Clients, 1)
	assert.Equal(t, ready.Session, probes[0].Status.Clients[0].SessionID)
}

func TestProbeServers_SendsTheStatusHelloAndReturnsTheStatusLineItGets(t *testing.T) {
	dir := newProbeTestDir(t)
	fake := startFakeServer(t, dir, testIdentity, answerHello(statusLineFor(t, StatusLine{
		Identity: testIdentity, State: StatusReady, Version: "9.9.9", LogPath: "/var/log/x.log",
	})))

	probes := probeServers(t, dir)

	require.Len(t, probes, 1)
	assert.Equal(t, ProbeReady, probes[0].State)
	require.NotNil(t, probes[0].Status)
	assert.Equal(t, StatusLine{Identity: testIdentity, State: StatusReady, Version: "9.9.9", LogPath: "/var/log/x.log"}, *probes[0].Status)
	fake.stop()
	require.Len(t, fake.recorded(), 1, "one probe is one connection")
	assert.Equal(t, `{"hello":"status"}`+"\n", string(fake.recorded()[0]))
}

// The set of states is open-ended: a state this binary does not know is
// passed on as the server reported it.
func TestProbeServers_PassesOnAStateItDoesNotKnow(t *testing.T) {
	dir := newProbeTestDir(t)
	startFakeServer(t, dir, testIdentity, answerHello(statusLineFor(t, StatusLine{Identity: testIdentity, State: "draining"})))

	probes := probeServers(t, dir)

	require.Len(t, probes, 1)
	assert.Equal(t, "draining", probes[0].State)
	require.NotNil(t, probes[0].Status)
	assert.Equal(t, "draining", probes[0].Status.State)
}

func TestProbeServers_AServerWithoutAValidStatusLineIsNoStatusWithItsPID(t *testing.T) {
	tests := []struct {
		name   string
		handle func(t *testing.T) func(*fakeServer, *net.UnixConn)
	}{
		{
			// A binary older than the status hello refuses it and closes.
			name:   "closes without answering",
			handle: func(*testing.T) func(*fakeServer, *net.UnixConn) { return answerHello("") },
		},
		{
			name: "answers for another identity",
			handle: func(t *testing.T) func(*fakeServer, *net.UnixConn) {
				return answerHello(statusLineFor(t, StatusLine{Identity: otherTestIdentity, State: StatusReady}))
			},
		},
		{
			name: "answers with a session ready line",
			handle: func(*testing.T) func(*fakeServer, *net.UnixConn) {
				return answerHello(`{"ready":true,"session":"0a1b2c3d","log":""}` + "\n")
			},
		},
		{
			name: "answers without a state",
			handle: func(*testing.T) func(*fakeServer, *net.UnixConn) {
				return answerHello(`{"identity":"` + testIdentity + `"}` + "\n")
			},
		},
		{
			name:   "answers with something that is not JSON",
			handle: func(*testing.T) func(*fakeServer, *net.UnixConn) { return answerHello("nonsense\n") },
		},
		{
			name: "answers a status line that never ends",
			handle: func(t *testing.T) func(*fakeServer, *net.UnixConn) {
				return answerHello(`{"identity":"` + testIdentity + `","state":"ready"}`)
			},
		},
		{
			// A frozen server: the probe gives up after its read deadline.
			name: "never answers",
			handle: func(*testing.T) func(*fakeServer, *net.UnixConn) {
				return func(f *fakeServer, conn *net.UnixConn) {
					readFakeHello(f, conn)
					<-f.stopped
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := newProbeTestDir(t)
			startFakeServer(t, dir, testIdentity, tt.handle(t))

			probes := probeServers(t, dir)

			require.Len(t, probes, 1)
			assert.Equal(t, testIdentity, probes[0].Identity)
			assert.Equal(t, ProbeNoStatus, probes[0].State)
			assert.Equal(t, wantPeerPID(), probes[0].PID, "a dialed server has a PID even when it gives no status")
			assert.Nil(t, probes[0].Status)
		})
	}
}

// A server that closes at once may be gone before its PID can be read, so
// only the state is certain.
func TestProbeServers_AServerThatClosesOnAcceptIsNoStatus(t *testing.T) {
	dir := newProbeTestDir(t)
	startFakeServer(t, dir, testIdentity, func(*fakeServer, *net.UnixConn) {})

	probes := probeServers(t, dir)

	require.Len(t, probes, 1)
	assert.Equal(t, ProbeNoStatus, probes[0].State)
	assert.Contains(t, []int{0, wantPeerPID()}, probes[0].PID)
	assert.Nil(t, probes[0].Status)
}

func TestProbeServers_ASocketNobodyListensOnIsStale(t *testing.T) {
	dir := newProbeTestDir(t)
	leaveStaleSocket(t, dir, testIdentity)

	probes := probeServers(t, dir)

	assert.Equal(t, []Probe{{Identity: testIdentity, State: ProbeStale}}, probes)
	assert.FileExists(t, filepath.Join(dir, testIdentity+".sock"), "a probe never deletes a stale socket")
}

// A stream dial of a datagram socket fails with EPROTOTYPE, which is neither
// a refused connection nor a vanished socket.
func TestProbeServers_ASocketThatCannotBeDialedForAnotherReasonIsUnreachable(t *testing.T) {
	dir := newProbeTestDir(t)
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: filepath.Join(dir, testIdentity+".sock"), Net: "unixgram"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	probes := probeServers(t, dir)

	assert.Equal(t, []Probe{{Identity: testIdentity, State: ProbeUnreachable}}, probes)
}

func TestProbeServers_ReturnsOneProbePerSocketSortedByIdentity(t *testing.T) {
	dir := newProbeTestDir(t)
	leaveStaleSocket(t, dir, probeIdentity(5))
	startFakeServer(t, dir, probeIdentity(3), answerHello(""))
	startReadyStatusTestServer(t, dir, probeIdentity(4), nil)
	leaveStaleSocket(t, dir, probeIdentity(1))
	startFakeServer(t, dir, probeIdentity(2), answerHello(statusLineFor(t, StatusLine{Identity: probeIdentity(2), State: StatusBuilding})))
	require.NoError(t, os.WriteFile(filepath.Join(dir, probeIdentity(6)+".lock"), nil, 0o600), "a lock file without a socket is not a server")

	probes := probeServers(t, dir)

	type identityState struct{ identity, state string }
	var got []identityState
	for _, probe := range probes {
		got = append(got, identityState{probe.Identity, probe.State})
	}
	assert.Equal(t, []identityState{
		{probeIdentity(1), ProbeStale},
		{probeIdentity(2), ProbeBuilding},
		{probeIdentity(3), ProbeNoStatus},
		{probeIdentity(4), ProbeReady},
		{probeIdentity(5), ProbeStale},
	}, got)
}

// More servers than probes may run at once must all still be probed.
func TestProbeServers_ProbesEverySocketOfACrowdedDirectory(t *testing.T) {
	const servers = 40
	dir := newProbeTestDir(t)
	var want []string
	for n := range servers {
		identity := probeIdentity(n)
		want = append(want, identity)
		startFakeServer(t, dir, identity, answerHello(statusLineFor(t, StatusLine{Identity: identity, State: StatusReady})))
	}

	probes := probeServers(t, dir)

	var got []string
	for _, probe := range probes {
		got = append(got, probe.Identity)
		assert.Equal(t, ProbeReady, probe.State, probe.Identity)
	}
	assert.Equal(t, want, got)
}

// Taking a lock, even for an instant, could make a starting shared server
// lose it, and creating a lock file would leave a trace of a server that
// never ran.
func TestProbeServers_CreatesNothingAndLeavesEveryLockFileAlone(t *testing.T) {
	dir := newProbeTestDir(t)
	running := startReadyStatusTestServer(t, dir, probeIdentity(1), nil)
	leaveStaleSocket(t, dir, probeIdentity(2))
	staleLock := filepath.Join(dir, probeIdentity(2)+".lock")
	require.NoError(t, os.WriteFile(staleLock, nil, 0o600))
	leaveStaleSocket(t, dir, probeIdentity(3))
	orphanLock := filepath.Join(dir, probeIdentity(4)+".lock")
	require.NoError(t, os.WriteFile(orphanLock, nil, 0o600))
	startFakeServer(t, dir, probeIdentity(5), answerHello(""))
	before := snapshotDir(t, dir)
	require.Contains(t, before, running.identity+".lock", "the running server holds its lock file")

	probes := probeServers(t, dir)

	require.Len(t, probes, 4)
	assert.Equal(t, before, snapshotDir(t, dir), "a probe creates, deletes and modifies nothing")
	assert.NoFileExists(t, filepath.Join(dir, probeIdentity(3)+".lock"), "no lock file may be created for a stale socket")
	assert.NoFileExists(t, filepath.Join(dir, probeIdentity(5)+".lock"), "no lock file may be created for a dialed server")
	for _, path := range []string{staleLock, orphanLock} {
		lock := flock.New(path)
		locked, err := lock.TryLock()
		require.NoError(t, err)
		assert.True(t, locked, "a probe must not hold %s", path)
		_ = lock.Unlock()
	}
	held := flock.New(filepath.Join(dir, running.identity+".lock"))
	locked, err := held.TryLock()
	require.NoError(t, err)
	if locked {
		_ = held.Unlock()
	}
	assert.False(t, locked, "the running server must still hold its lock")
}

func TestProbeServers_DoesNotKeepAServerFromLingeringOutOrAttachASession(t *testing.T) {
	dir := newProbeTestDir(t)
	s := startReadyStatusTestServer(t, dir, testIdentity, nil)

	for range 3 {
		probes := probeServers(t, dir)
		require.Len(t, probes, 1)
		require.NotNil(t, probes[0].Status)
		assert.Empty(t, probes[0].Status.Clients)
	}

	s.cancel()
	require.NoError(t, s.wait(t))
	log := s.readLog(t)
	assert.NotContains(t, log, "Session attached")
	assert.NotContains(t, log, "level=WARN", "a probe must not be logged as a refused connection")
}

func TestProbeServers_ACancelledContextAbortsTheProbes(t *testing.T) {
	dir := newProbeTestDir(t)
	fake := startFakeServer(t, dir, testIdentity, func(f *fakeServer, conn *net.UnixConn) {
		readFakeHello(f, conn)
		<-f.stopped
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		probes []Probe
		err    error
	}
	returned := make(chan result, 1)
	go func() {
		probes, err := ProbeServers(ctx, dir)
		returned <- result{probes, err}
	}()
	require.Eventually(t, func() bool { return len(fake.recorded()) == 1 }, serveTestDeadline, 5*time.Millisecond, "the probe never sent its hello")

	cancel()

	select {
	case got := <-returned:
		require.ErrorIs(t, got.err, context.Canceled)
	case <-time.After(serveTestDeadline):
		t.Fatal("ProbeServers did not return after its context was cancelled")
	}
}

func TestProbeServers_AnAlreadyCancelledContextIsAnError(t *testing.T) {
	dir := newProbeTestDir(t)
	leaveStaleSocket(t, dir, testIdentity)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := ProbeServers(ctx, dir)

	require.ErrorIs(t, err, context.Canceled)
}
