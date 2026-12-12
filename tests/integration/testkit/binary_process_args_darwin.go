package testkit

import (
	"fmt"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/procargs"
	"golang.org/x/sys/unix"
)

func processArgs(pid int) ([]string, error) {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, fmt.Errorf("kern.procargs2 of %d: %w", pid, err)
	}
	return procargs.Parse(buf)
}
