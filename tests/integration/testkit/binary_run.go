//go:build unix

package testkit

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

// runWaitDelay bounds the wait for the output pipes of a command that was
// killed at its deadline.
const runWaitDelay = 2 * time.Second

// CommandResult is how one command of the binary that ran to its exit ended
// and what it wrote.
type CommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Run runs the binary with args in this environment, with no stdin, and
// returns once it has exited. It is for commands that start no shared
// server, such as list and browse --pid: the command is not a launch the
// leak guard takes a linger from. A command still running at the deadline
// is killed through its own handle and fails the test.
func (e *BinaryEnv) Run(t testing.TB, deadline time.Time, args ...string) CommandResult {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, e.Binary, args...)
	cmd.Env = e.env
	cmd.Dir = e.Root
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = runWaitDelay

	err := cmd.Run()

	result := CommandResult{Stdout: stdout.String(), Stderr: stderr.String()}
	var exited *exec.ExitError
	switch {
	case ctx.Err() != nil:
		t.Fatalf("%s %v did not exit before the deadline; stdout:\n%s\nstderr:\n%s", e.Binary, args, result.Stdout, result.Stderr)
	case errors.As(err, &exited):
		result.ExitCode = exited.ExitCode()
	case err != nil:
		t.Fatalf("failed to run %s %v: %v", e.Binary, args, err)
	}
	return result
}
