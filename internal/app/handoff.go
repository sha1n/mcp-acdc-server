package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/spf13/pflag"
)

const (
	handoffProtocolVersion      = "1"
	handoffClaim           byte = 'C'
	handoffGrant           byte = 'G'
	handoffExchangeCap          = 500 * time.Millisecond
)

var errHandoffDenied = errors.New("shared server handoff denied")

// openHandoff adopts the handoff connection at handoffFD when the handoff
// flag was supplied, and returns nil, nil otherwise. The flag is checked
// before any fd access, so a malformed invocation never touches the fd.
func openHandoff(flags *pflag.FlagSet) (net.Conn, error) {
	value, supplied := sharedServerHandoff(flags)
	if !supplied {
		return nil, nil
	}
	if _, identitySupplied := sharedServerIdentity(flags); !identitySupplied {
		return nil, errors.New("--shared-server-handoff requires --shared-server-identity")
	}
	if value != handoffProtocolVersion {
		return nil, fmt.Errorf("unsupported shared server handoff version %q", value)
	}
	return adoptHandoff(handoffFD)
}

// handoffGate's gate closes conn on every return, and no cancellation
// callback outlives it.
func handoffGate(conn net.Conn, exchangeCap time.Duration) func(context.Context) error {
	return func(ctx context.Context) error {
		defer func() { _ = conn.Close() }()
		if err := conn.SetDeadline(time.Now().Add(exchangeCap)); err != nil {
			return err
		}
		cancelled := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			_ = conn.Close()
			close(cancelled)
		})
		// stop does not wait for a callback that has already started.
		defer func() {
			if !stop() {
				<-cancelled
			}
		}()
		// AfterFunc closes conn on another goroutine, so a context cancelled
		// already could otherwise still let the claim through.
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := conn.Write([]byte{handoffClaim}); err != nil {
			return err
		}
		reply := make([]byte, 1)
		if _, err := io.ReadFull(conn, reply); err != nil {
			return err
		}
		if reply[0] != handoffGrant {
			return errHandoffDenied
		}
		return nil
	}
}
