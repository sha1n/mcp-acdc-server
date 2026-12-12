package sharedserver

import (
	"net"

	"golang.org/x/sys/unix"
)

// peerPID returns the process ID the kernel reports for the other end of
// conn: that of the process that connected or listened. It is not known for
// a peer in a PID namespace this process cannot see.
func peerPID(conn *net.UnixConn) (pid int, ok bool) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, false
	}
	var cred *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || sockErr != nil || cred.Pid <= 0 {
		return 0, false
	}
	return int(cred.Pid), true
}
