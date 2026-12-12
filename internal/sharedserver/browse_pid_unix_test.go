//go:build unix

package sharedserver

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every server of these tests runs in the test process, so its PID is that of
// the test and any other PID matches none of them.
func skipWithoutPeerPID(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skipf("no peer PID lookup on %s", runtime.GOOS)
	}
}

func someOtherPID() int {
	return os.Getppid()
}

type browseByPIDResult struct {
	ready ReadyLine
	err   error
}

func startBrowseByPID(ctx context.Context, dir string, pid, uiMaxResults int) <-chan browseByPIDResult {
	returned := make(chan browseByPIDResult, 1)
	go func() {
		ready, err := BrowseByPID(ctx, dir, pid, uiMaxResults)
		returned <- browseByPIDResult{ready, err}
	}()
	return returned
}

func awaitBrowseByPID(t *testing.T, returned <-chan browseByPIDResult) browseByPIDResult {
	t.Helper()
	select {
	case got := <-returned:
		return got
	case <-time.After(2 * serveTestDeadline):
		t.Fatal("BrowseByPID did not return")
		return browseByPIDResult{}
	}
}

func browseByPID(t *testing.T, dir string, pid, uiMaxResults int) (ReadyLine, error) {
	t.Helper()
	got := awaitBrowseByPID(t, startBrowseByPID(context.Background(), dir, pid, uiMaxResults))
	return got.ready, got.err
}

// answerBrowseOnly behaves as a shared server older than the status hello: it
// refuses every hello but a browse one, which it answers with reply.
func answerBrowseOnly(reply string) func(*fakeServer, *net.UnixConn) {
	return func(f *fakeServer, conn *net.UnixConn) {
		line, ok := readFakeHello(f, conn)
		if !ok {
			return
		}
		if hello, err := DecodeHelloLine(line); err != nil || hello.Kind != HelloBrowse {
			return
		}
		_, _ = io.WriteString(conn, reply)
	}
}

func browseReadyLineFor(t *testing.T, uiURL, logPath string) string {
	t.Helper()
	line, err := EncodeBrowseReadyLine(uiURL, logPath)
	require.NoError(t, err)
	return string(line)
}

func TestBrowseByPID_ReturnsTheWebUIURLOfTheServerWithThatPID(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	s := startReadyStatusTestServer(t, dir, testIdentity, nil)
	_, _, sessionReady := s.attachSession(t)
	before := snapshotDir(t, dir)

	ready, err := browseByPID(t, dir, os.Getpid(), 7)

	require.NoError(t, err)
	assert.True(t, ready.Ready)
	assert.Equal(t, "/ui/ 7", getBody(t, ready.UIURL), "the Web UI is started with the requested max results")
	assert.Equal(t, sessionReady.Log, ready.Log)
	assert.Equal(t, []int{7}, s.ui.builtWith())
	assert.Equal(t, before, snapshotDir(t, dir), "nothing may be created, locked anew or deleted")
	status, _ := requestStatus(t, s.socketPath)
	assert.Equal(t, ready.UIURL, status.UIURL)
}

func TestBrowseByPID_ReturnsTheURLOfAWebUIThatIsAlreadyRunning(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	s := startReadyStatusTestServer(t, dir, testIdentity, nil)
	line, _ := browse(t, s.socketPath, 7)
	first, err := DecodeBrowseReadyLine(line)
	require.NoError(t, err)

	ready, err := browseByPID(t, dir, os.Getpid(), 99)

	require.NoError(t, err)
	assert.Equal(t, first.UIURL, ready.UIURL)
	assert.Equal(t, []int{7}, s.ui.builtWith())
}

func TestBrowseByPID_WaitsForAServerThatIsStillBuilding(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	s := startStatusTestServer(t, dir, testIdentity, nil)
	requestStatus(t, s.socketPath)
	returned := startBrowseByPID(context.Background(), dir, os.Getpid(), 7)

	select {
	case got := <-returned:
		t.Fatalf("BrowseByPID must wait for the build, got %+v, %v", got.ready, got.err)
	case <-time.After(200 * time.Millisecond):
	}
	s.releaseBuild()

	got := awaitBrowseByPID(t, returned)
	require.NoError(t, got.err)
	assert.Equal(t, "/ui/ 7", getBody(t, got.ready.UIURL))
}

