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
	// minCutContentDir is the least of a content directory a cut leaves
	// after its ellipsis, so a narrow terminal still shows which directory
	// it is.
	minCutContentDir = 8
	cutMark          = "…"
)

var (
	serversHeader     = []string{"PID", "STATE", "CLIENTS", "STARTED", "VERSION", "WEB UI", "LIVE VIEWERS", "LOG PATH", "ID", "CONTENT DIR"}
	clientsHeader     = []string{"SESSION", "PROXY PID", "MCP HOST", "ATTACHED", "SERVER PID", "ID"}
	settingsHeader    = []string{"PID", "ID", "KEY", "VALUE"}
	unavailableHeader = []string{"PID", "ID", "SECTION", "REASON"}
)

// TableOptions choose how RenderTable spells its values. They never change
// which rows or columns it prints.
type TableOptions struct {
	// Full spells identities, times and paths in full and ignores Width and
	// Home.
	Full bool
	// Width is the width of the terminal in columns; 0 is unlimited.
	Width int
	// Now is the time ages are relative to.
	Now time.Time
	// Home is the home directory a path under it is abbreviated to ~ with;
	// "" leaves paths whole.
	Home string
}

// RenderTable writes r as one block per selected section, in the order
// SERVERS, CLIENTS, SETTINGS, followed by UNAVAILABLE, which is always
// printed. A block is its title, a header row and one row per record (per
// key, sorted, for SETTINGS); blocks are separated by one empty line.
//
// With opts.Full an identity is whole, a time is UTC RFC 3339 and a path is
// complete. Otherwise an identity is its shortest prefix of at least 12
// characters that no other identity of r shares, a time is an age relative
// to opts.Now, a path under opts.Home starts with ~, and the CONTENT DIR of
// a SERVERS row wider than opts.Width is cut on the left behind an ellipsis.
//
// Every value is written with its non-printable runes escaped, so nothing a
// shared server or the file system supplies can move the cursor or break a
// row. No colour or other terminal sequence is ever written.
func RenderTable(w io.Writer, r Result, opts TableOptions) error {
	spell := newSpelling(r, opts)
	var blocks []block
	if r.Selection.Servers {
		blocks = append(blocks, serversBlock(r.Servers, spell))
	}
	if r.Selection.Clients {
		blocks = append(blocks, clientsBlock(r.Clients, spell))
	}
	if r.Selection.Settings {
		blocks = append(blocks, settingsBlock(r.Settings, spell))
	}
	blocks = append(blocks, unavailableBlock(r.Unavailable, spell))

	var out bytes.Buffer
	for i, b := range blocks {
		if i > 0 {
			out.WriteByte('\n')
		}
		b.writeTo(&out)
	}
	if _, err := w.Write(out.Bytes()); err != nil {
		return fmt.Errorf("failed to write the list: %w", err)
	}
	return nil
}

// block is one titled table.
type block struct {
	title  string
	header []string
	rows   [][]string
	// fitWidth, when positive, is the width the last cell of a row is cut to
	// fit the row in.
	fitWidth int
}

func (b block) writeTo(out *bytes.Buffer) {
	out.WriteString(b.title)
	out.WriteByte('\n')

	var aligned bytes.Buffer
	tw := tabwriter.NewWriter(&aligned, 0, 0, 2, ' ', 0)
	writeRow(tw, b.header)
	for _, row := range b.rows {
		writeRow(tw, row)
	}
	// Neither the tabwriter nor the buffer under it can fail.
	_ = tw.Flush()

	if b.fitWidth <= 0 {
		out.Write(aligned.Bytes())
		return
	}
	lines := strings.SplitAfter(aligned.String(), "\n")
	out.WriteString(lines[0])
	for i, row := range b.rows {
		line := strings.TrimSuffix(lines[i+1], "\n")
		out.WriteString(fitLastCell(line, row[len(row)-1], b.fitWidth))
		out.WriteByte('\n')
	}
}

func writeRow(w io.Writer, cells []string) {
	_, _ = io.WriteString(w, strings.Join(cells, "\t")+"\n")
}

// fitLastCell cuts last, which line ends with, on the left so that line is
// width columns wide, keeping at least minCutContentDir of its characters.
// A line that fits, or a cell too short to cut, is returned as it is.
func fitLastCell(line, last string, width int) string {
	excess := utf8.RuneCountInString(line) - width
	if excess <= 0 {
		return line
	}
	cell := []rune(last)
	// The ellipsis takes one of the columns the cut frees.
	keep := max(len(cell)-excess-1, minCutContentDir)
	if keep >= len(cell) {
		return line
	}
	return strings.TrimSuffix(line, last) + cutMark + string(cell[len(cell)-keep:])
}

func serversBlock(servers []Server, spell spelling) block {
	b := block{title: "SERVERS", header: serversHeader}
	if !spell.opts.Full {
		b.fitWidth = spell.opts.Width
	}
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
