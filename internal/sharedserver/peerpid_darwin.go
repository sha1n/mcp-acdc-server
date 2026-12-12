package sharedserver

import (
	"net"

	"golang.org/x/sys/unix"
)

// peerPID returns the process ID the kernel reports for the other end of
// conn. It is not known once that end has closed.
func peerPID(conn *net.UnixConn) (pid int, ok bool) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, false
	}
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		pid, sockErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil || sockErr != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}
