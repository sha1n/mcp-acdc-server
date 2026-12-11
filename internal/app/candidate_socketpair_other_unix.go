//go:build unix && !linux

package app

import "syscall"

// candidateSocketpair returns a connected AF_UNIX stream pair, both ends
// close-on-exec. Without SOCK_CLOEXEC, ForkLock keeps a concurrent exec from
// inheriting either end before it is marked.
func candidateSocketpair() ([2]int, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return fds, err
	}
	syscall.CloseOnExec(fds[0])
	syscall.CloseOnExec(fds[1])
	return fds, nil
}
