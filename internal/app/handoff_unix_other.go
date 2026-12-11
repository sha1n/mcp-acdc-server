//go:build unix && !linux && !darwin

package app

import (
	"errors"

	"golang.org/x/sys/unix"
)

var errNotUnixSocket = errors.New("not an AF_UNIX socket")

func unixStreamPeer(fd int) error {
	name, err := unix.Getsockname(fd)
	if err != nil {
		return err
	}
	if _, ok := name.(*unix.SockaddrUnix); !ok {
		return errNotUnixSocket
	}
	_, err = unix.Getpeername(fd)
	return err
}
