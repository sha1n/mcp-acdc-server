//go:build unix

package sharedserver

import (
	"cmp"
	"context"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// statusWriteTimeout bounds how long a status reply may wait for a requester
// that does not read it.
const statusWriteTimeout = 5 * time.Second

// uiMaxResultsSetting is the reported setting that holds the max results the
// running Web UI was started with.
const uiMaxResultsSetting = "ui.max_results"

// answerStatus writes one status line and closes the connection. It never
// touches the linger and never waits for the build, and it logs below Info,
// so a shared server that is probed again and again still lingers out and
// keeps a quiet log.
func (a *sessionAcceptor) answerStatus(conn *net.UnixConn) {
	defer func() { _ = conn.Close() }()
	stopOnCancel := context.AfterFunc(a.sessionCtx, func() { _ = conn.Close() })
	defer stopOnCancel()

	status, ok := a.currentStatus()
	if !ok {
		return
	}
	line, err := EncodeStatusLine(status)
	if err != nil {
		a.logger.Debug("Failed to answer status request", "error", err)
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(statusWriteTimeout))
	if _, err := conn.Write(line); err != nil {
		a.logger.Debug("Failed to send status reply", "error", err)
	}
}

// currentStatus reports false after a failed build, when there is nothing
// to report. The built server and the log path are read only once built is
// closed, which is what orders those reads after the writes of serve.
func (a *sessionAcceptor) currentStatus() (StatusLine, bool) {
	state, logPath := StatusBuilding, ""
	select {
	case <-a.built:
		if a.server == nil {
			return StatusLine{}, false
		}
		state, logPath = StatusReady, a.logPath
	default:
	}

	settings := maps.Clone(a.status.Settings)
	if settings == nil {
		settings = map[string]any{}
	}
	uiURL, uiMaxResults := a.ui.running()
	if uiURL != "" {
		settings[uiMaxResultsSetting] = uiMaxResults
	}
	startedAt := a.startedAt
	viewersLive := a.linger.viewersLive()
	return StatusLine{
		Identity:    a.identity,
		State:       state,
		Version:     a.status.Version,
		StartedAt:   &startedAt,
		ViewersLive: &viewersLive,
		UIURL:       uiURL,
		LogPath:     logPath,
		Settings:    settings,
		Clients:     a.clients.list(),
	}, true
}

// attachedClient is one attached session as a status line lists it.
type attachedClient struct {
	sessionID  string
	proxyPID   int
	attachedAt time.Time
	// session is nil until the MCP session is connected.
	session *mcp.ServerSession
}

// clientRegistry holds the attached sessions that have received their ready
// line. Entries are keyed by pointer, not by session id, so two sessions
// that were minted the same id cannot remove each other.
type clientRegistry struct {
	mu      sync.Mutex
	clients map[*attachedClient]struct{}
}

func newClientRegistry() *clientRegistry {
	return &clientRegistry{clients: make(map[*attachedClient]struct{})}
}

func (r *clientRegistry) add(sessionID string, proxyPID int) *attachedClient {
	client := &attachedClient{sessionID: sessionID, proxyPID: proxyPID, attachedAt: time.Now().UTC()}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clients[client] = struct{}{}
	return client
}

func (r *clientRegistry) connected(client *attachedClient, session *mcp.ServerSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	client.session = session
}

func (r *clientRegistry) remove(client *attachedClient) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.clients, client)
}

// list returns the attached sessions sorted by attach time, then session id.
// The MCP host is read now, since it is known only once the host initializes.
// The result is never nil.
func (r *clientRegistry) list() []StatusClient {
	r.mu.Lock()
	defer r.mu.Unlock()
	clients := make([]StatusClient, 0, len(r.clients))
	for client := range r.clients {
		attachedAt := client.attachedAt
		listed := StatusClient{SessionID: client.sessionID, ProxyPID: client.proxyPID, AttachedAt: &attachedAt}
		if host := hostOf(client.session); host != nil {
			listed.HostName, listed.HostVersion = host.Name, host.Version
		}
		clients = append(clients, listed)
	}
	slices.SortFunc(clients, func(a, b StatusClient) int {
		return cmp.Or(a.AttachedAt.Compare(*b.AttachedAt), cmp.Compare(a.SessionID, b.SessionID))
	})
	return clients
}

// hostOf returns what the MCP host of session said about itself in its
// initialize request, or nil before that request.
func hostOf(session *mcp.ServerSession) *mcp.Implementation {
	if session == nil {
		return nil
	}
	params := session.InitializeParams()
	if params == nil {
		return nil
	}
	return params.ClientInfo
}
