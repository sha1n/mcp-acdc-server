//go:build unix

package app

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// handoffPeerWait bounds every wait of a test on its peer end.
const handoffPeerWait = 5 * time.Second

// streamSocketpair returns both ends of a connected AF_UNIX stream
// socketpair as raw descriptors, close-on-exec so that no subprocess started
// meanwhile by another test inherits them.
func streamSocketpair(t *testing.T) (int, int) {
	t.Helper()
	return socketpairOfType(t, unix.SOCK_STREAM)
}

func socketpairOfType(t *testing.T, sockType int) (int, int) {
	t.Helper()
	syscall.ForkLock.RLock()
	fds, err := unix.Socketpair(unix.AF_UNIX, sockType, 0)
	if err == nil {
		unix.CloseOnExec(fds[0])
		unix.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	require.NoError(t, err)
	return fds[0], fds[1]
}

// connOfFD turns a raw descriptor into a net.Conn that owns it.
func connOfFD(t *testing.T, fd int) net.Conn {
	t.Helper()
	f := os.NewFile(uintptr(fd), "socketpair-end")
	conn, err := net.FileConn(f)
	require.NoError(t, f.Close())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func connectedHandoffConns(t *testing.T) (candidate net.Conn, spawner net.Conn) {
	t.Helper()
	a, b := streamSocketpair(t)
	return connOfFD(t, a), connOfFD(t, b)
}

// readClaim reads the one byte a candidate sends, returning 0 when the
// exchange ended without one.
// It runs on goroutines other than the test's, so it reports through its
// result instead of failing the test.
func readClaim(spawner net.Conn) byte {
	if err := spawner.SetReadDeadline(time.Now().Add(handoffPeerWait)); err != nil {
		return 0
	}
	buf := make([]byte, 1)
	if _, err := io.ReadFull(spawner, buf); err != nil {
		return 0
	}
	return buf[0]
}

func TestRunSharedServer_NotGrantedExitsSilently(t *testing.T) {
	settings := selfCheckTestSettings(t)
	id, err := identity.Compute(settings, selfCheckTestBinary)
	require.NoError(t, err)
	created := false
	endpointDir, err := os.MkdirTemp("/tmp", "acdc-ho-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(endpointDir) })
	logDir := t.TempDir()
	params := RunParams{
		CreateServer: sharedServerCreateSpy(&created),
		EndpointDir:  func() (string, error) { return endpointDir, nil },
		LogDir:       func() (string, error) { return logDir, nil },
	}
	gateCalled := false
	deny := func(context.Context) error {
		gateCalled = true
		return errHandoffDenied
	}

	err = runSharedServer(context.Background(), params, settings, id, selfCheckTestBinary, deny)

	require.NoError(t, err)
	assert.True(t, gateCalled, "the gate must be reached")
	assert.False(t, created)
	assert.NoFileExists(t, filepath.Join(endpointDir, id+".lock"))
	assert.NoFileExists(t, filepath.Join(endpointDir, id+".sock"))
	assert.NoFileExists(t, filepath.Join(logDir, id+".log"))
}

func TestHandoffGate_GrantReturnsNilAndClosesTheConnection(t *testing.T) {
	candidate, spawner := connectedHandoffConns(t)
	claims := make(chan byte, 1)
	go func() {
		claim := readClaim(spawner)
		claims <- claim
		if claim == handoffClaim {
			_, _ = spawner.Write([]byte{handoffGrant})
		}
	}()

	err := handoffGate(candidate, handoffPeerWait)(context.Background())

	require.NoError(t, err)
	assert.Equal(t, handoffClaim, <-claims)
	require.NoError(t, spawner.SetReadDeadline(time.Now().Add(handoffPeerWait)))
	_, err = spawner.Read(make([]byte, 1))
	assert.ErrorIs(t, err, io.EOF, "the gate must close its end after the grant")
}

func TestHandoffGate_DeniesOnEOFAWrongByteOrTheCap(t *testing.T) {
	tests := []struct {
		name        string
		exchangeCap time.Duration
		spawner     func(spawner net.Conn)
		wantErr     error
		minElapsed  time.Duration
	}{
		{
			name:        "spawner closes after the claim",
			exchangeCap: handoffPeerWait,
			spawner:     func(spawner net.Conn) { _ = spawner.Close() },
			wantErr:     io.EOF,
		},
		{
			name:        "spawner answers another byte",
			exchangeCap: handoffPeerWait,
			spawner:     func(spawner net.Conn) { _, _ = spawner.Write([]byte{'X'}) },
			wantErr:     errHandoffDenied,
		},
		{
			name:        "spawner stays silent past the cap",
			exchangeCap: 100 * time.Millisecond,
			spawner:     func(net.Conn) {},
			wantErr:     os.ErrDeadlineExceeded,
			minElapsed:  100 * time.Millisecond,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate, spawner := connectedHandoffConns(t)
			go func() {
				if readClaim(spawner) == handoffClaim {
					tt.spawner(spawner)
				}
			}()

			start := time.Now()
			err := handoffGate(candidate, tt.exchangeCap)(context.Background())
			elapsed := time.Since(start)

			require.ErrorIs(t, err, tt.wantErr)
			assert.GreaterOrEqual(t, elapsed, tt.minElapsed)
			assert.Less(t, elapsed, 2*time.Second)
		})
	}
}

func TestHandoffGate_ContextCancellationEndsTheExchange(t *testing.T) {
	t.Run("cancelled during the exchange", func(t *testing.T) {
		candidate, spawner := connectedHandoffConns(t)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() {
			if readClaim(spawner) == handoffClaim {
				cancel()
			}
		}()

		start := time.Now()
		err := handoffGate(candidate, 10*time.Second)(ctx)

		require.Error(t, err)
		assert.Less(t, time.Since(start), time.Second)
	})

	t.Run("cancelled before the exchange", func(t *testing.T) {
		candidate, spawner := connectedHandoffConns(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := handoffGate(candidate, 10*time.Second)(ctx)

		require.Error(t, err)
		require.NoError(t, spawner.SetReadDeadline(time.Now().Add(handoffPeerWait)))
		n, err := spawner.Read(make([]byte, 1))
		assert.Zero(t, n, "a cancelled candidate must not claim")
		assert.ErrorIs(t, err, io.EOF, "a cancelled candidate must close its end without writing")
	})
}

type connEvent struct {
	op       string
	deadline time.Time
}

// recordingConn records the deadline and write calls made on a net.Conn.
type recordingConn struct {
	net.Conn
	mu     sync.Mutex
	events []connEvent
}

func (c *recordingConn) record(event connEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, event)
}

func (c *recordingConn) SetDeadline(deadline time.Time) error {
	c.record(connEvent{op: "SetDeadline", deadline: deadline})
	return c.Conn.SetDeadline(deadline)
}

func (c *recordingConn) Write(b []byte) (int, error) {
	c.record(connEvent{op: "Write"})
	return c.Conn.Write(b)
}

func (c *recordingConn) recorded() []connEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]connEvent(nil), c.events...)
}

