package sharedserver

import (
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/procargs"
	"golang.org/x/sys/unix"
)

// processInfo returns the start time and the absolute content directory of
// the process pid as the OS reports them; either is its zero value when
// unknown.
func processInfo(pid int) (startedAt time.Time, contentDir string) {
	if pid < 1 {
		return time.Time{}, ""
	}
	if proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid); err == nil && proc.Proc.P_pid == int32(pid) {
		startedAt = time.Unix(proc.Proc.P_starttime.Unix())
	}
	if buf, err := unix.SysctlRaw("kern.procargs2", pid); err == nil {
		if args, err := procargs.Parse(buf); err == nil {
			contentDir = contentDirFromArgs(args)
		}
	}
	return startedAt, contentDir
}
