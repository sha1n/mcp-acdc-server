//go:build unix && !darwin && !linux

package sharedserver

import "time"

// processInfo returns the start time and the absolute content directory of
// the process pid as the OS reports them; either is its zero value when
// unknown.
func processInfo(pid int) (startedAt time.Time, contentDir string) {
	return time.Time{}, ""
}
