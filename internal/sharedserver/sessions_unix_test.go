//go:build unix

package sharedserver

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dialAcceptorTestSocket(t *testing.T, socketPath string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, reader := dialRawAcceptorTestSocket(t, socketPath)
	sendTestHello(t, conn)
	return conn, reader
}

func dialRawAcceptorTestSocket(t *testing.T, socketPath string) (net.Conn, *bufio.Reader) {
	t.Helper()
	deadline := time.Now().Add(serveTestDeadline)
	for {
		conn, err := net.Dial("unix", socketPath)
		if err == nil {
			require.NoError(t, conn.SetDeadline(time.Now().Add(serveTestDeadline)))
			t.Cleanup(func() { _ = conn.Close() })
			return conn, bufio.NewReader(conn)
		}
		if time.Now().After(deadline) {
			t.Fatalf("socket %s never accepted a connection: %v", socketPath, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSessionAcceptor_AWakeLosingToAnAttachKeepsAccepting(t *testing.T) {
	listener, socketPath := bindTestEndpoint(t)
	ep, epErr := endpoint.OpenEndpoint(filepath.Dir(socketPath))
	require.NoError(t, epErr)
	ctx, cancel := context.WithCancel(context.Background())
	acceptor := newSessionAcceptor(ctx, slog.New(slog.DiscardHandler), listener, ep, testIdentity, time.Hour)
	acceptor.start()
	done := make(chan error, 1)
	go func() {
		done <- acceptor.serve(mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil), nil, "")
	}()
	_, first := dialAcceptorTestSocket(t, socketPath)
	_, err := first.ReadBytes('\n')
	require.NoError(t, err)

	acceptor.wake.wake()

	_, second := dialAcceptorTestSocket(t, socketPath)
	_, err = second.ReadBytes('\n')
	require.NoError(t, err, "a wake without an expired linger must not stop accepting")
	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(serveTestDeadline):
		t.Fatal("serve did not return after cancellation")
	}
}

func TestRun_BuildFailureDropsAConnectionWaitingForTheReadyLine(t *testing.T) {
	dir := shortTempDir(t)
	socketPath := filepath.Join(dir, testIdentity+".sock")
	errBuild := errors.New("build failed")
	dialed := make(chan struct{})
	build := func(context.Context, *slog.Logger) (*mcp.Server, func(), error) {
		<-dialed
		return nil, nil, errBuild
	}
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), Config{Identity: testIdentity, CurrentIdentity: currentIsTestIdentity, EndpointDir: dir, Build: build, Linger: time.Hour})
	}()

	conn, _ := dialAcceptorTestSocket(t, socketPath)
	close(dialed)

	select {
	case err := <-done:
		require.ErrorIs(t, err, errBuild)
	case <-time.After(serveTestDeadline):
		t.Fatal("Run did not return after the build failed")
	}
	received, err := io.ReadAll(conn)
	if err != nil {
		assert.ErrorIs(t, err, syscall.ECONNRESET, "a connection still in the backlog is reset")
	}
	assert.Empty(t, received, "nothing may be sent before a failed build")
	_, err = os.Lstat(socketPath)
	assert.ErrorIs(t, err, fs.ErrNotExist, "a failed build removes the socket before the lock is released")
	assertLockReleased(t, dir)
}

func TestRun_AConnectionAcceptedDuringTheBuildRevalidatesAfterItBeforeTheReadyLine(t *testing.T) {
	dir := shortTempDir(t)
	socketPath := filepath.Join(dir, testIdentity+".sock")
	release := make(chan struct{})
	var buildReturned atomic.Bool
	build := func(context.Context, *slog.Logger) (*mcp.Server, func(), error) {
		<-release
		buildReturned.Store(true)
		return mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil), nil, nil
	}
	revalidatedAfterBuild := make(chan bool, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{
			Identity: testIdentity, CurrentIdentity: currentIsTestIdentity, EndpointDir: dir, Build: build, Linger: time.Hour,
			Revalidate: func(context.Context) { revalidatedAfterBuild <- buildReturned.Load() },
		})
	}()

	conn, reader := dialAcceptorTestSocket(t, socketPath)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(200*time.Millisecond)))
	_, err := reader.ReadByte()
	require.ErrorIs(t, err, os.ErrDeadlineExceeded, "nothing may be sent before the build finishes")
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(serveTestDeadline)))
	close(release)

	line, err := reader.ReadBytes('\n')
	require.NoError(t, err)
	ready, err := DecodeReadyLine(line)
	require.NoError(t, err, "the first line after the build must be the ready line")
	assert.NotEmpty(t, ready.Session)
	select {
	case afterBuild := <-revalidatedAfterBuild:
		assert.True(t, afterBuild, "revalidation must run only after the build returned")
	default:
		t.Fatal("the ready line was sent without revalidating first")
	}
	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(serveTestDeadline):
		t.Fatal("Run did not stop")
	}
}
