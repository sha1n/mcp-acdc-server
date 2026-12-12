// Package serverlist turns the probes of the shared servers of one user into
// the result the list command prints, and renders that result as JSON or as
// a table. It does no I/O besides writing to the writer it is given and
// never reads the clock.
package serverlist

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
)

// Sections an Unavailable entry names.
const (
	SectionClients  = "clients"
	SectionSettings = "settings"
)

// Reasons a section of a server could not be obtained.
const (
	// ReasonNoStatus is a server that accepted the connection but gave no
	// valid status line.
	ReasonNoStatus = "no_status"
	// ReasonStale is a socket nobody listens on.
	ReasonStale = "stale"
	// ReasonUnreachable is a socket that could not be dialed.
	ReasonUnreachable = "unreachable"
	// ReasonNotReported is a server whose status line omits the section.
	ReasonNotReported = "not_reported"
)

// contentDirSetting is the reported setting a server's content directory is
// read from.
const contentDirSetting = "content_dir"

// Selection names the sections a result holds.
type Selection struct {
	Servers  bool
	Clients  bool
	Settings bool
}

// Normalize returns the selection a result is built with: servers and
// clients when none is set, otherwise exactly those set.
func (s Selection) Normalize() Selection {
	if !s.Servers && !s.Clients && !s.Settings {
		return Selection{Servers: true, Clients: true}
	}
	return s
}

// Result is what a list shows. An unselected section is nil; a selected one
// is non-nil even when empty, and Unavailable is never nil. Every section is
// in its final order, and times are in UTC.
type Result struct {
	// Selection is the normalized selection the result was built with.
	Selection   Selection
	Servers     []Server
	Clients     []Client
	Settings    []ServerSettings
	Unavailable []Unavailable
}

// Server is one socket of the endpoint directory. A field the server did not
// report holds its zero value.
type Server struct {
	ID string
	// PID is the process ID the kernel reports for the socket, 0 when
	// unknown.
	PID       int
	State     string
	Version   string
	StartedAt *time.Time
	// ClientCount is nil when the server did not report its clients, which
	// is not the same as reporting none.
	ClientCount *int
	ViewersLive *bool
	// UIURL is empty when no Web UI is running or the server did not say.
	UIURL   string
	LogPath string
	// ContentDir is the reported content_dir setting when it is a string.
	ContentDir string
}

// Client is one attached session of a server.
type Client struct {
	ServerID  string
	ServerPID int
	SessionID string
	// ProxyPID is the process ID of the session proxy, 0 when unknown.
	ProxyPID int
	// HostName and HostVersion describe the MCP host; they are empty until
	// it has initialized.
	HostName    string
	HostVersion string
	AttachedAt  *time.Time
}

// ServerSettings are the settings one server reported. Values is never nil.
type ServerSettings struct {
	ServerID string
	PID      int
	Values   map[string]any
}

// Unavailable is a selected section that could not be obtained from a
// server.
type Unavailable struct {
	ServerID string
	PID      int
	// Section is SectionClients or SectionSettings.
	Section string
	// Reason is one of the Reason constants.
	Reason string
}

// Build returns the result for probes with sel normalized and applied. The
// result does not depend on the order of probes: servers are ordered by
// content directory (unknown last) then identity, and every other section
// follows the server order whether or not the servers are selected; the
// clients of a server are ordered by attach time (unknown last) then session
// ID. An Unavailable entry exists only for a selected clients or settings
// section.
func Build(probes []sharedserver.Probe, sel Selection) Result {
	sel = sel.Normalize()
	result := Result{Selection: sel, Unavailable: []Unavailable{}}
	if sel.Servers {
		result.Servers = []Server{}
	}
	if sel.Clients {
		result.Clients = []Client{}
	}
	if sel.Settings {
		result.Settings = []ServerSettings{}
	}
	for _, probe := range ordered(probes) {
		if sel.Servers {
			result.Servers = append(result.Servers, probe.server)
		}
		if sel.Clients {
			result.addClients(probe)
		}
		if sel.Settings {
			result.addSettings(probe)
		}
	}
	return result
}