func TestHandoffGate_SetsTheDeadlineBeforeTheClaim(t *testing.T) {
	candidate, spawner := connectedHandoffConns(t)
	recorder := &recordingConn{Conn: candidate}
	go func() {
		if readClaim(spawner) == handoffClaim {
			_, _ = spawner.Write([]byte{handoffGrant})
		}
	}()
	const exchangeCap = 3 * time.Second

	before := time.Now()
	err := handoffGate(recorder, exchangeCap)(context.Background())
	after := time.Now()

	require.NoError(t, err)
	events := recorder.recorded()
	require.NotEmpty(t, events)
	first := events[0]
	require.Equal(t, "SetDeadline", first.op, "the first call must set the deadline, got %v", events)
	assert.False(t, first.deadline.Before(before.Add(exchangeCap)), "deadline %v earlier than now+cap", first.deadline)
	assert.False(t, first.deadline.After(after.Add(exchangeCap)), "deadline %v later than now+cap", first.deadline)
	writes := 0
	for _, event := range events {
		if event.op == "Write" {
			writes++
		}
	}
	assert.Equal(t, 1, writes, "the claim must be written once")
}

type fileIdentity struct {
	dev uint64
	ino uint64
}

// identityOfFD returns the object fd refers to, and false if fd is closed.
func identityOfFD(fd int) (fileIdentity, bool) {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return fileIdentity{}, false
	}
	return fileIdentity{dev: uint64(stat.Dev), ino: stat.Ino}, true
}

