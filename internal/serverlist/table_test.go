package serverlist_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/internal/serverlist"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	serversHeader     = []string{"PID", "STATE", "CLIENTS", "STARTED", "VERSION", "WEB UI", "LIVE VIEWERS", "LOG PATH", "ID", "CONTENT DIR"}
	clientsHeader     = []string{"SESSION", "PROXY PID", "MCP HOST", "ATTACHED", "SERVER PID", "ID"}
	settingsHeader    = []string{"PID", "ID", "KEY", "VALUE"}
	unavailableHeader = []string{"PID", "ID", "SECTION", "REASON"}

	compactServersHeader = []string{"PID", "STATE", "CLIENTS", "STARTED", "VERSION", "WEB UI", "ID"}
	webUIHeader          = []string{"PID", "ID", "URL"}
)

const (
	oneStaleSummary = "1 stale socket is not shown; --no-trunc lists it."
	// emptyCompactServers is the compact SERVERS block without a row.
	emptyCompactServers = "SERVERS\n  PID  STATE  CLIENTS  STARTED  VERSION  WEB UI  ID\n"
)

func staleSummary(n int) string {
	if n == 1 {
		return oneStaleSummary
	}
	return fmt.Sprintf("%d stale sockets are not shown; --no-trunc lists them.", n)
}

func fixedNow(t testing.TB) time.Time {
	t.Helper()
	return *at(t, "2025-06-01T10:06:00Z")
}

func fullOptions(t testing.TB) serverlist.TableOptions {
	t.Helper()
	return serverlist.TableOptions{Full: true, Now: fixedNow(t)}
}

func TestRenderTable_FullGolden(t *testing.T) {
	// Full ignores the width and the home directory.
	for _, opts := range []serverlist.TableOptions{
		fullOptions(t),
		{Full: true, Width: 20, Now: fixedNow(t), Home: "/home/u"},
	} {
		got := renderTable(t, serverlist.Build(sampleProbes(t), selectAll), opts)

		assert.Equal(t, `SERVERS
PID  STATE  CLIENTS  STARTED               VERSION  WEB UI                     LIVE VIEWERS  LOG PATH            ID                                CONTENT DIR
101  ready  2        2025-06-01T10:00:00Z  1.4.0    http://127.0.0.1:5000/ui/  yes           /home/u/logs/a.log  aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa  /home/u/docs
-    stale  -        -                     -        -                          -             -                   bbbbbbbbbbbb2222bbbbbbbbbbbbbbbb  -
303  ready  -        -                     -        -                          -             -                   cccccccccccc3333cccccccccccccccc  -

CLIENTS
SESSION  PROXY PID  MCP HOST         ATTACHED              SERVER PID  ID
s-2      202        claude-code 2.0  2025-06-01T10:05:00Z  101         aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa
s-1      -          -                -                     101         aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa

SETTINGS
PID  ID                                KEY                   VALUE
101  aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa  content_dir           /home/u/docs
101  aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa  cross_ref             true
101  aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa  search.max_results    10
101  aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa  search.title_boost    2.5
101  aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa  shared_server.linger  30s

UNAVAILABLE
PID  ID                                SECTION   REASON
-    bbbbbbbbbbbb2222bbbbbbbbbbbbbbbb  clients   stale
-    bbbbbbbbbbbb2222bbbbbbbbbbbbbbbb  settings  stale
303  cccccccccccc3333cccccccccccccccc  clients   not_reported
303  cccccccccccc3333cccccccccccccccc  settings  not_reported
`, got, "options %+v", opts)
	}
}

// The stale server is no row and its stale UNAVAILABLE entry is no row;
// both name one identity, so the summary counts one socket.
func TestRenderTable_NotFullGolden(t *testing.T) {
	opts := serverlist.TableOptions{Now: fixedNow(t), Home: "/home/u"}

	got := renderCompact(t, serverlist.Build(sampleProbes(t), serverlist.Selection{}), opts)

	assert.Equal(t, `SERVERS
  PID  STATE  CLIENTS  STARTED  VERSION  WEB UI  ID
~/docs
  101  ready  2        6m ago   1.4.0    live    aaaaaaaaaaaa
(content dir unknown)
  303  ready  -        -        -        -       cccccccccccc

WEB UI
PID  ID            URL
101  aaaaaaaaaaaa  http://127.0.0.1:5000/ui/

CLIENTS
SESSION  PROXY PID  MCP HOST         ATTACHED  SERVER PID  ID
s-2      202        claude-code 2.0  1m ago    101         aaaaaaaaaaaa
s-1      -          -                -         101         aaaaaaaaaaaa

UNAVAILABLE
PID  ID            SECTION  REASON
303  cccccccccccc  clients  not_reported

1 stale socket is not shown; --no-trunc lists it.
`, got)
}

func TestRenderTable_NotFullSettingsGolden(t *testing.T) {
	probe := readyProbe(idA, 101, "")
	probe.Status.Settings = map[string]any{
		"uri_scheme": "acdc", "cross_ref": false, "search.in_memory": true, "search.max_results": 10,
		"ui.max_results": float64(20), "search.path_boost": 1.25, "search.content_boost": float64(1), "shared_server.linger": "30s",
	}

	got := renderCompact(t, serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{Settings: true}), serverlist.TableOptions{Now: fixedNow(t)})

	assert.Equal(t, `SETTINGS
PID  ID            KEY                   VALUE
101  aaaaaaaaaaaa  cross_ref             false
101  aaaaaaaaaaaa  search.content_boost  1
101  aaaaaaaaaaaa  search.in_memory      true
101  aaaaaaaaaaaa  search.max_results    10
101  aaaaaaaaaaaa  search.path_boost     1.25
101  aaaaaaaaaaaa  shared_server.linger  30s
101  aaaaaaaaaaaa  ui.max_results        20
101  aaaaaaaaaaaa  uri_scheme            acdc
`, got, "an UNAVAILABLE block without a row is omitted")
}

