package serverlist

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// unknownCell is how the table spells a value that is not known.
	unknownCell = "-"
	// shortIDLength is the least an identity is abbreviated to.
	shortIDLength = 12
)

var (
	serversHeader     = []string{"PID", "STATE", "CLIENTS", "STARTED", "VERSION", "WEB UI", "LIVE VIEWERS", "LOG PATH", "ID", "CONTENT DIR"}
	clientsHeader     = []string{"SESSION", "PROXY PID", "MCP HOST", "ATTACHED", "SERVER PID", "ID"}
	settingsHeader    = []string{"PID", "ID", "KEY", "VALUE"}
	unavailableHeader = []string{"PID", "ID", "SECTION", "REASON"}
)

// TableOptions choose how RenderTable spells its values and which of its two
// forms it writes.
type TableOptions struct {
	// Full selects the full form: identities, times and paths spelled in
	// full, every column and every server. Width and Home are then ignored.
	// Without it RenderTable writes the compact form meant for a terminal.
	Full bool
	// Width is the width of the terminal in columns; 0 is unlimited. Only
	// the content directory headings of the compact form are shortened to
	// fit it.
	Width int
	// Now is the time ages are relative to.
	Now time.Time
	// Home is the home directory a path under it is abbreviated to ~ with;
	// "" leaves paths whole.
	Home string
}

// RenderTable writes r as one block per selected section, separated by one
// empty line. A block is its title, a header row and one row per record (per
// key, sorted, for SETTINGS).
//
// With opts.Full it writes the full form: the blocks SERVERS, CLIENTS and
// SETTINGS as selected, followed by UNAVAILABLE, which is always printed.
// SERVERS has one row per server, stale ones included, with every column. An
// identity is whole, a time is UTC RFC 3339 and a path is complete.
//
// Otherwise it writes the compact form. An identity is its shortest prefix
// of at least 12 characters that no other identity of r shares, a time is an
// age relative to opts.Now and a path under opts.Home starts with ~. Stale
// servers and stale UNAVAILABLE entries are not shown; a last line counts
// their distinct identities and points at the full form. SERVERS groups
// consecutive servers with the same content directory under a heading line
// that names it, shortened in the middle when wider than opts.Width, and
// has no LIVE VIEWERS, LOG PATH or CONTENT DIR column; its header and rows
// are indented by two spaces. A WEB UI block after it lists the URL of each
// server that serves one, and is omitted when none does. UNAVAILABLE is
// omitted when it has no row.
//
// Every value is written with its non-printable runes escaped, so nothing a
// shared server or the file system supplies can move the cursor or break a
// row. No colour or other terminal sequence is ever written.
func RenderTable(w io.Writer, r Result, opts TableOptions) error {
	spell := newSpelling(r, opts)
	var sections []string
	if opts.Full {
		sections = fullSections(r, spell)
	} else {
		sections = compactSections(r, spell)
	}
	if _, err := io.WriteString(w, strings.Join(sections, "\n")); err != nil {
		return fmt.Errorf("failed to write the list: %w", err)
	}
	return nil
}

// fullSections returns the blocks of the full form of r.
func fullSections(r Result, spell spelling) []string {
	var sections []string
	if r.Selection.Servers {
		sections = append(sections, serversBlock(r.Servers, spell).String())
	}
	if r.Selection.Clients {
		sections = append(sections, clientsBlock(r.Clients, spell).String())
	}
	if r.Selection.Settings {
		sections = append(sections, settingsBlock(r.Settings, spell).String())
	}
	return append(sections, unavailableBlock(r.Unavailable, spell).String())
}

// block is one titled table.
type block struct {
	title  string
	header []string
	rows   [][]string
	// indent prefixes the header and every row.
	indent string
	// headings, when set, holds per row the heading line written before it,
	// or "" for none.
	headings []string
}

// String returns the block as lines, each ending with a newline.
func (b block) String() string {
	var aligned bytes.Buffer
	tw := tabwriter.NewWriter(&aligned, 0, 0, 2, ' ', 0)
	writeRow(tw, b.header)
	for _, row := range b.rows {
		writeRow(tw, row)
	}
	// Neither the tabwriter nor the buffer under it can fail.
	_ = tw.Flush()

	var out strings.Builder
	out.WriteString(b.title + "\n")
	for i, line := range strings.SplitAfter(aligned.String(), "\n") {
		if line == "" {
			continue
		}
		if i > 0 && i <= len(b.headings) && b.headings[i-1] != "" {
			out.WriteString(b.headings[i-1] + "\n")
		}
		out.WriteString(b.indent + line)
	}
	return out.String()
}

func writeRow(w io.Writer, cells []string) {
	_, _ = io.WriteString(w, strings.Join(cells, "\t")+"\n")
}

func serversBlock(servers []Server, spell spelling) block {
	b := block{title: "SERVERS", header: serversHeader}
	for _, s := range servers {
		b.rows = append(b.rows, []string{
			pidCell(s.PID),
			text(s.State),
			countCell(s.ClientCount),
			spell.time(s.StartedAt),
			text(s.Version),
			text(s.UIURL),
			yesNoCell(s.ViewersLive),
			spell.path(s.LogPath),
			spell.id(s.ID),
			spell.path(s.ContentDir),
		})
	}
	return b
}