func TestAdoptHandoff_RejectsAnFdThatIsNotAConnectedUnixStreamSocket(t *testing.T) {
	tests := []struct {
		name string
		fd   func(t *testing.T) int
	}{
		{name: "pipe end", fd: func(t *testing.T) int {
			var fds [2]int
			require.NoError(t, unix.Pipe(fds[:]))
			t.Cleanup(func() { _ = unix.Close(fds[1]) })
			return fds[0]
		}},
		{name: "regular file", fd: func(t *testing.T) int {
			fd, err := unix.Open(filepath.Join(t.TempDir(), "handoff"), unix.O_RDWR|unix.O_CREAT, 0o600)
			require.NoError(t, err)
			return fd
		}},
		{name: "datagram socketpair end", fd: func(t *testing.T) int {
			a, b := socketpairOfType(t, unix.SOCK_DGRAM)
			t.Cleanup(func() { _ = unix.Close(b) })
			return a
		}},
		{name: "connected TCP socket", fd: func(t *testing.T) int {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { _ = listener.Close() })
			conn, err := net.Dial("tcp", listener.Addr().String())
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })
			f, err := conn.(*net.TCPConn).File()
			require.NoError(t, err)
			fd, err := unix.Dup(int(f.Fd()))
			require.NoError(t, err)
			require.NoError(t, f.Close())
			return fd
		}},
		{name: "unconnected unix stream socket", fd: func(t *testing.T) int {
			fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
			require.NoError(t, err)
			return fd
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fd := tt.fd(t)
			owned := true
			t.Cleanup(func() {
				if owned {
					_ = unix.Close(fd)
				}
			})
			// The witness keeps the object alive, so its identity cannot be
			// reused if adoptHandoff wrongly closes fd and the number is
			// handed out again; the test then closes only what it still owns.
			witness, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
			require.NoError(t, err)
			t.Cleanup(func() { _ = unix.Close(witness) })
			want, ok := identityOfFD(witness)
			require.True(t, ok)

			owned = false
			conn, err := adoptHandoff(fd)
			if conn != nil {
				t.Cleanup(func() { _ = conn.Close() })
			}
			got, open := identityOfFD(fd)
			owned = open && got == want

			require.Error(t, err)
			assert.Nil(t, conn)
			assert.True(t, owned, "an fd that failed validation must be left open")
		})
	}
}

func TestAdoptHandoff_ClosesTheOriginalAndReturnsACloseOnExecConn(t *testing.T) {
	candidateFD, spawnerFD := streamSocketpair(t)
	spawner := connOfFD(t, spawnerFD)

	conn, err := adoptHandoff(candidateFD)
	if conn != nil {
		t.Cleanup(func() { _ = conn.Close() })
	}

	require.NoError(t, err)
	require.NotNil(t, conn)
	syscallConn, ok := conn.(syscall.Conn)
	require.True(t, ok)
	raw, err := syscallConn.SyscallConn()
	require.NoError(t, err)
	var adopted fileIdentity
	var adoptedOpen bool
	require.NoError(t, raw.Control(func(fd uintptr) { adopted, adoptedOpen = identityOfFD(int(fd)) }))
	require.True(t, adoptedOpen)
	if original, open := identityOfFD(candidateFD); open {
		assert.NotEqual(t, adopted, original, "the original descriptor must be closed once the conn is adopted")
	}
	require.NoError(t, conn.SetDeadline(time.Now().Add(handoffPeerWait)))
	require.NoError(t, spawner.SetDeadline(time.Now().Add(handoffPeerWait)))
	_, err = conn.Write([]byte{handoffClaim})
	require.NoError(t, err)
	assert.Equal(t, handoffClaim, readClaim(spawner))
	_, err = spawner.Write([]byte{handoffGrant})
	require.NoError(t, err)
	reply := make([]byte, 1)
	_, err = io.ReadFull(conn, reply)
	require.NoError(t, err)
	assert.Equal(t, handoffGrant, reply[0])

	var fdFlags int
	var fcntlErr error
	require.NoError(t, raw.Control(func(fd uintptr) { fdFlags, fcntlErr = unix.FcntlInt(fd, unix.F_GETFD, 0) }))
	require.NoError(t, fcntlErr)
	assert.NotZero(t, fdFlags&unix.FD_CLOEXEC, "the adopted conn must be close-on-exec")

	require.NoError(t, conn.Close())
	_, err = spawner.Read(make([]byte, 1))
	assert.True(t, errors.Is(err, io.EOF), "closing the conn must close the last copy of the handoff, got %v", err)
}