func TestRenderTable_EmptySectionsPrintTheirTitleAndHeader(t *testing.T) {
	const (
		servers     = "SERVERS\nPID  STATE  CLIENTS  STARTED  VERSION  WEB UI  LIVE VIEWERS  LOG PATH  ID  CONTENT DIR\n"
		clients     = "CLIENTS\nSESSION  PROXY PID  MCP HOST  ATTACHED  SERVER PID  ID\n"
		settings    = "SETTINGS\nPID  ID  KEY  VALUE\n"
		unavailable = "UNAVAILABLE\nPID  ID  SECTION  REASON\n"
	)
	tests := []struct {
		sel  serverlist.Selection
		want []string
	}{
		{sel: serverlist.Selection{}, want: []string{servers, clients, unavailable}},
		{sel: serverlist.Selection{Servers: true}, want: []string{servers, unavailable}},
		{sel: serverlist.Selection{Clients: true}, want: []string{clients, unavailable}},
		{sel: serverlist.Selection{Settings: true}, want: []string{settings, unavailable}},
		{sel: serverlist.Selection{Servers: true, Clients: true}, want: []string{servers, clients, unavailable}},
		{sel: serverlist.Selection{Servers: true, Settings: true}, want: []string{servers, settings, unavailable}},
		{sel: serverlist.Selection{Clients: true, Settings: true}, want: []string{clients, settings, unavailable}},
		{sel: selectAll, want: []string{servers, clients, settings, unavailable}},
	}
	for _, tt := range tests {
		got := renderTable(t, serverlist.Build(nil, tt.sel), fullOptions(t))

		assert.Equal(t, strings.Join(tt.want, "\n"), got, "selection %+v", tt.sel)
	}
}

// The compact form prints SERVERS, CLIENTS and SETTINGS even when empty and
// omits an empty UNAVAILABLE block.
func TestRenderTable_CompactEmptySectionsPrintTheirTitleAndHeader(t *testing.T) {
	const (
		servers  = emptyCompactServers
		clients  = "CLIENTS\nSESSION  PROXY PID  MCP HOST  ATTACHED  SERVER PID  ID\n"
		settings = "SETTINGS\nPID  ID  KEY  VALUE\n"
	)
	tests := []struct {
		sel  serverlist.Selection
		want []string
	}{
		{sel: serverlist.Selection{}, want: []string{servers, clients}},
		{sel: serverlist.Selection{Servers: true}, want: []string{servers}},
		{sel: serverlist.Selection{Clients: true}, want: []string{clients}},
		{sel: serverlist.Selection{Settings: true}, want: []string{settings}},
		{sel: serverlist.Selection{Servers: true, Clients: true}, want: []string{servers, clients}},
		{sel: serverlist.Selection{Servers: true, Settings: true}, want: []string{servers, settings}},
		{sel: serverlist.Selection{Clients: true, Settings: true}, want: []string{clients, settings}},
		{sel: selectAll, want: []string{servers, clients, settings}},
	}
	for _, tt := range tests {
		for _, opts := range []serverlist.TableOptions{{Now: fixedNow(t)}, {Now: fixedNow(t), Width: 40, Home: "/home/u"}} {
			got := renderCompact(t, serverlist.Build(nil, tt.sel), opts)

			assert.Equal(t, strings.Join(tt.want, "\n"), got, "selection %+v, options %+v", tt.sel, opts)
		}
	}
}

func TestRenderTable_BlocksFollowTheSelection(t *testing.T) {
	headers := map[string][]string{"SERVERS": serversHeader, "CLIENTS": clientsHeader, "SETTINGS": settingsHeader, "UNAVAILABLE": unavailableHeader}
	for _, sel := range allSelections {
		blocks := parseTable(t, renderTable(t, serverlist.Build(sampleProbes(t), sel), fullOptions(t)))

		want := []string{}
		for _, section := range selectedSections(sel) {
			want = append(want, strings.ToUpper(section))
		}
		assert.Equal(t, want, blockTitles(blocks), "selection %+v", sel)
		for _, block := range blocks {
			assert.Equal(t, headers[block.Title], block.Header, "block %s", block.Title)
		}
	}
}

// In the sample, the server with a Web UI is not stale, the entries of
// UNAVAILABLE that are not stale are under clients and settings, and one
// stale socket is either a server or an UNAVAILABLE entry in every
// selection.
func TestRenderTable_CompactBlocksFollowTheSelection(t *testing.T) {
	headers := map[string][]string{"SERVERS": compactServersHeader, "WEB UI": webUIHeader, "CLIENTS": clientsHeader, "SETTINGS": settingsHeader, "UNAVAILABLE": unavailableHeader}
	for _, sel := range allSelections {
		t.Run(fmt.Sprintf("%+v", sel), func(t *testing.T) {
			table := parseCompactTable(t, renderCompact(t, serverlist.Build(sampleProbes(t), sel), serverlist.TableOptions{Now: fixedNow(t)}))

			normalized := sel.Normalize()
			want := []string{}
			if normalized.Servers {
				want = append(want, "SERVERS", "WEB UI")
			}
			if normalized.Clients {
				want = append(want, "CLIENTS")
			}
			if normalized.Settings {
				want = append(want, "SETTINGS")
			}
			if normalized.Clients || normalized.Settings {
				want = append(want, "UNAVAILABLE")
			}
			assert.Equal(t, want, blockTitles(table.Blocks))
			for _, block := range table.Blocks {
				assert.Equal(t, headers[block.Title], block.Header, "block %s", block.Title)
			}
			assert.Equal(t, oneStaleSummary, table.Summary)
		})
	}
}

func TestRenderTable_LiveViewers(t *testing.T) {
	yes, no, unknown := readyProbe(repeatID("1"), 1, "/a"), readyProbe(repeatID("2"), 2, "/b"), readyProbe(repeatID("3"), 3, "/c")
	yes.Status.ViewersLive, no.Status.ViewersLive = boolPtr(true), boolPtr(false)

	blocks := parseTable(t, renderTable(t, serverlist.Build([]sharedserver.Probe{yes, no, unknown}, serverlist.Selection{Servers: true}), fullOptions(t)))

	assert.Equal(t, []string{"yes", "no", "-"}, tableColumn(t, blocks, "SERVERS", "LIVE VIEWERS"))
	assert.Equal(t, []string{"0", "0", "0"}, tableColumn(t, blocks, "SERVERS", "CLIENTS"))
}

