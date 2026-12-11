//go:build darwin

package app

import "golang.org/x/sys/unix"

// LOCAL_PEERPID is defined only for connected AF_UNIX sockets, so its
// success proves both the family and the connection.
func unixStreamPeer(fd int) error {
	_, err := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	return err
}
