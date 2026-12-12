//go:build unix

package testkit

import (
	"encoding/json"
	"io"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const launchHarnessInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"testkit","version":"1.0.0"}}}`

func TestWriteLineUnlessEnded_LaunchThatEndedWithoutReadingDoesNotFailTheTest(t *testing.T) {
	h := NewSharedServerHarness(t)
	legacy := CreateTestContentDir(t, &ContentDirOptions{Files: map[string]string{"mcp-metadata.yaml": "server:\n  name: legacy\n"}})
	args := SharedLaunchArgs(legacy, "--server-mode", "session")
	l := StartLaunch(t, h.SessionProxyParams(args), h.Binary, args...)
	require.Error(t, l.Wait(SharedServerDeadline), "content that fails to load ends the launch before it reads host stdin")

	l.WriteLineUnlessEnded(launchHarnessInitialize)
}

func TestWriteLineUnlessEnded_RunningLaunchReceivesTheLine(t *testing.T) {
	h := NewSharedServerHarness(t)
	args := SharedLaunchArgs(CreateTestContentDir(t, nil), "--server-mode", "session")
	l := StartLaunch(t, h.SessionProxyParams(args), h.Binary, args...)

	l.WriteLineUnlessEnded(launchHarnessInitialize)

	var response struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	require.NoError(t, json.Unmarshal(l.ReadLine(), &response))
	assert.Equal(t, "2.0", response.JSONRPC)
	assert.Equal(t, 1, response.ID)
	assert.NotEmpty(t, response.Result, "the initialize request is answered")
	assert.Empty(t, response.Error)
}

// A host stdin closed by anything but the end of the launch is a failure,
// even when the launch has ended by the time the write is checked.
func TestWriteLineUnlessEnded_HostStdinClosedBeforeTheLaunchEndedFailsTheTest(t *testing.T) {
	cases := []struct {
		name  string
		close func(r *io.PipeReader, w *io.PipeWriter)
	}{
		{name: "host stdin EOF", close: func(_ *io.PipeReader, w *io.PipeWriter) { _ = w.Close() }},
		{name: "host stdin torn down", close: func(_ *io.PipeReader, w *io.PipeWriter) { _ = w.CloseWithError(io.ErrClosedPipe) }},
		{name: "launch side closed", close: func(r *io.PipeReader, _ *io.PipeWriter) { _ = r.CloseWithError(io.ErrClosedPipe) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, w := io.Pipe()
			tc.close(r, w)
			done := make(chan struct{})
			close(done)
			rec := &failureRecorder{TB: t}
			l := &LaunchUnderTest{t: rec, stdin: w, done: done}

			ran := make(chan struct{})
			go func() {
				defer close(ran)
				l.WriteLineUnlessEnded(launchHarnessInitialize)
			}()
			<-ran

			assert.True(t, rec.failed, "the write to a prematurely closed host stdin fails the test")
		})
	}
}

// failureRecorder records a failure instead of failing the wrapped test.
type failureRecorder struct {
	testing.TB
	failed bool
}

func (r *failureRecorder) Helper() {}

func (r *failureRecorder) Errorf(string, ...any) { r.failed = true }

func (r *failureRecorder) FailNow() {
	r.failed = true
	runtime.Goexit()
}
