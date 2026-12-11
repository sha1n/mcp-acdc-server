//go:build unix

package app

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
)

// spawnSharedServer re-executes this launch as a detached candidate.
func spawnSharedServer(identity string, grantBy time.Time) sessionproxy.Attempt {
	return spawnSharedServerWith(os.Args[1:])(identity, grantBy)
}

// spawnSharedServerWith starts this executable with args as a detached
// candidate, owned by the returned attempt until it is granted.
func spawnSharedServerWith(args []string) func(identity string, grantBy time.Time) sessionproxy.Attempt {
	return func(identity string, grantBy time.Time) sessionproxy.Attempt {
		executable, err := os.Executable()
		if err != nil {
			return sessionproxy.FailedAttempt(fmt.Errorf("failed to resolve the executable: %w", err))
		}
		return startCandidate(executable, args, identity, grantBy)
	}
}

// sharedServerCommand prepends the identity and handoff flags so that an
// argument terminator in the launch cannot turn them into positional
// arguments. The handoff flag is one token right after the identity value, so
// the identity stays at $2.
func sharedServerCommand(executable string, args []string, identity string) *exec.Cmd {
	prefix := []string{"--" + sharedServerIdentityFlag, identity, "--" + sharedServerHandoffFlag + "=" + handoffProtocolVersion}
	return detachedCommand(executable, append(prefix, args...)...)
}

// detachedCommand runs in a session of its own, so the host's terminal and
// process group signals do not reach it.
func detachedCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}
