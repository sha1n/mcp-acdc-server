//go:build !unix

package app

import (
	"errors"
	"net"
)

// handoffFD is the descriptor on which a spawner hands a candidate its end
// of the handoff connection.
const handoffFD = 3

func adoptHandoff(int) (net.Conn, error) {
	return nil, errors.New("the shared server handoff requires a Unix platform")
}
