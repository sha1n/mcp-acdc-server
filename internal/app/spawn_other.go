//go:build !unix

package app

import (
	"errors"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
)

// spawnSharedServer is never reached on these platforms: every launch there
// is a per-session server.
func spawnSharedServer(string, time.Time) sessionproxy.Attempt {
	return sessionproxy.FailedAttempt(errors.New("a shared server cannot be spawned on this platform"))
}

func spawnSharedServerWith([]string) func(string, time.Time) sessionproxy.Attempt {
	return spawnSharedServer
}
