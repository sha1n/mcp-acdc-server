//go:build unix

package sharedserver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/endpoint"
)

const (
	// maxConcurrentProbes bounds the sockets probed at once, and so the
	// descriptors a probe of a crowded endpoint directory holds.
	maxConcurrentProbes = 16
	probeDialTimeout    = time.Second
	// probeStatusTimeout bounds the status hello and its reply together.
	probeStatusTimeout = 2 * time.Second
	// maxBrowseReplyLength bounds the bytes read while looking for the end
	// of a browse reply.
	maxBrowseReplyLength = 1 << 20
)

// ProbeServers asks every socket of the endpoint directory dir for its status
// and returns one Probe per socket, sorted by identity. A socket that
// vanishes between the directory scan and its dial is left out.
//
// A missing dir is an empty result and no error. A dir that fails the checks
// of endpoint.OpenExistingEndpoint, or cannot be read, is an error. When ctx
// ends first the result is ctx's error.
//
// It only reads the directory and dials sockets: it never creates dir, and
// never opens, locks, creates or deletes a file in it, so it cannot take the
// lock of a starting shared server or leave a trace of one. A probed server
// does not count the probe as a session and still lingers out.
func ProbeServers(ctx context.Context, dir string) ([]Probe, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ep, identities, err := scanSockets(dir)
	if err != nil {
		return nil, err
	}

	found := make([]*Probe, len(identities))
	slots := make(chan struct{}, maxConcurrentProbes)
	var probing sync.WaitGroup
	for i, identity := range identities {
		probing.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			found[i] = probeSocket(ctx, ep, identity)
		})
	}
	probing.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	probes := make([]Probe, 0, len(found))
	for _, probe := range found {
		if probe != nil {
			probes = append(probes, *probe)
		}
	}
	return probes, nil
}

// scanSockets returns the verified endpoint directory and the identities
// that have a socket in it. A missing directory has none.
func scanSockets(dir string) (endpoint.Endpoint, []string, error) {
	ep, err := endpoint.OpenExistingEndpoint(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return endpoint.Endpoint{}, nil, nil
	}
	if err != nil {
		return endpoint.Endpoint{}, nil, err
	}
	identities, err := ep.SocketIdentities()
	if err != nil {
		return endpoint.Endpoint{}, nil, err
	}
	return ep, identities, nil
}

// probeSocket returns nil for a socket that is gone.
func probeSocket(ctx context.Context, ep endpoint.Endpoint, identity string) *Probe {
	conn, err := dialSocket(ctx, ep, identity)
	switch {
	case errors.Is(err, syscall.ENOENT):
		return nil
	case errors.Is(err, syscall.ECONNREFUSED):
		return &Probe{Identity: identity, State: ProbeStale}
	case err != nil:
		return &Probe{Identity: identity, State: ProbeUnreachable}
	}
	defer func() { _ = conn.Close() }()

	// Read before anything is written: a shared server older than the status
	// hello closes as soon as it has refused it, and macOS no longer reports
	// the PID of a peer that has closed.
	pid, _ := peerPID(conn)
	probe := &Probe{Identity: identity, State: ProbeNoStatus, PID: pid}
	status, err := requestStatusLine(ctx, conn)
	if err != nil || status.Identity != identity {
		probe.ProcessStartedAt, probe.ProcessContentDir = processInfo(pid)
		return probe
	}
	probe.State = status.State
	probe.Status = &status
	return probe
}

func dialSocket(ctx context.Context, ep endpoint.Endpoint, identity string) (*net.UnixConn, error) {
	socketPath, err := ep.SocketPath(identity)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: probeDialTimeout}
	conn, err := dialer.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, err
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("unexpected connection type %T for a Unix socket", conn)
	}
	return unixConn, nil
}

