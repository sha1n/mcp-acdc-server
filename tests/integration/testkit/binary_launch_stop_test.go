//go:build unix

package testkit

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var shortStopTimings = stopTimings{stdin: 300 * time.Millisecond, term: 300 * time.Millisecond, kill: 5 * time.Second}

// overlongLine exceeds the 16 MiB token limit of the launch's output pump.
const overlongLine = 17 * 1024 * 1024

func TestBinaryLaunch_StopClosesStdinThenEscalates(t *testing.T) {
	tests := []struct {
		name    string
		script  string
		signals []os.Signal
		check   func(t *testing.T, status syscall.WaitStatus)
	}{
		{
			name:   "ends on stdin EOF",
			script: "echo ready; cat >/dev/null; exit 0",
			check: func(t *testing.T, status syscall.WaitStatus) {
				assert.False(t, status.Signaled(), "signalled by %v", status.Signal())
				assert.Equal(t, 0, status.ExitStatus())
			},
		},
		{
			name:    "ends on SIGTERM",
			script:  "trap 'exit 7' TERM; echo ready; while :; do sleep 0.05; done",
			signals: []os.Signal{syscall.SIGTERM},
			check: func(t *testing.T, status syscall.WaitStatus) {
				assert.False(t, status.Signaled(), "signalled by %v", status.Signal())
				assert.Equal(t, 7, status.ExitStatus())
			},
		},
		{
			name:    "ignores SIGTERM",
			script:  "trap '' TERM; echo ready; while :; do sleep 0.05; done",
			signals: []os.Signal{syscall.SIGTERM, syscall.SIGKILL},
			check: func(t *testing.T, status syscall.WaitStatus) {
				require.True(t, status.Signaled(), "exited %d", status.ExitStatus())
				assert.Equal(t, syscall.SIGKILL, status.Signal())
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := NewBinaryEnv(t, writeLaunchScript(t, tt.script)).Start(t)
			l.stopTimings = shortStopTimings
			signals := recordStopSignals(l)
			// The ready line orders the stop after the trap is installed.
			line, err := l.ReadLine(time.Now().Add(5 * time.Second))
			require.NoError(t, err)
			require.Equal(t, "ready", line)

			l.stop(t)

			tt.check(t, stoppedStatus(t, l))
			assert.Equal(t, tt.signals, *signals, "the signals stop escalated to")
		})
	}
}

// recordStopSignals records every signal stop attempts on l, in order.
func recordStopSignals(l *BinaryLaunch) *[]os.Signal {
	var signals []os.Signal
	l.onStopSignal = func(sig os.Signal) { signals = append(signals, sig) }
	return &signals
}

// A line beyond the pump's token limit ends the pump's scan while the child
// keeps its stdout open and runs on: stop must still end and reap it.
func TestBinaryLaunch_StopEndsAChildPastAnOverlongLine(t *testing.T) {
	written := filepath.Join(t.TempDir(), "written")
	// The child exits by itself after about ten seconds, so it is not left
	// running when stop fails to end it. It writes nothing after the long
	// line, whose write fails once the pump stops reading: a shell write would
	// end it by SIGPIPE and hide the escalation under test.
	script := fmt.Sprintf(`trap '' TERM
head -c %d /dev/zero | tr '\0' x
: > '%s'
i=0; while [ "$i" -lt 200 ]; do sleep 0.05; i=$((i+1)); done`, overlongLine, written)
	l := NewBinaryEnv(t, writeLaunchScript(t, script)).Start(t)
	l.stopTimings = shortStopTimings
	signals := recordStopSignals(l)
	require.Eventually(t, func() bool { _, err := os.Stat(written); return err == nil }, 30*time.Second, 10*time.Millisecond,
		"the child did not finish writing its long line")

	l.stop(t)

	status := stoppedStatus(t, l)
	require.True(t, status.Signaled(), "exited %d", status.ExitStatus())
	assert.Equal(t, syscall.SIGKILL, status.Signal())
	assert.Equal(t, []os.Signal{syscall.SIGTERM, syscall.SIGKILL}, *signals)
}

// Once the scan stops on an overlong line no further line can come, so
// ReadLine reports the end of output at once, though the child runs on with
// its stdout open.
func TestBinaryLaunch_ReadLineEndsWhenTheScanStopsOnAnOverlongLine(t *testing.T) {
	written := filepath.Join(t.TempDir(), "written")
	// The child outlives the test's wait by far and exits by itself, so it
	// is not left running when stop fails to end it.
	script := fmt.Sprintf(`trap '' TERM
head -c %d /dev/zero | tr '\0' x
: > '%s'
i=0; while [ "$i" -lt 200 ]; do sleep 0.05; i=$((i+1)); done`, overlongLine, written)
	l := NewBinaryEnv(t, writeLaunchScript(t, script)).Start(t)
	l.stopTimings = shortStopTimings
	require.Eventually(t, func() bool { _, err := os.Stat(written); return err == nil }, 30*time.Second, 10*time.Millisecond,
		"the child did not finish writing its long line")

	_, err := l.ReadLine(time.Now().Add(2 * time.Second))

	assert.EqualError(t, err, "stdout ended")
	assert.False(t, l.ended(0), "the child had already ended")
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
