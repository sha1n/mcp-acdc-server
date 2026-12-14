package serverlist_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/serverlist"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/stretchr/testify/require"
)

const (
	idA = "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa"
	idB = "bbbbbbbbbbbb2222bbbbbbbbbbbbbbbb"
	idC = "cccccccccccc3333cccccccccccccccc"
)

var (
	selectAll = serverlist.Selection{Servers: true, Clients: true, Settings: true}

	// allSelections is every combination of the three filters, the empty
	// one included.
	allSelections = []serverlist.Selection{
		{},
		{Servers: true},
		{Clients: true},
		{Settings: true},
		{Servers: true, Clients: true},
		{Servers: true, Settings: true},
		{Clients: true, Settings: true},
		selectAll,
	}
)

func at(t testing.TB, value string) *time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	require.NoError(t, err)
	return &parsed
}

func boolPtr(v bool) *bool { return &v }

// repeatID returns a valid server identity made of one hex digit.
func repeatID(digit string) string { return strings.Repeat(digit, 32) }

// sampleProbes is one fully reported server with two attached sessions, one
// stale socket and one server that reports neither clients nor settings,
// in an order that is not the result's.
func sampleProbes(t testing.TB) []sharedserver.Probe {
	t.Helper()
	return []sharedserver.Probe{
		{Identity: idC, State: sharedserver.ProbeReady, PID: 303, Status: &sharedserver.StatusLine{
			Identity: idC, State: sharedserver.StatusReady,
		}},
		{Identity: idB, State: sharedserver.ProbeStale},
		{Identity: idA, State: sharedserver.ProbeReady, PID: 101, Status: &sharedserver.StatusLine{
			Identity:    idA,
			State:       sharedserver.StatusReady,
			Version:     "1.4.0",
			StartedAt:   at(t, "2025-06-01T10:00:00Z"),
			ViewersLive: boolPtr(true),
			UIURL:       "http://127.0.0.1:5000/ui/",
			LogPath:     "/home/u/logs/a.log",
			Settings: map[string]any{
				"content_dir":          "/home/u/docs",
				"cross_ref":            true,
				"search.max_results":   10,
				"search.title_boost":   2.5,
				"shared_server.linger": "30s",
			},
			Clients: []sharedserver.StatusClient{
				{SessionID: "s-1"},
				{SessionID: "s-2", ProxyPID: 202, HostName: "claude-code", HostVersion: "2.0", AttachedAt: at(t, "2025-06-01T10:05:00Z")},
			},
		}},
	}
}

// readyProbe is a server that reports no clients and no settings beyond its
// content directory; an empty contentDir reports no settings at all.
func readyProbe(id string, pid int, contentDir string) sharedserver.Probe {
	status := &sharedserver.StatusLine{Identity: id, State: sharedserver.StatusReady, Clients: []sharedserver.StatusClient{}}
	if contentDir != "" {
		status.Settings = map[string]any{"content_dir": contentDir}
	}
	return sharedserver.Probe{Identity: id, State: sharedserver.ProbeReady, PID: pid, Status: status}
}

func renderJSON(t testing.TB, r serverlist.Result) []byte {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, serverlist.RenderJSON(&out, r))
	return out.Bytes()
}

// document is a rendered JSON result; a section that is absent is nil, and
// an empty one is non-nil.
type document struct {
	raw         []byte
	sections    map[string]json.RawMessage
	Servers     []map[string]any
	Clients     []map[string]any
	Settings    []map[string]any
	Unavailable []map[string]any
}

func buildDocument(t testing.TB, probes []sharedserver.Probe, sel serverlist.Selection) document {
	t.Helper()
	return parseDocument(t, renderJSON(t, serverlist.Build(probes, sel)))
}

func parseDocument(t testing.TB, raw []byte) document {
	t.Helper()
	doc := document{raw: raw}
	require.NoError(t, json.Unmarshal(raw, &doc.sections), "output:\n%s", raw)
	for name, target := range map[string]*[]map[string]any{
		"servers": &doc.Servers, "clients": &doc.Clients, "settings": &doc.Settings, "unavailable": &doc.Unavailable,
	} {
		section, present := doc.sections[name]
		if !present {
			continue
		}
		require.NoError(t, json.Unmarshal(section, target), "section %s:\n%s", name, section)
		require.NotNil(t, *target, "section %s must be an array, never null:\n%s", name, raw)
	}
	return doc
}

// objectKeys returns the keys of a JSON object in the order they are written.
func objectKeys(t testing.TB, object []byte) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(object))
	open, err := dec.Token()
	require.NoError(t, err)
	require.Equal(t, json.Delim('{'), open, "not an object:\n%s", object)
	keys := []string{}
	for dec.More() {
		key, err := dec.Token()
		require.NoError(t, err)
		keys = append(keys, key.(string))
		var value json.RawMessage
		require.NoError(t, dec.Decode(&value))
	}
	return keys
}

// recordKeys returns the written key order of every record of a section.
func recordKeys(t testing.TB, section json.RawMessage) [][]string {
	t.Helper()
	var records []json.RawMessage
	require.NoError(t, json.Unmarshal(section, &records))
	keys := [][]string{}
	for _, record := range records {
		keys = append(keys, objectKeys(t, record))
	}
	return keys
}

