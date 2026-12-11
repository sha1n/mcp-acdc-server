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

// spawnSharedServer re-executes this launch as a detached shared server.
func spawnSharedServer(identity string, grantBy time.Time) sessionproxy.Attempt {
	return spawnSharedServerWith(os.Args[1:])(identity, grantBy)
}

// spawnSharedServerWith starts this executable with args as a detached
// shared server.
func spawnSharedServerWith(args []string) func(identity string, grantBy time.Time) sessionproxy.Attempt {
	return func(identity string, _ time.Time) sessionproxy.Attempt {
		executable, err := os.Executable()
		if err != nil {
			return sessionproxy.FailedAttempt(fmt.Errorf("failed to resolve the executable: %w", err))
		}
		return startDetached(sharedServerCommand(executable, args, identity))
	}
}

// sharedServerCommand prepends the identity flag so that an argument
// terminator in the launch cannot turn it into a positional argument.
func sharedServerCommand(executable string, args []string, identity string) *exec.Cmd {
	return detachedCommand(executable, append([]string{"--" + sharedServerIdentityFlag, identity}, args...)...)
}

// detachedCommand runs in a session of its own, so the host's terminal and
// process group signals do not reach it.
func detachedCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

// startDetached does not wait for the started process, because its outcome is
// observed only through the endpoint. The background wait exists solely to reap
// candidates that exit, such as those losing the identity lock, so they do not
// linger as zombies for the lifetime of the launching process. The candidate
// is granted as soon as it starts.
func startDetached(cmd *exec.Cmd) sessionproxy.Attempt {
	if err := cmd.Start(); err != nil {
		return sessionproxy.FailedAttempt(err)
	}
	a := &startedAttempt{retired: make(chan struct{})}
	go func() {
		a.err = cmd.Wait()
		close(a.retired)
	}()
	return a
}

// grantedAtStart is closed: a started candidate is granted at once.
var grantedAtStart = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// startedAttempt is a candidate granted when it started; it retires once it
// has been reaped.
type startedAttempt struct {
	retired chan struct{}
	err     error // written before retired closes
}

func (*startedAttempt) Granted() <-chan struct{} { return grantedAtStart }

func (a *startedAttempt) Retired() <-chan struct{} { return a.retired }

func (a *startedAttempt) Retirement() sessionproxy.Retirement {
	return sessionproxy.Retirement{Reason: sessionproxy.RetiredAfterGrant, Err: a.err}
}

func (*startedAttempt) Abandon() {}