func TestRenderTable_MCPHost(t *testing.T) {
	probe := readyProbe(idA, 1, "/a")
	probe.Status.Clients = []sharedserver.StatusClient{
		{SessionID: "1", HostName: "claude-code", HostVersion: "2.0"},
		{SessionID: "2", HostName: "cursor"},
		{SessionID: "3", HostVersion: "9.9"},
		{SessionID: "4"},
	}

	for _, opts := range []serverlist.TableOptions{fullOptions(t), {Now: fixedNow(t)}} {
		blocks := parseTable(t, renderTable(t, serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{Clients: true}), opts))

		assert.Equal(t, []string{"1", "2", "3", "4"}, tableColumn(t, blocks, "CLIENTS", "SESSION"))
		assert.Equal(t, []string{"claude-code 2.0", "cursor", "-", "-"}, tableColumn(t, blocks, "CLIENTS", "MCP HOST"))
	}
}

func TestRenderTable_SettingValuesArePlainText(t *testing.T) {
	probe := readyProbe(idA, 1, "")
	probe.Status.Settings = map[string]any{
		"a.bool": true, "b.int": 10, "c.float": 2.5, "d.decoded_int": float64(100), "e.string": "30s", "f.false": false, "g.zero": 0,
	}

	blocks := parseTable(t, renderTable(t, serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{Settings: true}), fullOptions(t)))

	assert.Equal(t, []string{"a.bool", "b.int", "c.float", "d.decoded_int", "e.string", "f.false", "g.zero"}, tableColumn(t, blocks, "SETTINGS", "KEY"))
	assert.Equal(t, []string{"true", "10", "2.5", "100", "30s", "false", "0"}, tableColumn(t, blocks, "SETTINGS", "VALUE"))
}

// twoServersSharing returns two listed servers whose identities share
// exactly their first shared characters.
func twoServersSharing(shared int) (string, string, []sharedserver.Probe) {
	prefix := strings.Repeat("abcdef0123456789", 2)[:shared]
	first := prefix + strings.Repeat("0", 32-shared)
	second := prefix + strings.Repeat("f", 32-shared)
	return first, second, []sharedserver.Probe{readyProbe(first, 1, "/a"), readyProbe(second, 2, "/b")}
}

func TestRenderTable_ShortIDIsTheShortestUniquePrefixOfAtLeastTwelveCharacters(t *testing.T) {
	tests := []struct {
		shared int
		want   int
	}{
		{shared: 0, want: 12},
		{shared: 11, want: 12},
		{shared: 12, want: 13},
		{shared: 13, want: 14},
		{shared: 20, want: 21},
		{shared: 31, want: 32},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d shared characters", tt.shared), func(t *testing.T) {
			first, second, probes := twoServersSharing(tt.shared)

			blocks := parseCompactTable(t, renderCompact(t, serverlist.Build(probes, selectAll), serverlist.TableOptions{Now: fixedNow(t)})).Blocks

			assert.Equal(t, []string{first[:tt.want], second[:tt.want]}, tableColumn(t, blocks, "SERVERS", "ID"))
			assert.Equal(t, []string{first[:tt.want], second[:tt.want]}, tableColumn(t, blocks, "SETTINGS", "ID"))
		})
	}
}

// The identities that must stay distinct are those of the whole result, not
// of one block: here one appears only under CLIENTS and the other, stale,
// is not shown at all.
func TestRenderTable_ShortIDIsUniqueAcrossTheBlocks(t *testing.T) {
	attached, stale, probes := twoServersSharing(14)
	probes[0].Status.Clients = []sharedserver.StatusClient{{SessionID: "s"}}
	probes[1] = sharedserver.Probe{Identity: stale, State: sharedserver.ProbeStale}

	got := renderCompact(t, serverlist.Build(probes, serverlist.Selection{Clients: true}), serverlist.TableOptions{Now: fixedNow(t)})

	assert.Equal(t, "CLIENTS\n"+
		"SESSION  PROXY PID  MCP HOST  ATTACHED  SERVER PID  ID\n"+
		"s        -          -         -         1           "+attached[:15]+"\n"+
		"\n"+
		oneStaleSummary+"\n", got)
}

func TestRenderTable_FullIDIsTheWholeIdentity(t *testing.T) {
	first, second, probes := twoServersSharing(12)

	blocks := parseTable(t, renderTable(t, serverlist.Build(probes, selectAll), fullOptions(t)))

	assert.Equal(t, []string{first, second}, tableColumn(t, blocks, "SERVERS", "ID"))
}

func TestRenderTable_RelativeAges(t *testing.T) {
	tests := []struct {
		age  time.Duration
		want string
	}{
		{age: 0, want: "0s ago"},
		{age: time.Second, want: "1s ago"},
		{age: 59 * time.Second, want: "59s ago"},
		{age: 60 * time.Second, want: "1m ago"},
		{age: 119 * time.Second, want: "1m ago"},
		{age: 59 * time.Minute, want: "59m ago"},
		{age: 59*time.Minute + 59*time.Second, want: "59m ago"},
		{age: 60 * time.Minute, want: "1h ago"},
		{age: 47 * time.Hour, want: "47h ago"},
		{age: 47*time.Hour + 59*time.Minute + 59*time.Second, want: "47h ago"},
		{age: 48 * time.Hour, want: "2d ago"},
		{age: 71 * time.Hour, want: "2d ago"},
		{age: 72 * time.Hour, want: "3d ago"},
		{age: 400 * 24 * time.Hour, want: "400d ago"},
		{age: -time.Second, want: "0s ago"},
		{age: -72 * time.Hour, want: "0s ago"},
	}
	now := fixedNow(t)
	for _, tt := range tests {
		t.Run(tt.age.String(), func(t *testing.T) {
			then := now.Add(-tt.age)
			probe := readyProbe(idA, 1, "/a")
			probe.Status.StartedAt = &then
			probe.Status.Clients = []sharedserver.StatusClient{{SessionID: "s", AttachedAt: &then}}
			result := serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{})

			blocks := parseCompactTable(t, renderCompact(t, result, serverlist.TableOptions{Now: now})).Blocks

			assert.Equal(t, []string{tt.want}, tableColumn(t, blocks, "SERVERS", "STARTED"))
			assert.Equal(t, []string{tt.want}, tableColumn(t, blocks, "CLIENTS", "ATTACHED"))

			full := parseTable(t, renderTable(t, result, serverlist.TableOptions{Full: true, Now: now}))
			assert.Equal(t, []string{then.UTC().Format(time.RFC3339)}, tableColumn(t, full, "SERVERS", "STARTED"))
			assert.Equal(t, []string{then.UTC().Format(time.RFC3339)}, tableColumn(t, full, "CLIENTS", "ATTACHED"))
		})
	}
}

