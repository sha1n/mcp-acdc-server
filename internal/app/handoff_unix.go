//go:build unix

package app

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// handoffFD is the descriptor on which a spawner hands a candidate its end
// of the handoff connection.
const handoffFD = 3

// adoptHandoff takes ownership of fd once it is proven to be a connected Unix
// stream socket and returns it as a close-on-exec connection. A fd that fails
// validation is left open, since it may belong to someone else, such as the
// Go runtime when the process was started without fd 3.
func adoptHandoff(fd int) (net.Conn, error) {
	if err := validateHandoffFD(fd); err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	f := os.NewFile(uintptr(fd), "shared-server-handoff")
	conn, err := net.FileConn(f)
	closeErr := f.Close()
	if err != nil {
		return nil, fmt.Errorf("failed to adopt the shared server handoff: %w", err)
	}
	if closeErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to adopt the shared server handoff: %w", closeErr)
	}
	return conn, nil
}

// validateHandoffFD proves, without changing fd, that it is a connected
// AF_UNIX SOCK_STREAM socket.
func validateHandoffFD(fd int) error {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return fmt.Errorf("shared server handoff fd %d: %w", fd, err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return fmt.Errorf("shared server handoff fd %d is not a socket", fd)
	}
	socketType, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		return fmt.Errorf("shared server handoff fd %d: %w", fd, err)
	}
	if socketType != unix.SOCK_STREAM {
		return fmt.Errorf("shared server handoff fd %d is not a stream socket", fd)
	}
	if err := unixStreamPeer(fd); err != nil {
		return fmt.Errorf("shared server handoff fd %d is not a connected Unix socket: %w", fd, err)
	}
	return nil
}
