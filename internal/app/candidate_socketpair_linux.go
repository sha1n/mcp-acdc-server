//go:build linux

package app

import "syscall"

// candidateSocketpair returns a connected AF_UNIX stream pair, both ends
// close-on-exec from creation.
func candidateSocketpair() ([2]int, error) {
	return syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
}