func TestRenderTable_FullTimesAreUTC(t *testing.T) {
	probe := readyProbe(idA, 1, "/a")
	probe.Status.StartedAt = at(t, "2025-06-01T12:00:00+02:00")
	probe.Status.Clients = []sharedserver.StatusClient{{SessionID: "s", AttachedAt: at(t, "2025-06-01T05:30:00-05:00")}}

	blocks := parseTable(t, renderTable(t, serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{}), fullOptions(t)))

	assert.Equal(t, []string{"2025-06-01T10:00:00Z"}, tableColumn(t, blocks, "SERVERS", "STARTED"))
	assert.Equal(t, []string{"2025-06-01T10:30:00Z"}, tableColumn(t, blocks, "CLIENTS", "ATTACHED"))
}

func TestRenderTable_HomeAbbreviation(t *testing.T) {
	const home = "/home/user"
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "under home", path: "/home/user/docs/team", want: "~/docs/team"},
		{name: "home itself", path: "/home/user", want: "~"},
		{name: "sibling with the same prefix", path: "/home/username/docs", want: "/home/username/docs"},
		{name: "elsewhere", path: "/srv/docs", want: "/srv/docs"},
		{name: "home as a later element", path: "/mnt/home/user/docs", want: "/mnt/home/user/docs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe := readyProbe(idA, 1, tt.path)
			probe.Status.LogPath = tt.path
			result := serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{Servers: true})
			headings := func(opts serverlist.TableOptions) []string {
				return parseCompactTable(t, renderCompact(t, result, opts)).Groups
			}

			assert.Equal(t, []string{tt.want}, headings(serverlist.TableOptions{Now: fixedNow(t), Home: home}))
			assert.Equal(t, []string{tt.path}, headings(serverlist.TableOptions{Now: fixedNow(t)}), "an empty home disables the abbreviation")

			full := parseTable(t, renderTable(t, result, serverlist.TableOptions{Full: true, Now: fixedNow(t), Home: home}))
			cells := slices.Concat(tableColumn(t, full, "SERVERS", "CONTENT DIR"), tableColumn(t, full, "SERVERS", "LOG PATH"))
			assert.Equal(t, []string{tt.path, tt.path}, cells, "full paths are complete")
		})
	}
}

const longContentDir = "/srv/content/0123456789/abcdefghij/klmnopqrst/uvwxyz/the-last-element"

// truncationProbe is a server with a long content directory and an attached
// session whose row is wide too.
func truncationProbe(t testing.TB) sharedserver.Probe {
	t.Helper()
	probe := readyProbe(repeatID("1"), 1, longContentDir)
	probe.Status.Clients = []sharedserver.StatusClient{{SessionID: "s1", HostName: "a-rather-long-mcp-host-name", HostVersion: "1.2.3", AttachedAt: at(t, "2025-06-01T10:00:00Z")}}
	return probe
}

func truncationResult(t testing.TB) serverlist.Result {
	t.Helper()
	return serverlist.Build([]sharedserver.Probe{truncationProbe(t)}, serverlist.Selection{})
}

func TestRenderTable_FullNeverCutsTheContentDir(t *testing.T) {
	result := truncationResult(t)

	narrow := renderTable(t, result, serverlist.TableOptions{Full: true, Now: fixedNow(t), Width: 30})

	assert.Equal(t, renderTable(t, result, serverlist.TableOptions{Full: true, Now: fixedNow(t)}), narrow)
	assert.Contains(t, narrow, longContentDir)
	assert.NotContains(t, narrow, "…")
}

// hostileProbes puts control and bidirectional-override characters in every
// field a shared server or the file system supplies.
func hostileProbes(t testing.TB) []sharedserver.Probe {
	t.Helper()
	return []sharedserver.Probe{{Identity: idA, State: "re\x1b[31mady", PID: 101, Status: &sharedserver.StatusLine{
		Identity:  idA,
		State:     "re\x1b[31mady",
		Version:   "1.0\n2.0",
		StartedAt: at(t, "2025-06-01T10:00:00Z"),
		UIURL:     "http://127.0.0.1:1/\u202eui/",
		LogPath:   "/logs/a\tb.log",
		Settings: map[string]any{
			"content_dir": "/con\ntent/\x1b[2Jdir",
			"evil\nkey":   "va\x1blue\u202e",
		},
		Clients: []sharedserver.StatusClient{{
			SessionID: "se\x1bss\nion", ProxyPID: 5, HostName: "ho\x1b[1mst", HostVersion: "v\n1\u202e", AttachedAt: at(t, "2025-06-01T10:05:00Z"),
		}},
	}}}
}

