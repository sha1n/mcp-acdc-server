//go:build unix

package testkit

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeRunTestScript(t *testing.T, body string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "command")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n"+body), 0o700))
	return script
}

func TestBinaryEnvRun_ReturnsTheOutputAndExitCodeOfTheCommand(t *testing.T) {
	env := NewBinaryEnv(t, writeRunTestScript(t, "echo \"out $1 $HOME\"\necho \"err $(pwd)\" >&2\nexit 3\n"))

	result := env.Run(t, time.Now().Add(SharedServerDeadline), "arg")

	assert.Equal(t, "out arg "+env.home()+"\n", result.Stdout)
	assert.Contains(t, result.Stderr, "err ")
	assert.Contains(t, result.Stderr, filepath.Base(env.Root))
	assert.Equal(t, 3, result.ExitCode)
}

func TestBinaryEnvRun_ASuccessfulCommandHasExitCodeZero(t *testing.T) {
	env := NewBinaryEnv(t, writeRunTestScript(t, "cat\necho done\n"))

	result := env.Run(t, time.Now().Add(SharedServerDeadline))

	assert.Equal(t, CommandResult{Stdout: "done\n"}, result, "stdin is the null device, so cat ends at once")
}

func TestBinaryEnvRun_DoesNotCountAsALaunch(t *testing.T) {
	env := NewBinaryEnv(t, writeRunTestScript(t, "exit 0\n"))

	env.Run(t, time.Now().Add(SharedServerDeadline), "--shared-server-linger", "10m")

	assert.False(t, env.launched)
}
