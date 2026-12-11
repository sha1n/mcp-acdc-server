// Package sockdial dials a server's Unix socket once the server listens.
package sockdial

import (
	"errors"
	"net"
	"testing"
	"time"
)

const retryInterval = 10 * time.Millisecond

// DialWhenListening retries a Unix dial of socketPath until it connects, the
// server exits, or deadline passes; the last two fail the test. A refused
// dial is retried because net.ListenUnix creates the socket file at bind(2),
// before listen(2). exited carries the server's single exit result in a
// buffered channel; a received result is put back so the caller's own cleanup
// still observes it. The returned connection is closed in t's cleanup.
func DialWhenListening(t testing.TB, socketPath string, exited chan error, deadline time.Time) net.Conn {
	t.Helper()
	dialer := net.Dialer{Deadline: deadline}
	budget := time.NewTimer(time.Until(deadline))
	defer budget.Stop()
	retry := time.NewTicker(retryInterval)
	defer retry.Stop()
	lastErr := errors.New("no dial attempted")
	for {
		if !time.Now().Before(deadline) {
			t.Fatalf("socket %s never accepted a connection: %v", socketPath, lastErr)
		}
		conn, err := dialer.Dial("unix", socketPath)
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
			return conn
		}
		lastErr = err
		select {
		case result := <-exited:
			exited <- result
			t.Fatalf("server exited before accepting on %s: %v (last dial error: %v)", socketPath, result, lastErr)
		case <-budget.C:
			t.Fatalf("socket %s never accepted a connection: %v", socketPath, lastErr)
		case <-retry.C:
		}
	}
}