func TestRenderTable_EscapesNonPrintableRunes(t *testing.T) {
	result := serverlist.Build(hostileProbes(t), selectAll)

	got := renderTable(t, result, fullOptions(t))

	for _, want := range []string{
		`re\x1b[31mady`,
		`1.0\n2.0`,
		`http://127.0.0.1:1/\u202eui/`,
		`/logs/a\tb.log`,
		`/con\ntent/\x1b[2Jdir`,
		`evil\nkey`,
		`va\x1blue\u202e`,
		`se\x1bss\nion`,
		`ho\x1b[1mst v\n1\u202e`,
	} {
		assert.Contains(t, got, want)
	}
	assertPrintable(t, got)
	blocks := parseTable(t, got)
	assert.Equal(t, []string{"SERVERS", "CLIENTS", "SETTINGS", "UNAVAILABLE"}, blockTitles(blocks))
	assert.Len(t, blocks[0].Rows, 1, "data must not break a row")
	assert.Len(t, blocks[1].Rows, 1, "data must not break a row")
	assert.Len(t, blocks[2].Rows, 2, "data must not break a row")
}

// The compact form has no LOG PATH; the content directory is a group
// heading and the URL is in the WEB UI block, both escaped.
func TestRenderTable_CompactEscapesNonPrintableRunes(t *testing.T) {
	result := serverlist.Build(hostileProbes(t), selectAll)

	got := renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: "/home/u"})

	for _, want := range []string{
		`re\x1b[31mady`,
		`1.0\n2.0`,
		`http://127.0.0.1:1/\u202eui/`,
		`evil\nkey`,
		`va\x1blue\u202e`,
		`se\x1bss\nion`,
		`ho\x1b[1mst v\n1\u202e`,
	} {
		assert.Contains(t, got, want)
	}
	assertPrintable(t, got)
	table := parseCompactTable(t, got)
	assert.Equal(t, []string{"SERVERS", "WEB UI", "CLIENTS", "SETTINGS"}, blockTitles(table.Blocks))
	assert.Equal(t, []string{`/con\ntent/\x1b[2Jdir`}, table.Groups, "data must not break a heading")
	assert.Len(t, table.Blocks[0].Rows, 1, "data must not break a row")
	assert.Equal(t, []string{`http://127.0.0.1:1/\u202eui/`}, tableColumn(t, table.Blocks, "WEB UI", "URL"))
	assert.Len(t, table.Blocks[2].Rows, 1, "data must not break a row")
	assert.Len(t, table.Blocks[3].Rows, 2, "data must not break a row")
	assert.Empty(t, table.Summary)
}

func assertPrintable(t testing.TB, got string) {
	t.Helper()
	for _, r := range got {
		if r != '\n' && !unicode.IsPrint(r) {
			t.Errorf("the table holds the non-printable rune %U:\n%q", r, got)
		}
	}
}

func TestRenderTable_HasNoANSISequences(t *testing.T) {
	for name, probes := range map[string][]sharedserver.Probe{"sample": sampleProbes(t), "hostile": hostileProbes(t), "none": nil} {
		for _, opts := range []serverlist.TableOptions{fullOptions(t), {Now: fixedNow(t), Home: "/home/u", Width: 60}} {
			var out bytes.Buffer
			require.NoError(t, serverlist.RenderTable(&out, serverlist.Build(probes, selectAll), opts))

			assert.NotContains(t, out.String(), "\x1b", "%s probes, options %+v", name, opts)
		}
	}
}

func TestRenderTable_ReturnsTheWriteError(t *testing.T) {
	err := serverlist.RenderTable(failingWriter{}, serverlist.Build(sampleProbes(t), selectAll), fullOptions(t))

	require.ErrorIs(t, err, errWrite)
}

// propertyProbes mixes every kind of probe, in no particular order.
func propertyProbes(t testing.TB) []sharedserver.Probe {
	t.Helper()
	probes := slices.Concat(sampleProbes(t), orderingProbes(t))
	return append(probes,
		sharedserver.Probe{Identity: repeatID("5"), State: sharedserver.ProbeNoStatus, PID: 50},
		sharedserver.Probe{Identity: repeatID("6"), State: sharedserver.ProbeUnreachable},
	)
}

// sortedSettingRows returns "<server id> <key>" for every key of every
// settings record, keys sorted within a record.
func sortedSettingRows(records []map[string]any) []string {
	rows := []string{}
	for _, record := range records {
		values, _ := record["values"].(map[string]any)
		keys := []string{}
		for key := range values {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			rows = append(rows, record["server_id"].(string)+" "+key)
		}
	}
	return rows
}

func joinColumns(t testing.TB, blocks []tableBlock, title string, headers ...string) []string {
	t.Helper()
	if !slices.Contains(blockTitles(blocks), title) {
		return nil
	}
	var rows []string
	for _, header := range headers {
		cells := tableColumn(t, blocks, title, header)
		if rows == nil {
			rows = make([]string, len(cells))
		}
		for i, cell := range cells {
			rows[i] = strings.TrimSpace(rows[i] + " " + cell)
		}
	}
	return rows
}

func joinKeys(records []map[string]any, present bool, keys ...string) []string {
	if !present {
		return nil
	}
	rows := make([]string, len(records))
	for _, key := range keys {
		for i, value := range column(records, key) {
			rows[i] = strings.TrimSpace(rows[i] + " " + value)
		}
	}
	return rows
}

func TestRenderers_ShowTheSameRowsInTheSameOrder(t *testing.T) {
	for _, sel := range allSelections {
		t.Run(fmt.Sprintf("%+v", sel), func(t *testing.T) {
			result := serverlist.Build(propertyProbes(t), sel)
			doc := parseDocument(t, renderJSON(t, result))
			blocks := parseTable(t, renderTable(t, result, fullOptions(t)))
			normalized := sel.Normalize()

			assert.Equal(t, joinKeys(doc.Servers, normalized.Servers, "server_id", "state"), joinColumns(t, blocks, "SERVERS", "ID", "STATE"))
			assert.Equal(t, joinKeys(doc.Clients, normalized.Clients, "server_id", "session_id"), joinColumns(t, blocks, "CLIENTS", "ID", "SESSION"))
			assert.Equal(t, joinKeys(doc.Unavailable, true, "server_id", "section", "reason"), joinColumns(t, blocks, "UNAVAILABLE", "ID", "SECTION", "REASON"))
			var settingRows []string
			if normalized.Settings {
				settingRows = sortedSettingRows(doc.Settings)
			}
			assert.Equal(t, settingRows, joinColumns(t, blocks, "SETTINGS", "ID", "KEY"))
		})
	}
}

