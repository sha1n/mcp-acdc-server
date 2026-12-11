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
// server exits, or deadline passes; the last two fail the test. A refused
// dial is retried because net.ListenUnix creates the socket file at bind(2),
// before listen(2). exited carries the server's single exit result in a
// buffered channel; a received result is put back so the caller's own cleanup
// still observes it. The caller owns the returned connection and must close
// it.
func DialWhenListening(t testing.TB, socketPath string, exited chan error, deadline time.Time) net.Conn {
	t.Helper()
	dialCtx, cancelDial := context.WithDeadline(context.Background(), deadline)
	defer cancelDial()
	watch := watchExit(exited, cancelDial)
	defer watch.stop()
	budget := time.NewTimer(time.Until(deadline))
	defer budget.Stop()
	retry := time.NewTicker(retryInterval)
	defer retry.Stop()
	var dialer net.Dialer
	lastErr := errors.New("no dial attempted")
	for {
		watch.failIfExited(t, socketPath, lastErr)
		if !time.Now().Before(deadline) {
			t.Fatalf("socket %s never accepted a connection: %v", socketPath, lastErr)
		}
		conn, err := dialer.DialContext(dialCtx, "unix", socketPath)
		if err == nil {
			return conn
		}
		lastErr = err
		select {
		case <-watch.exited:
		case <-budget.C:
		case <-retry.C:
		}
	}
}

// exitWatch receives the server's exit result while a dial may be blocked and
// cancels that dial. It holds the result until stop puts it back, so the
// result is restored exactly once whichever way the dial loop ends.
type exitWatch struct {
	results chan error
	halt    chan struct{}
	// exited is closed after result is set; closed only on an observed exit.
	exited chan struct{}
	done   chan struct{}
	result error
}

func watchExit(results chan error, cancelDial context.CancelFunc) *exitWatch {
	w := &exitWatch{results: results, halt: make(chan struct{}), exited: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		select {
		case w.result = <-results:
			close(w.exited)
			cancelDial()
		case <-w.halt:
		}
	}()
	return w
}

func (w *exitWatch) failIfExited(t testing.TB, socketPath string, lastErr error) {
	t.Helper()
	select {
	case <-w.exited:
		t.Fatalf("server exited before accepting on %s: %v (last dial error: %v)", socketPath, w.result, lastErr)
	default:
	}
}

func (w *exitWatch) stop() {
	close(w.halt)
	<-w.done
	select {
	case <-w.exited:
		w.results <- w.result
	default:
	}
}
