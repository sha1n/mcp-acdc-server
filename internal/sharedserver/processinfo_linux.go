package sharedserver

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"time"
)

// processInfo returns the start time and the absolute content directory of
// the process pid as the OS reports them; either is its zero value when
// unknown.
func processInfo(pid int) (startedAt time.Time, contentDir string) {
	if pid < 1 {
		return time.Time{}, ""
	}
	if t, err := processStartTime(pid); err == nil {
		startedAt = t
	}
	if cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil {
		args := strings.Split(string(bytes.TrimSuffix(cmdline, []byte{0})), "\x00")
		contentDir = contentDirFromArgs(args)
	}
	return startedAt, contentDir
}

func processStartTime(pid int) (time.Time, error) {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return time.Time{}, err
	}
	ticks, err := parseProcStatStartTicks(stat)
	if err != nil {
		return time.Time{}, err
	}
	boot, err := bootTime()
	if err != nil {
		return time.Time{}, err
	}
	return startTimeFromTicks(boot, ticks)
}

func bootTime() (time.Time, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	return parseBootTime(f)
}