// The compact form shows the rows of the full form that are not stale, in
// the same order, plus a WEB UI row per such server with a URL; it counts
// the distinct stale identities instead of listing them.
func TestRenderTable_CompactRowsAreTheFullRowsWithoutStaleSockets(t *testing.T) {
	for _, sel := range allSelections {
		t.Run(fmt.Sprintf("%+v", sel), func(t *testing.T) {
			result := serverlist.Build(propertyProbes(t), sel)
			full := parseTable(t, renderTable(t, result, fullOptions(t)))
			compact := parseCompactTable(t, renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: "/home/u", Width: 80}))

			want := expectedCompact(t, full)
			assert.Equal(t, want.titles, blockTitles(compact.Blocks))
			assert.Equal(t, want.groups, compact.Groups)
			assert.Equal(t, want.summary, compact.Summary)
			for _, block := range compact.Blocks {
				assertIDPrefixes(t, want.ids[block.Title], tableColumn(t, compact.Blocks, block.Title, "ID"), block.Title)
			}
			if slices.Contains(want.titles, "WEB UI") {
				assert.Equal(t, want.urls, tableColumn(t, compact.Blocks, "WEB UI", "URL"))
			}
		})
	}
}

// compactExpectation is what the compact form of a full table shows.
type compactExpectation struct {
	titles  []string
	groups  []string
	urls    []string
	summary string
	// ids are the whole identities of the rows of each block.
	ids map[string][]string
}

func expectedCompact(t testing.TB, full []tableBlock) compactExpectation {
	t.Helper()
	want := compactExpectation{titles: []string{}, groups: []string{}, ids: map[string][]string{}}
	stale := map[string]bool{}
	for _, block := range full {
		ids := tableColumn(t, full, block.Title, "ID")
		switch block.Title {
		case "SERVERS":
			states, urls, dirs := tableColumn(t, full, "SERVERS", "STATE"), tableColumn(t, full, "SERVERS", "WEB UI"), tableColumn(t, full, "SERVERS", "CONTENT DIR")
			want.titles = append(want.titles, "SERVERS")
			for row, id := range ids {
				if states[row] == "stale" {
					stale[id] = true
					continue
				}
				want.ids["SERVERS"] = append(want.ids["SERVERS"], id)
				want.groups = append(want.groups, compactHeading(dirs[row]))
				if urls[row] != "-" {
					want.ids["WEB UI"] = append(want.ids["WEB UI"], id)
					want.urls = append(want.urls, urls[row])
				}
			}
			if len(want.urls) > 0 {
				want.titles = append(want.titles, "WEB UI")
			}
		case "UNAVAILABLE":
			reasons := tableColumn(t, full, "UNAVAILABLE", "REASON")
			for row, id := range ids {
				if reasons[row] == "stale" {
					stale[id] = true
					continue
				}
				want.ids["UNAVAILABLE"] = append(want.ids["UNAVAILABLE"], id)
			}
			if len(want.ids["UNAVAILABLE"]) > 0 {
				want.titles = append(want.titles, "UNAVAILABLE")
			}
		default:
			want.titles = append(want.titles, block.Title)
			want.ids[block.Title] = ids
		}
	}
	if len(stale) > 0 {
		want.summary = staleSummary(len(stale))
	}
	return want
}

// compactHeading is the heading of the group of a full CONTENT DIR cell
// with the home /home/u and no shortening.
func compactHeading(dir string) string {
	if dir == "-" {
		return "(content dir unknown)"
	}
	if rest, under := strings.CutPrefix(dir, "/home/u/"); under {
		return "~/" + rest
	}
	return dir
}

func assertIDPrefixes(t testing.TB, whole, short []string, title string) {
	t.Helper()
	require.Len(t, short, len(whole), "rows of block %s", title)
	for row := range whole {
		assert.Len(t, whole[row], 32)
		assert.True(t, strings.HasPrefix(whole[row], short[row]), "row %d of block %s: %q is not a prefix of %q", row, title, short[row], whole[row])
		assert.GreaterOrEqual(t, len(short[row]), 12)
	}
}

// contractServers are the servers of the example of the compact SERVERS
// block, already in the order Build gives them.
func contractServers(t testing.TB) []serverlist.Server {
	t.Helper()
	now := fixedNow(t)
	ago := func(d time.Duration) *time.Time {
		then := now.Add(-d)
		return &then
	}
	count := func(n int) *int { return &n }
	return []serverlist.Server{
		{
			ID: "a41c9e02b7d3" + strings.Repeat("0", 20), PID: 81244, State: "ready", Version: "0.11.0", StartedAt: ago(9 * 24 * time.Hour),
			ClientCount: count(1), ViewersLive: boolPtr(true), LogPath: "/home/u/logs/corpus.log", ContentDir: "/home/u/code/corpus",
		},
		{
			ID: "d0d640b5e2a9" + strings.Repeat("0", 20), PID: 78609, State: "ready", Version: "0.11.0", StartedAt: ago(13 * time.Hour),
			ClientCount: count(3), ViewersLive: boolPtr(true), UIURL: "http://127.0.0.1:53817/", LogPath: "/home/u/logs/kb.log",
			ContentDir: "/home/u/code/some-org/some-long-project-name/docs/knowledge-base",
		},
		{
			ID: "f3a9c1d07b21" + strings.Repeat("0", 20), PID: 61002, State: "no-status", StartedAt: ago(23 * 24 * time.Hour),
			ContentDir: "/home/u/code/some-org/some-long-project-name/docs/knowledge-base",
		},
		{ID: "0c1d2e3f4a5b" + strings.Repeat("0", 20), PID: 70001, State: "no-status"},
	}
}

func serversOnly(servers ...serverlist.Server) serverlist.Result {
	return serverlist.Result{Selection: serverlist.Selection{Servers: true}, Servers: servers, Unavailable: []serverlist.Unavailable{}}
}

