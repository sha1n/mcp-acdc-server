package sessionproxy

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eofOrderGuard bounds waits for steps a correct proxy takes at once; it only
// turns a hang into a failure.
const eofOrderGuard = 5 * time.Second

// deadlineRecordingConn reports every write deadline the proxy sets without
// handing it to the wrapped connection, so no wall clock decides a write. The
// test declares the deadline in force expired; a write that starts under it
// fails with nothing written, as on a socket, and a write that starts under a
// deadline set after that goes through.
type deadlineRecordingConn struct {
	net.Conn
	deadlines chan struct{}

	mu      sync.Mutex
	set     int
	expired int
}

func (c *deadlineRecordingConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	expired := c.set > 0 && c.set == c.expired
	c.mu.Unlock()
	if expired {
		return 0, os.ErrDeadlineExceeded
	}
	return c.Conn.Write(p)
}

func (c *deadlineRecordingConn) SetWriteDeadline(time.Time) error {
	c.mu.Lock()
	c.set++
	c.mu.Unlock()
	select {
	case c.deadlines <- struct{}{}:
	default:
	}
	return nil
}

// expire lets the deadline in force pass.
func (c *deadlineRecordingConn) expire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expired = c.set
}

func awaitSignal[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(eofOrderGuard):
		t.Fatal(what)
		var zero T
		return zero
	}
}

func TestSessionServe_StdinEOFDeliversALineWhoseWriteStartsAfterTheEOFWriteLimit(t *testing.T) {
	proxySide, serverSide := relayPipe(t)
	conn := &deadlineRecordingConn{Conn: proxySide, deadlines: make(chan struct{}, 1)}
	stdin, host := io.Pipe()
	t.Cleanup(func() { _ = host.Close() })
	input := readHostInput(stdin)
	t.Cleanup(input.stop)
	taken := make(chan struct{}, 1)
	release := make(chan struct{})
	s := &session{
		cfg:    Config{Logger: slog.New(slog.DiscardHandler), Stdout: io.Discard},
		input:  input,
		ledger: newLedger(),
		beforeServerWrite: func() {
			taken <- struct{}{}
			<-release
		},
	}
	received := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(serverSide)
		received <- data
	}()
	done := make(chan error, 1)
	go func() {
		done <- s.serve(context.Background(), &attachment{conn: conn, fromServer: bufio.NewReader(proxySide)})
	}()
	last := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n"

	_, err := io.WriteString(host, last)
	require.NoError(t, err)
	awaitSignal(t, taken, "the forwarder never took the last line")
	require.NoError(t, host.Close())
	awaitSignal(t, conn.deadlines, "the session never observed host stdin EOF")
	conn.expire()
	close(release)

	require.NoError(t, awaitSignal(t, done, "the session did not end"))
	assert.Equal(t, last, string(awaitSignal(t, received, "the session did not close the connection")),
		"a line taken before host stdin EOF reaches a reading shared server however late its write starts")
}
