//go:build linux

package app

import (
	"errors"

	"golang.org/x/sys/unix"
)

var errNotUnixSocket = errors.New("not an AF_UNIX socket")

func unixStreamPeer(fd int) error {
	domain, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_DOMAIN)
	if err != nil {
		return err
	}
	if domain != unix.AF_UNIX {
		return errNotUnixSocket
	}
	_, err = unix.Getpeername(fd)
	return err
}