// The width shortens only the heading that does not fit; rows are never
// cut and columns stay aligned across the groups and with the header.
func TestRenderTable_CompactServersAreGroupedByContentDir(t *testing.T) {
	const (
		header = `SERVERS
  PID    STATE      CLIENTS  STARTED  VERSION  WEB UI  ID
~/code/corpus
  81244  ready      1        9d ago   0.11.0   -       a41c9e02b7d3
`
		group = `
  78609  ready      3        13h ago  0.11.0   live    d0d640b5e2a9
  61002  no-status  -        23d ago  -        -       f3a9c1d07b21
(content dir unknown)
  70001  no-status  -        -        -        -       0c1d2e3f4a5b

WEB UI
PID    ID            URL
78609  d0d640b5e2a9  http://127.0.0.1:53817/
`
	)
	tests := []struct {
		width   int
		heading string
	}{
		{width: 0, heading: "~/code/some-org/some-long-project-name/docs/knowledge-base"},
		{width: 200, heading: "~/code/some-org/some-long-project-name/docs/knowledge-base"},
		{width: 58, heading: "~/code/some-org/some-long-project-name/docs/knowledge-base"},
		{width: 57, heading: "~/…/some-org/some-long-project-name/docs/knowledge-base"},
		{width: 30, heading: "~/…/docs/knowledge-base"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("width %d", tt.width), func(t *testing.T) {
			got := renderCompact(t, serversOnly(contractServers(t)...), serverlist.TableOptions{Now: fixedNow(t), Home: "/home/u", Width: tt.width})

			assert.Equal(t, header+tt.heading+group, got)
		})
	}
}

// Only consecutive servers with the same content directory share a group,
// and a stale server between them does not separate them.
func TestRenderTable_CompactGroupsAreRunsOfConsecutiveServers(t *testing.T) {
	stale := serverlist.Server{ID: repeatID("9"), State: sharedserver.ProbeStale, ContentDir: "/a"}
	result := serversOnly(
		serverlist.Server{ID: repeatID("1"), PID: 1, State: "ready", ContentDir: "/a"},
		stale,
		serverlist.Server{ID: repeatID("2"), PID: 2, State: "ready", ContentDir: "/a"},
		serverlist.Server{ID: repeatID("3"), PID: 3, State: "ready", ContentDir: "/b"},
		serverlist.Server{ID: repeatID("4"), PID: 4, State: "ready", ContentDir: "/a"},
	)

	got := renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t)})

	assert.Equal(t, `SERVERS
  PID  STATE  CLIENTS  STARTED  VERSION  WEB UI  ID
/a
  1    ready  -        -        -        -       111111111111
  2    ready  -        -        -        -       222222222222
/b
  3    ready  -        -        -        -       333333333333
/a
  4    ready  -        -        -        -       444444444444

1 stale socket is not shown; --no-trunc lists it.
`, got)
}

// WEB UI is - without a URL whatever the viewers, live with a URL and live
// viewers, and yes with a URL otherwise. A heading and a URL are escaped.
func TestRenderTable_CompactWebUICellAndEscapedHeadingAndURL(t *testing.T) {
	result := serversOnly(
		serverlist.Server{ID: idA, PID: 11, State: "ready", ContentDir: "/srv/a\x1bb", UIURL: "http://127.0.0.1:1/\u202eui/"},
		serverlist.Server{ID: idB, PID: 22, State: "ready", ContentDir: "/srv/a\x1bb", UIURL: "http://127.0.0.1:2/", ViewersLive: boolPtr(false)},
		serverlist.Server{ID: idC, PID: 33, State: "ready", ContentDir: "/srv/c", UIURL: "http://127.0.0.1:3/", ViewersLive: boolPtr(true)},
		serverlist.Server{ID: repeatID("d"), PID: 44, State: "ready", ContentDir: "/srv/c", ViewersLive: boolPtr(true)},
	)

	got := renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t)})

	assert.Equal(t, `SERVERS
  PID  STATE  CLIENTS  STARTED  VERSION  WEB UI  ID
/srv/a\x1bb
  11   ready  -        -        -        yes     aaaaaaaaaaaa
  22   ready  -        -        -        yes     bbbbbbbbbbbb
/srv/c
  33   ready  -        -        -        live    cccccccccccc
  44   ready  -        -        -        -       dddddddddddd

WEB UI
PID  ID            URL
11   aaaaaaaaaaaa  http://127.0.0.1:1/\u202eui/
22   bbbbbbbbbbbb  http://127.0.0.1:2/
33   cccccccccccc  http://127.0.0.1:3/
`, got)
}

// A heading wider than the width keeps its head, the path up to its first
// named segment, and the longest run of trailing segments that fits; when
// not even the last segment fits with the head, the last segment alone,
// never cut. Widths count runes.
func TestRenderTable_CompactShortensAWideHeadingInTheMiddle(t *testing.T) {
	const longLast = "/Users/alice/projects/very-long-last-segment-name"
	tests := []struct {
		name  string
		dir   string
		home  string
		width int
		want  string
	}{
		{name: "unlimited", dir: longLast, width: 0, want: longLast},
		{name: "fits exactly", dir: "/srv/a/b/c", width: 10, want: "/srv/a/b/c"},
		{name: "fits in runes but not in bytes", dir: "/data/éé/éé/éé", width: 14, want: "/data/éé/éé/éé"},
		{name: "several trailing segments", dir: "/Users/a/b/c/d/e", width: 14, want: "/Users/…/c/d/e"},
		{name: "one trailing segment", dir: "/Users/a/b/c/d/e", width: 11, want: "/Users/…/e"},
		{name: "home as the head", dir: "/home/u/code/x/y/z", home: "/home/u", width: 9, want: "~/…/x/y/z"},
		{name: "only the last segment", dir: longLast, width: 30, want: "…/very-long-last-segment-name"},
		{name: "last segment wider than the width", dir: longLast, width: 10, want: "…/very-long-last-segment-name"},
		{name: "full width, unshortened", dir: longLast, width: utf8.RuneCountInString(longLast), want: longLast},
		{name: "no segment beyond the head", dir: "/abcdef", width: 3, want: "/abcdef"},
		{name: "home alone, unlimited", dir: "/home/u", home: "/home/u", width: 0, want: "~"},
		{name: "home alone, one column", dir: "/home/u", home: "/home/u", width: 1, want: "~"},
		{name: "fallback not shorter than the heading", dir: "/home/u/abcdef", home: "/home/u", width: 3, want: "~/abcdef"},
		{name: "fallback shorter than the heading", dir: "/Users/x", width: 3, want: "…/x"},
		// Spelled `/srv/x/a\x1bb/last` is 18 runes, the raw path 15.
		{name: "escaped middle segment counts toward the width", dir: "/srv/x/a\x1bb/last", width: 16, want: "/srv/…/last"},
		// Spelled `/srv/x/y/la\nst` is 15 runes, the raw path 14.
		{name: "escaped last segment counts toward the width", dir: "/srv/x/y/la\nst", width: 14, want: `/srv/…/la\nst`},
		{name: "escaped last segment is never cut", dir: "/srv/x/y/la\nst", width: 5, want: `…/la\nst`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := serversOnly(serverlist.Server{ID: idA, PID: 1, State: "ready", ContentDir: tt.dir})

			got := renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: tt.home, Width: tt.width})

			assert.Equal(t, emptyCompactServers+tt.want+"\n"+
				"  1    ready  -        -        -        -       aaaaaaaaaaaa\n", got)
		})
	}
}

