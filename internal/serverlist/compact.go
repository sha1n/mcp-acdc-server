package serverlist

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
)

const (
	// unknownContentDir heads the group of servers whose content directory
	// is not known.
	unknownContentDir = "(content dir unknown)"
	// groupIndent sets the header and rows of the compact SERVERS block off
	// from the group headings between them.
	groupIndent = "  "
	ellipsis    = "…"
)

var (
	compactServersHeader = []string{"PID", "STATE", "CLIENTS", "STARTED", "VERSION", "WEB UI", "ID"}
	webUIHeader          = []string{"PID", "ID", "URL"}
)

// compactSections returns the blocks of the compact form of r, the stale
// summary last.
func compactSections(r Result, spell spelling) []string {
	var sections []string
	if r.Selection.Servers {
		servers := slices.DeleteFunc(slices.Clone(r.Servers), isStaleServer)
		sections = append(sections, groupedServersBlock(servers, spell).String())
		if web := webUIBlock(servers, spell); len(web.rows) > 0 {
			sections = append(sections, web.String())
		}
	}
	if r.Selection.Clients {
		sections = append(sections, clientsBlock(r.Clients, spell).String())
	}
	if r.Selection.Settings {
		sections = append(sections, settingsBlock(r.Settings, spell).String())
	}
	unavailable := slices.DeleteFunc(slices.Clone(r.Unavailable), isStaleUnavailable)
	if len(unavailable) > 0 {
		sections = append(sections, unavailableBlock(unavailable, spell).String())
	}
	if n := staleSockets(r); n > 0 {
		sections = append(sections, staleSummary(n))
	}
	return sections
}

func isStaleServer(s Server) bool { return s.State == sharedserver.ProbeStale }

func isStaleUnavailable(u Unavailable) bool { return u.Reason == ReasonStale }

// staleSockets counts the distinct identities of the stale servers and stale
// unavailable entries of r.
func staleSockets(r Result) int {
	stale := map[string]bool{}
	for _, s := range r.Servers {
		if isStaleServer(s) {
			stale[s.ID] = true
		}
	}
	for _, u := range r.Unavailable {
		if isStaleUnavailable(u) {
			stale[u.ServerID] = true
		}
	}
	return len(stale)
}

func staleSummary(n int) string {
	if n == 1 {
		return "1 stale socket is not shown; --no-trunc lists it.\n"
	}
	return fmt.Sprintf("%d stale sockets are not shown; --no-trunc lists them.\n", n)
}

// groupedServersBlock returns the compact SERVERS block: one heading per run
// of consecutive servers with the same content directory, then their rows.
func groupedServersBlock(servers []Server, spell spelling) block {
	b := block{title: "SERVERS", header: compactServersHeader, indent: groupIndent}
	for i, s := range servers {
		heading := ""
		if i == 0 || s.ContentDir != servers[i-1].ContentDir {
			heading = spell.heading(s.ContentDir)
		}
		b.headings = append(b.headings, heading)
		b.rows = append(b.rows, []string{
			pidCell(s.PID),
			text(s.State),
			countCell(s.ClientCount),
			spell.time(s.StartedAt),
			text(s.Version),
			webUICell(s),
			spell.id(s.ID),
		})
	}
	return b
}

// webUICell says whether s serves a Web UI and whether a viewer has it open.
func webUICell(s Server) string {
	switch {
	case s.UIURL == "":
		return unknownCell
	case s.ViewersLive != nil && *s.ViewersLive:
		return "live"
	default:
		return "yes"
	}
}

// webUIBlock lists the URL of every server that serves a Web UI. A URL is
// never shortened: it is meant to be copied.
func webUIBlock(servers []Server, spell spelling) block {
	b := block{title: "WEB UI", header: webUIHeader}
	for _, s := range servers {
		if s.UIURL != "" {
			b.rows = append(b.rows, []string{pidCell(s.PID), spell.id(s.ID), escape(s.UIURL)})
		}
	}
	return b
}

// heading spells the content directory dir as a group heading, shortened to
// the width of the terminal.
func (s spelling) heading(dir string) string {
	if dir == "" {
		return unknownContentDir
	}
	return shortenPath(s.path(dir), s.opts.Width)
}

// shortenPath returns path unchanged when width is 0 or path is at most
// width runes wide. Otherwise it shortens path in the middle (see
// middleCut) and returns the result only when it is strictly fewer runes
// than path; a cut that saves nothing would only lose information.
func shortenPath(path string, width int) string {
	if width <= 0 || utf8.RuneCountInString(path) <= width {
		return path
	}
	if cut := middleCut(path, width); utf8.RuneCountInString(cut) < utf8.RuneCountInString(path) {
		return cut
	}
	return path
}

// middleCut keeps the head of path, up to and including its first named
// segment, and the longest run of its trailing segments that fits width with
// "/…/" between them, dropping at least one segment. When not even the last
// segment fits it returns "…/" followed by the last segment, which is never
// cut even when it alone is wider than width. A path with no segment after
// its head is returned unchanged.
func middleCut(path string, width int) string {
	// A leading / belongs to the head: /Users is the head of /Users/a/b.
	segments := strings.Split(strings.TrimRight(path, "/"), "/")
	headLen := 1
	if segments[0] == "" {
		headLen = 2
	}
	if len(segments) <= headLen {
		return path
	}
	head := strings.Join(segments[:headLen], "/")
	tail := segments[headLen:]
	for start := 1; start < len(tail); start++ {
		cut := head + "/" + ellipsis + "/" + strings.Join(tail[start:], "/")
		if utf8.RuneCountInString(cut) <= width {
			return cut
		}
	}
	return ellipsis + "/" + tail[len(tail)-1]
}
