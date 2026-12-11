// Package sockdial dials a server's Unix socket once the server listens.
package sockdial

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

const retryInterval = 10 * time.Millisecond

// DialWhenListening retries a Unix dial of socketPath until it connects, the
// server exits, or deadline passes; the last two fail the test, and an exit
// observed by then wins over both a connection and the deadline. A refused
// dial is retried because net.ListenUnix creates the socket file at bind(2),
// before listen(2). exited carries the server's single exit result in a
// buffered channel; a received result is put back so the caller's own cleanup
// still observes it. The caller owns the returned connection and must close
// it.
func DialWhenListening(t testing.TB, socketPath string, exited chan error, deadline time.Time) net.Conn {
	t.Helper()
	budget := time.NewTimer(time.Until(deadline))
	defer budget.Stop()
	retry := time.NewTicker(retryInterval)
	defer retry.Stop()
	lastErr := errors.New("no dial attempted")
	failOnExit := func(result error) {
		t.Helper()
		exited <- result
		t.Fatalf("server exited before accepting on %s: %v (last dial error: %v)", socketPath, result, lastErr)
	}
	for {
		select {
		case result := <-exited:
			failOnExit(result)
		default:
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("socket %s never accepted a connection: %v", socketPath, lastErr)
		}
		conn, exit, err := dialUnlessExited(socketPath, exited, deadline)
		if exit.observed {
			if conn != nil {
				_ = conn.Close()
			}
			failOnExit(exit.result)
		}
		if err == nil {
			return conn
		}
		lastErr = err
		select {
		case result := <-exited:
			failOnExit(result)
		case <-budget.C:
		case <-retry.C:
		}
	}
}

type exitObservation struct {
	observed bool
	result   error
}

// dialUnlessExited dials once, cancelling the dial if the server exits while
// it is in flight. The watcher is joined before returning, so a result it
// received is handed back to the caller and never left in flight. An exit
// queued when the watcher stopped is also reported: with both ready, the
// watcher may have selected halt.
func dialUnlessExited(socketPath string, exited chan error, deadline time.Time) (net.Conn, exitObservation, error) {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	halt := make(chan struct{})
	watched := make(chan exitObservation, 1)
	go func() {
		select {
		case result := <-exited:
			cancel()
			watched <- exitObservation{observed: true, result: result}
		case <-halt:
			watched <- exitObservation{}
		}
	}()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", socketPath)
	close(halt)
	exit := <-watched
	if !exit.observed {
		select {
		case result := <-exited:
			exit = exitObservation{observed: true, result: result}
		default:
		}
	}
	return conn, exit, err
}