func TestBrowseByPID_SkipsStaleSockets(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	leaveStaleSocket(t, dir, probeIdentity(1))
	startReadyStatusTestServer(t, dir, probeIdentity(2), nil)
	leaveStaleSocket(t, dir, probeIdentity(3))

	ready, err := browseByPID(t, dir, os.Getpid(), 7)

	require.NoError(t, err)
	assert.Equal(t, "/ui/ 7", getBody(t, ready.UIURL))
}

// The match is by peer PID alone, so a server that predates the status hello
// can still be browsed.
func TestBrowseByPID_WorksAgainstAServerThatRefusesTheStatusHello(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	fake := startFakeServer(t, dir, testIdentity, answerBrowseOnly(browseReadyLineFor(t, "http://127.0.0.1:4321/ui/", "/var/log/x.log")))

	ready, err := browseByPID(t, dir, os.Getpid(), 25)

	require.NoError(t, err)
	assert.Equal(t, ReadyLine{Ready: true, Log: "/var/log/x.log", UIURL: "http://127.0.0.1:4321/ui/"}, ready)
	fake.stop()
	assert.Contains(t, fake.recorded(), []byte(`{"hello":"browse","ui_max_results":25}`+"\n"))
}

// A connection that is opened only to read the peer PID is unusable for a
// server that closes after a refused hello, so the browse hello must be the
// first thing the matching connection carries.
func TestBrowseByPID_SendsTheBrowseHelloOnTheConnectionItReadThePIDFrom(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	fake := startFakeServer(t, dir, testIdentity, answerBrowseOnly(browseReadyLineFor(t, "http://127.0.0.1:4321/ui/", "")))

	_, err := browseByPID(t, dir, os.Getpid(), 25)

	require.NoError(t, err)
	fake.stop()
	assert.Equal(t, [][]byte{[]byte(`{"hello":"browse","ui_max_results":25}` + "\n")}, fake.recorded(), "one connection, carrying the browse hello first")
	assert.Equal(t, 1, fake.accepted())
}

func TestBrowseByPID_ReturnsAReportedFailureWithItsLine(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	reply, err := EncodeBrowseErrorLine("failed to start the web UI: boom", "/var/log/x.log")
	require.NoError(t, err)
	startFakeServer(t, dir, testIdentity, answerBrowseOnly(string(reply)))

	ready, err := browseByPID(t, dir, os.Getpid(), 7)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to start the web UI: boom")
	assert.NotErrorIs(t, err, ErrNoServerWithPID)
	assert.Equal(t, "/var/log/x.log", ready.Log, "the line is returned so the caller can point at the log")
	assert.Empty(t, ready.UIURL)
}

func TestBrowseByPID_NoServerWithThePIDIsErrNoServerWithPID(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, dir string)
	}{
		{name: "empty directory", prepare: func(*testing.T, string) {}},
		{name: "only a stale socket", prepare: func(t *testing.T, dir string) { leaveStaleSocket(t, dir, testIdentity) }},
		{name: "a server with another PID", prepare: func(t *testing.T, dir string) {
			skipWithoutPeerPID(t)
			startReadyStatusTestServer(t, dir, testIdentity, nil)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newProbeTestDir(t)
			tt.prepare(t, dir)
			pid := someOtherPID()
			before := snapshotDir(t, dir)

			ready, err := browseByPID(t, dir, pid, 7)

			require.ErrorIs(t, err, ErrNoServerWithPID)
			assert.EqualError(t, err, fmt.Sprintf("no running shared server of this user has PID %d", pid))
			assert.Equal(t, ReadyLine{}, ready)
			assert.Equal(t, before, snapshotDir(t, dir), "no server may be started and nothing created")
		})
	}
}

func TestBrowseByPID_DoesNotStartTheWebUIOfAServerWithAnotherPID(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	s := startReadyStatusTestServer(t, dir, testIdentity, nil)

	_, err := browseByPID(t, dir, someOtherPID(), 7)

	require.ErrorIs(t, err, ErrNoServerWithPID)
	assert.Empty(t, s.ui.builtWith())
	status, _ := requestStatus(t, s.socketPath)
	assert.Empty(t, status.UIURL)
}

