//go:build unix && !darwin && !linux

package sharedserver

import "net"

// peerPID reports no process ID: this platform has no lookup that is wired
// here, so a peer's PID is unknown.
func peerPID(*net.UnixConn) (pid int, ok bool) {
	return 0, false
}
