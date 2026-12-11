//go:build unix

package testkit

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var shortStopTimings = stopTimings{stdin: 300 * time.Millisecond, term: 300 * time.Millisecond, kill: 5 * time.Second}

func TestBinaryLaunch_StopClosesStdinThenEscalates(t *testing.T) {
	tests := []struct {
		name   string
		script string
		check  func(t *testing.T, status syscall.WaitStatus, stopped time.Duration)
	}{
		{
			name:   "ends on stdin EOF",
			script: "echo ready; cat >/dev/null; exit 0",
			check: func(t *testing.T, status syscall.WaitStatus, stopped time.Duration) {
				assert.False(t, status.Signaled(), "signalled by %v", status.Signal())
				assert.Equal(t, 0, status.ExitStatus())
				assert.Less(t, stopped, shortStopTimings.stdin)
			},
		},
		{
			name:   "ends on SIGTERM",
			script: "trap 'exit 7' TERM; echo ready; while :; do sleep 0.05; done",
			check: func(t *testing.T, status syscall.WaitStatus, _ time.Duration) {
				assert.False(t, status.Signaled(), "signalled by %v", status.Signal())
				assert.Equal(t, 7, status.ExitStatus())
			},
		},
		{
			name:   "ignores SIGTERM",
			script: "trap '' TERM; echo ready; while :; do sleep 0.05; done",
			check: func(t *testing.T, status syscall.WaitStatus, _ time.Duration) {
				require.True(t, status.Signaled(), "exited %d", status.ExitStatus())
				assert.Equal(t, syscall.SIGKILL, status.Signal())
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := NewBinaryEnv(t, writeLaunchScript(t, tt.script)).Start(t)
			l.stopTimings = shortStopTimings
			// The ready line orders the stop after the trap is installed.
			line, err := l.ReadLine(time.Now().Add(5 * time.Second))
			require.NoError(t, err)
			require.Equal(t, "ready", line)

			began := time.Now()
			l.stop(t)
			stopped := time.Since(began)

			tt.check(t, stoppedStatus(t, l), stopped)
		})
	}
}

func TestBinaryLaunch_SendsNoSignalOnceItsReapHasBegun(t *testing.T) {
	l := NewBinaryEnv(t, writeLaunchScript(t, "exec 1>&-; read _; exit 3")).Start(t)
	require.Eventually(t, l.reapBegun, 5*time.Second, 10*time.Millisecond)

	assert.ErrorIs(t, l.HardKill(), os.ErrProcessDone)
	assert.ErrorIs(t, l.Signal(syscall.SIGTERM), os.ErrProcessDone)

	require.NoError(t, l.Send("x"))
	code, err := l.Wait(time.Now().Add(5 * time.Second))
	require.NoError(t, err)
	assert.Equal(t, 3, code)
	status := l.cmd.ProcessState.Sys().(syscall.WaitStatus)
	assert.False(t, status.Signaled(), "signalled by %v", status.Signal())
}

func TestBinaryLaunch_StopDrainsOutputNobodyRead(t *testing.T) {
	script := `i=0; while [ "$i" -lt 200 ]; do echo "line $i"; i=$((i+1)); done; cat >/dev/null; exit 0`
	l := NewBinaryEnv(t, writeLaunchScript(t, script)).Start(t)
	l.stopTimings = shortStopTimings

	l.stop(t)

	status := stoppedStatus(t, l)
	assert.False(t, status.Signaled(), "signalled by %v", status.Signal())
	assert.Equal(t, 0, status.ExitStatus())
}

func writeLaunchScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "launch.sh")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return path
}

func stoppedStatus(t *testing.T, l *BinaryLaunch) syscall.WaitStatus {
	t.Helper()
	select {
	case <-l.done:
	default:
		t.Fatal("the launch had not ended when stop returned")
	}
	return l.cmd.ProcessState.Sys().(syscall.WaitStatus)
}