// orderedProbe is a probe with the server record it gives.
type orderedProbe struct {
	sharedserver.Probe
	server Server
}

func ordered(probes []sharedserver.Probe) []orderedProbe {
	servers := make([]orderedProbe, 0, len(probes))
	for _, probe := range probes {
		servers = append(servers, orderedProbe{Probe: probe, server: serverOf(probe)})
	}
	slices.SortStableFunc(servers, func(a, b orderedProbe) int {
		return cmp.Or(
			unknownLast(a.server.ContentDir == "", b.server.ContentDir == ""),
			cmp.Compare(a.server.ContentDir, b.server.ContentDir),
			cmp.Compare(a.server.ID, b.server.ID),
		)
	})
	return servers
}

// unknownLast orders a known value before an unknown one.
func unknownLast(aUnknown, bUnknown bool) int {
	switch {
	case aUnknown == bUnknown:
		return 0
	case aUnknown:
		return 1
	default:
		return -1
	}
}

func serverOf(probe sharedserver.Probe) Server {
	server := Server{ID: probe.Identity, PID: probe.PID, State: probe.State}
	status := probe.Status
	if status == nil {
		if !probe.ProcessStartedAt.IsZero() {
			server.StartedAt = utc(&probe.ProcessStartedAt)
		}
		server.ContentDir = probe.ProcessContentDir
		return server
	}
	server.Version = status.Version
	server.StartedAt = utc(status.StartedAt)
	if status.Clients != nil {
		count := len(status.Clients)
		server.ClientCount = &count
	}
	if status.ViewersLive != nil {
		live := *status.ViewersLive
		server.ViewersLive = &live
	}
	server.UIURL = status.UIURL
	server.LogPath = status.LogPath
	server.ContentDir, _ = status.Settings[contentDirSetting].(string)
	return server
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	converted := t.UTC()
	return &converted
}

func (r *Result) addClients(probe orderedProbe) {
	if reason := unavailableReason(probe.Probe, probe.Status != nil && probe.Status.Clients != nil); reason != "" {
		r.Unavailable = append(r.Unavailable, Unavailable{ServerID: probe.Identity, PID: probe.PID, Section: SectionClients, Reason: reason})
		return
	}
	clients := make([]Client, 0, len(probe.Status.Clients))
	for _, client := range probe.Status.Clients {
		clients = append(clients, Client{
			ServerID:    probe.Identity,
			ServerPID:   probe.PID,
			SessionID:   client.SessionID,
			ProxyPID:    client.ProxyPID,
			HostName:    client.HostName,
			HostVersion: client.HostVersion,
			AttachedAt:  utc(client.AttachedAt),
		})
	}
	slices.SortStableFunc(clients, func(a, b Client) int {
		return cmp.Or(
			unknownLast(a.AttachedAt == nil, b.AttachedAt == nil),
			compareTimes(a.AttachedAt, b.AttachedAt),
			cmp.Compare(a.SessionID, b.SessionID),
		)
	})
	r.Clients = append(r.Clients, clients...)
}

func compareTimes(a, b *time.Time) int {
	if a == nil || b == nil {
		return 0
	}
	return a.Compare(*b)
}

func (r *Result) addSettings(probe orderedProbe) {
	if reason := unavailableReason(probe.Probe, probe.Status != nil && probe.Status.Settings != nil); reason != "" {
		r.Unavailable = append(r.Unavailable, Unavailable{ServerID: probe.Identity, PID: probe.PID, Section: SectionSettings, Reason: reason})
		return
	}
	r.Settings = append(r.Settings, ServerSettings{ServerID: probe.Identity, PID: probe.PID, Values: maps.Clone(probe.Status.Settings)})
}

// unavailableReason returns why a section of probe cannot be listed, or ""
// when the server reported it.
func unavailableReason(probe sharedserver.Probe, reported bool) string {
	switch {
	case reported:
		return ""
	case probe.Status != nil:
		return ReasonNotReported
	case probe.State == sharedserver.ProbeStale:
		return ReasonStale
	case probe.State == sharedserver.ProbeUnreachable:
		return ReasonUnreachable
	default:
		return ReasonNoStatus
	}
}