func requestStatusLine(ctx context.Context, conn *net.UnixConn) (StatusLine, error) {
	hello, err := EncodeHelloLine(HelloStatus)
	if err != nil {
		return StatusLine{}, err
	}
	// The deadline is set before the cancellation interrupt is installed, so
	// it can never replace the immediate deadline the interrupt sets.
	_ = conn.SetDeadline(time.Now().Add(probeStatusTimeout))
	stopOnCancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stopOnCancel()
	if _, err := conn.Write(hello); err != nil {
		return StatusLine{}, fmt.Errorf("failed to send hello line: %w", err)
	}
	return ReadStatusLine(conn)
}

// noServerWithPIDError names the PID that no shared server has.
type noServerWithPIDError struct {
	pid int
}

func (e *noServerWithPIDError) Error() string {
	return fmt.Sprintf("no running shared server of this user has PID %d", e.pid)
}

func (e *noServerWithPIDError) Unwrap() error {
	return ErrNoServerWithPID
}

// BrowseByPID asks the running shared server whose process ID is pid for the
// URL of its Web UI. That server starts its Web UI with uiMaxResults if it is
// not running yet; a Web UI that is already running keeps the max results it
// was started with. Nothing else is started: with no such server the error
// wraps ErrNoServerWithPID.
//
// The server is found by the peer PID the kernel reports for each socket of
// the endpoint directory dir, so it works against a server of any version
// that knows the browse hello, and a server with another PID receives no
// byte. A platform without a peer PID lookup therefore finds no server.
//
// The reply is returned as sessionproxy.Browse returns it: on a failure the
// server reports, the decoded line together with the error. The wait for the
// reply has no time limit of its own, since a shared server answers only once
// its catalog is built; ctx ends it. A pid below 1 is an error.
func BrowseByPID(ctx context.Context, dir string, pid, uiMaxResults int) (ReadyLine, error) {
	if pid < 1 {
		return ReadyLine{}, fmt.Errorf("invalid shared server PID %d: must be at least 1", pid)
	}
	hello, err := EncodeBrowseHelloLine(uiMaxResults)
	if err != nil {
		return ReadyLine{}, err
	}
	ep, identities, err := scanSockets(dir)
	if err != nil {
		return ReadyLine{}, err
	}
	conn, err := dialServerWithPID(ctx, ep, identities, pid)
	if err != nil {
		return ReadyLine{}, err
	}
	defer func() { _ = conn.Close() }()
	return requestBrowse(ctx, conn, hello)
}

// dialServerWithPID returns a connection on which nothing was written yet.
// The caller sends its hello on that connection, the one the PID was read
// from: a second dial could reach a successor that rebound the socket.
func dialServerWithPID(ctx context.Context, ep endpoint.Endpoint, identities []string, pid int) (*net.UnixConn, error) {
	for _, identity := range identities {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := dialSocket(ctx, ep, identity)
		if err != nil {
			continue
		}
		if peer, ok := peerPID(conn); ok && peer == pid {
			return conn, nil
		}
		_ = conn.Close()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, &noServerWithPIDError{pid: pid}
}

func requestBrowse(ctx context.Context, conn *net.UnixConn, hello []byte) (ReadyLine, error) {
	stopOnCancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stopOnCancel()
	line, err := exchangeBrowse(conn, hello)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ReadyLine{}, ctxErr
	}
	if err != nil {
		return ReadyLine{}, err
	}
	return DecodeBrowseReadyLine(line)
}

func exchangeBrowse(conn *net.UnixConn, hello []byte) ([]byte, error) {
	if _, err := conn.Write(hello); err != nil {
		return nil, fmt.Errorf("failed to send hello line: %w", err)
	}
	limited := &io.LimitedReader{R: conn, N: maxBrowseReplyLength}
	line, err := bufio.NewReader(limited).ReadBytes('\n')
	if err == nil {
		return line, nil
	}
	if limited.N <= 0 {
		return nil, errors.New("failed to read the Web UI reply: line too long")
	}
	return nil, fmt.Errorf("the shared server closed the connection without returning the Web UI URL: %w", err)
}
