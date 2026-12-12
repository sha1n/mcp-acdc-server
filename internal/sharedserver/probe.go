package sharedserver

import (
	"errors"
	"time"
)

// Probe states. A probe that received a status line carries that line's own
// state instead, which is ProbeReady, ProbeBuilding or a state a newer shared
// server reports.
const (
	ProbeReady    = StatusReady
	ProbeBuilding = StatusBuilding
	// ProbeNoStatus is a shared server that accepted the connection but gave
	// no valid status line in time: an older binary, or a frozen process.
	ProbeNoStatus = "no-status"
	// ProbeStale is a socket file nobody listens on.
	ProbeStale = "stale"
	// ProbeUnreachable is a socket that could not be dialed for any other
	// reason.
	ProbeUnreachable = "unreachable"
)

// Probe is what one socket of the endpoint directory answered.
type Probe struct {
	Identity string
	State    string
	// PID is the process ID the kernel reports for the listening end of the
	// socket, never one the server claims. It is 0 when unknown, which it
	// always is for ProbeStale and ProbeUnreachable.
	PID int
	// ProcessStartedAt is the start time the OS reports for the process
	// PID, zero when unknown.
	ProcessStartedAt time.Time
	// ProcessContentDir is the absolute content directory named by the
	// --content-dir flag in the arguments of the process PID, empty when
	// unknown.
	ProcessContentDir string
	// Status is non-nil only when a valid status line for Identity was
	// received.
	Status *StatusLine
}

// ErrNoServerWithPID reports that no dialable shared server in the endpoint
// directory has the requested process ID.
var ErrNoServerWithPID = errors.New("no running shared server of this user has that PID")