// Stale servers are no rows and do not offer a Web UI; stale UNAVAILABLE
// entries are no rows; the summary counts the distinct stale identities of
// both.
func TestRenderTable_CompactSummarisesStaleSockets(t *testing.T) {
	result := serverlist.Result{
		Selection: serverlist.Selection{Servers: true, Clients: true},
		Servers: []serverlist.Server{
			{ID: idA, PID: 1, State: "ready", ContentDir: "/srv/a"},
			{ID: idB, State: sharedserver.ProbeStale, ContentDir: "/srv/a", UIURL: "http://127.0.0.1:9/"},
			{ID: idC, PID: 3, State: "ready", ContentDir: "/srv/a"},
			{ID: repeatID("d"), State: sharedserver.ProbeStale},
		},
		Clients: []serverlist.Client{},
		Unavailable: []serverlist.Unavailable{
			{ServerID: idB, Section: serverlist.SectionClients, Reason: serverlist.ReasonStale},
			{ServerID: repeatID("e"), Section: serverlist.SectionClients, Reason: serverlist.ReasonStale},
			{ServerID: idC, PID: 3, Section: serverlist.SectionClients, Reason: serverlist.ReasonNotReported},
		},
	}

	got := renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t)})

	assert.Equal(t, `SERVERS
  PID  STATE  CLIENTS  STARTED  VERSION  WEB UI  ID
/srv/a
  1    ready  -        -        -        -       aaaaaaaaaaaa
  3    ready  -        -        -        -       cccccccccccc

CLIENTS
SESSION  PROXY PID  MCP HOST  ATTACHED  SERVER PID  ID

UNAVAILABLE
PID  ID            SECTION  REASON
3    cccccccccccc  clients  not_reported

3 stale sockets are not shown; --no-trunc lists them.
`, got)
}

// Without the servers selected, the stale sockets are the stale UNAVAILABLE
// entries, and an UNAVAILABLE block left without a row is omitted.
func TestRenderTable_CompactSummarisesStaleSocketsWithoutServers(t *testing.T) {
	result := serverlist.Result{
		Selection: serverlist.Selection{Clients: true, Settings: true},
		Clients:   []serverlist.Client{{ServerID: idA, ServerPID: 1, SessionID: "s"}},
		Settings:  []serverlist.ServerSettings{},
		Unavailable: []serverlist.Unavailable{
			{ServerID: idB, Section: serverlist.SectionClients, Reason: serverlist.ReasonStale},
			{ServerID: idB, Section: serverlist.SectionSettings, Reason: serverlist.ReasonStale},
			{ServerID: idC, Section: serverlist.SectionClients, Reason: serverlist.ReasonStale},
		},
	}

	got := renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t)})

	assert.Equal(t, `CLIENTS
SESSION  PROXY PID  MCP HOST  ATTACHED  SERVER PID  ID
s        -          -         -         1           aaaaaaaaaaaa

SETTINGS
PID  ID  KEY  VALUE

2 stale sockets are not shown; --no-trunc lists them.
`, got)
}

// With only stale servers, SERVERS is its title and header and there is no
// WEB UI block.
func TestRenderTable_CompactOnlyStaleServers(t *testing.T) {
	probes := []sharedserver.Probe{{Identity: idA, State: sharedserver.ProbeStale}}

	got := renderCompact(t, serverlist.Build(probes, serverlist.Selection{Servers: true}), serverlist.TableOptions{Now: fixedNow(t), Width: 20})

	assert.Equal(t, emptyCompactServers+"\n"+oneStaleSummary+"\n", got)
}

// With no shared server at all there is nothing stale to summarise.
func TestRenderTable_CompactNoServers(t *testing.T) {
	got := renderCompact(t, serverlist.Build(nil, selectAll), serverlist.TableOptions{Now: fixedNow(t)})

	assert.Equal(t, emptyCompactServers+`
CLIENTS
SESSION  PROXY PID  MCP HOST  ATTACHED  SERVER PID  ID

SETTINGS
PID  ID  KEY  VALUE
`, got)
}

// A URL is never shortened, whatever the width.
func TestRenderTable_CompactWebUIURLIsPrintedWhole(t *testing.T) {
	result := serversOnly(serverlist.Server{ID: idA, PID: 1, State: "ready", ContentDir: "/a", UIURL: "http://127.0.0.1:53817/a/rather/long/path/"})

	got := renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t), Width: 10})

	assert.Equal(t, emptyCompactServers+`/a
  1    ready  -        -        -        yes     aaaaaaaaaaaa

WEB UI
PID  ID            URL
1    aaaaaaaaaaaa  http://127.0.0.1:53817/a/rather/long/path/
`, got)
}