func TestBrowseByPID_AServerWithAnotherPIDReceivesNoByte(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	fake := startFakeServer(t, dir, testIdentity, func(f *fakeServer, conn *net.UnixConn) {
		_ = conn.SetReadDeadline(time.Now().Add(serveTestDeadline))
		sent, _ := io.ReadAll(conn)
		f.record(sent)
	})

	_, err := browseByPID(t, dir, someOtherPID(), 7)

	require.ErrorIs(t, err, ErrNoServerWithPID)
	require.Eventually(t, func() bool { return len(fake.recorded()) >= 1 }, serveTestDeadline, 5*time.Millisecond,
		"the server must be dialed, for its PID, and the connection closed")
	fake.stop()
	for _, sent := range fake.recorded() {
		assert.Empty(t, sent, "a server that does not match must not be written to")
	}
}

func TestBrowseByPID_RejectsAPIDBelowOne(t *testing.T) {
	for _, pid := range []int{0, -1, -4242} {
		t.Run(fmt.Sprint(pid), func(t *testing.T) {
			dir := newProbeTestDir(t)
			fake := startFakeServer(t, dir, testIdentity, func(f *fakeServer, conn *net.UnixConn) {
				_ = conn.SetReadDeadline(time.Now().Add(serveTestDeadline))
				sent, _ := io.ReadAll(conn)
				f.record(sent)
			})

			ready, err := browseByPID(t, dir, pid, 7)

			require.Error(t, err)
			assert.Equal(t, ReadyLine{}, ready)
			fake.stop()
			for _, sent := range fake.recorded() {
				assert.Empty(t, sent, "an invalid PID must not reach a server")
			}
		})
	}
}

// A server answers a browse only once its catalog is built, which may take
// longer than any status probe waits; the reply has no deadline of its own.
func TestBrowseByPID_WaitsForAReplyLongerThanAStatusProbeWould(t *testing.T) {
	skipWithoutPeerPID(t)
	const replyDelay = 2500 * time.Millisecond
	dir := newProbeTestDir(t)
	startFakeServer(t, dir, testIdentity, func(f *fakeServer, conn *net.UnixConn) {
		line, ok := readFakeHello(f, conn)
		if !ok {
			return
		}
		if hello, err := DecodeHelloLine(line); err != nil || hello.Kind != HelloBrowse {
			return
		}
		select {
		case <-time.After(replyDelay):
		case <-f.stopped:
			return
		}
		reply, err := EncodeBrowseReadyLine("http://127.0.0.1:4321/ui/", "")
		if err == nil {
			_, _ = conn.Write(reply)
		}
	})
	started := time.Now()

	ready, err := browseByPID(t, dir, os.Getpid(), 7)

	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:4321/ui/", ready.UIURL)
	assert.GreaterOrEqual(t, time.Since(started), replyDelay)
}

func TestBrowseByPID_ACancelledContextEndsTheWaitForAReply(t *testing.T) {
	skipWithoutPeerPID(t)
	dir := newProbeTestDir(t)
	gotBrowse := make(chan struct{}, 1)
	startFakeServer(t, dir, testIdentity, func(f *fakeServer, conn *net.UnixConn) {
		line, ok := readFakeHello(f, conn)
		if !ok {
			return
		}
		if hello, err := DecodeHelloLine(line); err != nil || hello.Kind != HelloBrowse {
			return
		}
		select {
		case gotBrowse <- struct{}{}:
		default:
		}
		<-f.stopped
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	returned := startBrowseByPID(ctx, dir, os.Getpid(), 7)
	select {
	case <-gotBrowse:
	case got := <-returned:
		t.Fatalf("BrowseByPID returned before its browse hello was received: %+v, %v", got.ready, got.err)
	case <-time.After(serveTestDeadline):
		t.Fatal("the browse hello never arrived")
	}
	select {
	case got := <-returned:
		t.Fatalf("BrowseByPID must wait for the reply, got %+v, %v", got.ready, got.err)
	case <-time.After(200 * time.Millisecond):
	}

	cancel()

	select {
	case got := <-returned:
		require.ErrorIs(t, got.err, context.Canceled)
		assert.NotErrorIs(t, got.err, ErrNoServerWithPID)
	case <-time.After(serveTestDeadline):
		t.Fatal("BrowseByPID did not return after its context was cancelled")
	}
}