// column returns the string value of key in every record, with "<null>" for
// a null.
func column(records []map[string]any, key string) []string {
	values := []string{}
	for _, record := range records {
		if value, ok := record[key].(string); ok {
			values = append(values, value)
			continue
		}
		values = append(values, "<null>")
	}
	return values
}

// renderTable returns the rendered table without the trailing spaces of its
// lines: the contract leaves whatever padding tabwriter adds after the last
// column unspecified.
func renderTable(t testing.TB, r serverlist.Result, opts serverlist.TableOptions) string {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, serverlist.RenderTable(&out, r, opts))
	lines := strings.Split(out.String(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

// tableBlock is one block of a rendered table: its header cells and the
// cells of each row.
type tableBlock struct {
	Title  string
	Header []string
	Rows   [][]string
}

var cellSeparator = regexp.MustCompile(` {2,}`)

// parseTable splits a rendered table into its blocks. It relies on cells
// never holding two consecutive spaces and never being empty.
func parseTable(t testing.TB, text string) []tableBlock {
	t.Helper()
	require.True(t, strings.HasSuffix(text, "\n"), "the table must end with a newline:\n%q", text)
	var blocks []tableBlock
	for _, chunk := range strings.Split(strings.TrimSuffix(text, "\n"), "\n\n") {
		lines := strings.Split(chunk, "\n")
		require.GreaterOrEqual(t, len(lines), 2, "a block is a title line and a header row:\n%q", chunk)
		block := tableBlock{Title: lines[0], Header: cellSeparator.Split(lines[1], -1), Rows: [][]string{}}
		for _, line := range lines[2:] {
			cells := cellSeparator.Split(line, -1)
			require.Len(t, cells, len(block.Header), "row %q of block %s", line, block.Title)
			block.Rows = append(block.Rows, cells)
		}
		blocks = append(blocks, block)
	}
	return blocks
}

func blockTitles(blocks []tableBlock) []string {
	titles := []string{}
	for _, block := range blocks {
		titles = append(titles, block.Title)
	}
	return titles
}

// tableColumn returns the cells under header in the block titled title.
func tableColumn(t testing.TB, blocks []tableBlock, title, header string) []string {
	t.Helper()
	for _, block := range blocks {
		if block.Title != title {
			continue
		}
		for i, name := range block.Header {
			if name != header {
				continue
			}
			cells := []string{}
			for _, row := range block.Rows {
				cells = append(cells, row[i])
			}
			return cells
		}
		t.Fatalf("block %s has no column %q: %v", title, header, block.Header)
	}
	t.Fatalf("no block %s", title)
	return nil
}

var errWrite = errors.New("write refused")

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

// renderCompact returns the compact table exactly as written, trailing
// spaces included: the compact form must not write any.
func renderCompact(t testing.TB, r serverlist.Result, opts serverlist.TableOptions) string {
	t.Helper()
	require.False(t, opts.Full, "renderCompact renders the compact form only")
	var out bytes.Buffer
	require.NoError(t, serverlist.RenderTable(&out, r, opts))
	return out.String()
}

// compactTable is a rendered compact table: its blocks, the group heading
// of each row of its SERVERS block, and its stale summary ("" without one).
type compactTable struct {
	Blocks  []tableBlock
	Groups  []string
	Summary string
}

// parseCompactTable splits a rendered compact table into its blocks. The
// SERVERS header and rows are indented by two spaces and each run of rows
// follows the unindented heading of its group. A last block of one line
// that mentions stale sockets is the stale summary.
func parseCompactTable(t testing.TB, text string) compactTable {
	t.Helper()
	require.True(t, strings.HasSuffix(text, "\n"), "the table must end with a newline:\n%q", text)
	table := compactTable{Groups: []string{}}
	chunks := strings.Split(strings.TrimSuffix(text, "\n"), "\n\n")
	if last := chunks[len(chunks)-1]; !strings.Contains(last, "\n") && strings.Contains(last, "stale socket") {
		table.Summary = last
		chunks = chunks[:len(chunks)-1]
	}
	for _, chunk := range chunks {
		if !strings.HasPrefix(chunk, "SERVERS\n") {
			table.Blocks = append(table.Blocks, parseTable(t, chunk+"\n")...)
			continue
		}
		lines := strings.Split(chunk, "\n")
		require.GreaterOrEqual(t, len(lines), 2, "a block is a title line and a header row:\n%q", chunk)
		header, indented := strings.CutPrefix(lines[1], "  ")
		require.True(t, indented, "the SERVERS header row is indented by two spaces:\n%q", chunk)
		block := tableBlock{Title: lines[0], Header: cellSeparator.Split(header, -1), Rows: [][]string{}}
		group := ""
		for _, line := range lines[2:] {
			row, indented := strings.CutPrefix(line, "  ")
			if !indented {
				group = line
				continue
			}
			require.NotEmpty(t, group, "row %q precedes every group heading", line)
			cells := cellSeparator.Split(row, -1)
			require.Len(t, cells, len(block.Header), "row %q of block %s", line, block.Title)
			block.Rows = append(block.Rows, cells)
			table.Groups = append(table.Groups, group)
		}
		table.Blocks = append(table.Blocks, block)
	}
	return table
}