func clientsBlock(clients []Client, spell spelling) block {
	b := block{title: "CLIENTS", header: clientsHeader}
	for _, c := range clients {
		b.rows = append(b.rows, []string{
			text(c.SessionID),
			pidCell(c.ProxyPID),
			hostCell(c.HostName, c.HostVersion),
			spell.time(c.AttachedAt),
			pidCell(c.ServerPID),
			spell.id(c.ServerID),
		})
	}
	return b
}

func settingsBlock(settings []ServerSettings, spell spelling) block {
	b := block{title: "SETTINGS", header: settingsHeader}
	for _, s := range settings {
		for _, key := range slices.Sorted(maps.Keys(s.Values)) {
			b.rows = append(b.rows, []string{pidCell(s.PID), spell.id(s.ServerID), escape(key), escape(fmt.Sprint(s.Values[key]))})
		}
	}
	return b
}

func unavailableBlock(unavailable []Unavailable, spell spelling) block {
	b := block{title: "UNAVAILABLE", header: unavailableHeader}
	for _, u := range unavailable {
		b.rows = append(b.rows, []string{pidCell(u.PID), spell.id(u.ServerID), text(u.Section), text(u.Reason)})
	}
	return b
}

// spelling is how one table spells identities, times and paths.
type spelling struct {
	opts TableOptions
	// shortIDs maps every identity of the result to its abbreviation.
	shortIDs map[string]string
}

func newSpelling(r Result, opts TableOptions) spelling {
	spell := spelling{opts: opts}
	if !opts.Full {
		spell.shortIDs = shortIDs(identities(r))
	}
	return spell
}

// identities returns every identity r names in any section, once: a short
// identity must not be mistaken for one shown in another block.
func identities(r Result) []string {
	var ids []string
	for _, s := range r.Servers {
		ids = append(ids, s.ID)
	}
	for _, c := range r.Clients {
		ids = append(ids, c.ServerID)
	}
	for _, s := range r.Settings {
		ids = append(ids, s.ServerID)
	}
	for _, u := range r.Unavailable {
		ids = append(ids, u.ServerID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// shortIDs maps each of the distinct ids to its shortest prefix of at least
// shortIDLength characters that is a prefix of no other.
func shortIDs(ids []string) map[string]string {
	short := make(map[string]string, len(ids))
	for _, id := range ids {
		length := min(shortIDLength, len(id))
		for length < len(id) && sharedPrefix(ids, id, id[:length]) {
			length++
		}
		short[id] = id[:length]
	}
	return short
}

func sharedPrefix(ids []string, own, prefix string) bool {
	return slices.ContainsFunc(ids, func(other string) bool {
		return other != own && strings.HasPrefix(other, prefix)
	})
}

func (s spelling) id(id string) string {
	if short, ok := s.shortIDs[id]; ok {
		return text(short)
	}
	return text(id)
}

func (s spelling) time(t *time.Time) string {
	if t == nil {
		return unknownCell
	}
	if s.opts.Full {
		return t.UTC().Format(time.RFC3339)
	}
	return age(s.opts.Now.Sub(*t))
}

// age spells how long ago something happened, rounded down; a time in the
// future is spelled as now.
func age(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", d/time.Second)
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", d/time.Minute)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", d/time.Hour)
	default:
		return fmt.Sprintf("%dd ago", d/(24*time.Hour))
	}
}

func (s spelling) path(path string) string {
	if s.opts.Full || s.opts.Home == "" {
		return text(path)
	}
	rest, under := strings.CutPrefix(path, s.opts.Home)
	// A sibling such as /home/username is not under /home/user.
	if under && (rest == "" || os.IsPathSeparator(rest[0])) {
		return text("~" + rest)
	}
	return text(path)
}

func pidCell(pid int) string {
	if pid == 0 {
		return unknownCell
	}
	return strconv.Itoa(pid)
}

func countCell(count *int) string {
	if count == nil {
		return unknownCell
	}
	return strconv.Itoa(*count)
}

func yesNoCell(v *bool) string {
	switch {
	case v == nil:
		return unknownCell
	case *v:
		return "yes"
	default:
		return "no"
	}
}

func hostCell(name, version string) string {
	if name == "" || version == "" {
		return text(name)
	}
	return text(name + " " + version)
}

// text is the cell for a value in which empty means unknown.
func text(value string) string {
	if value == "" {
		return unknownCell
	}
	return escape(value)
}

// escape replaces every non-printable rune of value with its Go escape
// sequence, and every invalid byte with U+FFFD. A tab is one of them, so a
// value cannot start a new column.
func escape(value string) string {
	if utf8.ValidString(value) && !strings.ContainsFunc(value, isNonPrintable) {
		return value
	}
	var b strings.Builder
	for _, r := range value {
		if isNonPrintable(r) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isNonPrintable(r rune) bool { return !unicode.IsPrint(r) }
