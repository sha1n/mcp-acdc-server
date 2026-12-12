package sharedserver

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
)

// Server states a status line reports. The set is open-ended: a reader must
// accept a state it does not know.
const (
	// StatusReady is the state of a shared server whose catalog is built and
	// which serves sessions.
	StatusReady = "ready"
	// StatusBuilding is the state of a shared server that is still building
	// its catalog.
	StatusBuilding = "building"
)

// MaxStatusLineLength bounds the bytes read while looking for the end of a
// status line.
const MaxStatusLineLength = 1 << 20

// StatusLine is the one line a shared server writes in reply to a status
// hello. Only Identity and State are required; every other field may be
// missing from the line of another binary version, and unknown fields are
// ignored. The line has no version number: an incompatible change needs a
// new hello kind.
//
// It carries no process ID on purpose: a reader takes the PID of a shared
// server from the peer credentials of the socket, which the server cannot
// misreport.
type StatusLine struct {
	Identity string `json:"identity"`
	State    string `json:"state"`
	Version  string `json:"version,omitempty"`
	// StartedAt is when the shared server began accepting, in UTC.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// ViewersLive is whether a viewer of the Web UI is live; nil when the
	// shared server did not report it.
	ViewersLive *bool `json:"viewers_live,omitempty"`
	// UIURL is empty when the Web UI is not running.
	UIURL   string `json:"ui_url,omitempty"`
	LogPath string `json:"log_path,omitempty"`
	// Settings is nil when the shared server did not report its settings,
	// which differs from an empty map.
	Settings map[string]any `json:"settings"`
	// Clients is nil when the shared server did not report its attached
	// sessions, which differs from an empty slice: no session attached.
	Clients []StatusClient `json:"clients"`
}

// StatusClient is one attached session in a status line.
type StatusClient struct {
	SessionID string `json:"session_id"`
	// ProxyPID is the process ID of the session proxy; 0 when unknown.
	ProxyPID int `json:"proxy_pid,omitempty"`
	// HostName and HostVersion identify the MCP host as it did in its
	// initialize request; both are empty until then.
	HostName    string     `json:"host_name,omitempty"`
	HostVersion string     `json:"host_version,omitempty"`
	AttachedAt  *time.Time `json:"attached_at,omitempty"`
}

// EncodeStatusLine encodes status as one JSON object followed by a newline.
func EncodeStatusLine(status StatusLine) ([]byte, error) {
	line, err := json.Marshal(status)
	if err != nil {
		return nil, fmt.Errorf("failed to encode status line: %w", err)
	}
	return append(line, '\n'), nil
}

// DecodeStatusLine decodes one status line, with or without its newline. A
// line whose identity is not a valid server identity or whose state is empty
// is not a status line.
func DecodeStatusLine(line []byte) (StatusLine, error) {
	var status StatusLine
	if err := json.Unmarshal(line, &status); err != nil {
		return StatusLine{}, fmt.Errorf("failed to decode status line: %w", err)
	}
	if !endpoint.ValidIdentity(status.Identity) {
		return StatusLine{}, fmt.Errorf("not a status line: invalid identity %q", status.Identity)
	}
	if status.State == "" {
		return StatusLine{}, errors.New("not a status line: no state")
	}
	return status, nil
}

// ReadStatusLine reads and decodes the first line of r, without waiting for
// the end of r. It reads at most MaxStatusLineLength bytes and may consume
// bytes that follow the line, so r is of no use afterwards.
func ReadStatusLine(r io.Reader) (StatusLine, error) {
	limited := &io.LimitedReader{R: r, N: MaxStatusLineLength}
	line, err := bufio.NewReader(limited).ReadBytes('\n')
	if err == nil {
		return DecodeStatusLine(line)
	}
	if limited.N <= 0 {
		return StatusLine{}, errors.New("failed to read status line: line too long")
	}
	return StatusLine{}, fmt.Errorf("failed to read status line: %w", err)
}
