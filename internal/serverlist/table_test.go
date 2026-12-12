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
)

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

func TestRenderTable_NotFullGolden(t *testing.T) {
	opts := serverlist.TableOptions{Now: fixedNow(t), Home: "/home/u"}

	got := renderTable(t, serverlist.Build(sampleProbes(t), serverlist.Selection{}), opts)

	assert.Equal(t, `SERVERS
PID  STATE  CLIENTS  STARTED  VERSION  WEB UI                     LIVE VIEWERS  LOG PATH      ID            CONTENT DIR
101  ready  2        6m ago   1.4.0    http://127.0.0.1:5000/ui/  yes           ~/logs/a.log  aaaaaaaaaaaa  ~/docs
-    stale  -        -        -        -                          -             -             bbbbbbbbbbbb  -
303  ready  -        -        -        -                          -             -             cccccccccccc  -

CLIENTS
SESSION  PROXY PID  MCP HOST         ATTACHED  SERVER PID  ID
s-2      202        claude-code 2.0  1m ago    101         aaaaaaaaaaaa
s-1      -          -                -         101         aaaaaaaaaaaa

UNAVAILABLE
PID  ID            SECTION  REASON
-    bbbbbbbbbbbb  clients  stale
303  cccccccccccc  clients  not_reported
`, got)
}

func TestRenderTable_NotFullSettingsGolden(t *testing.T) {
	probe := readyProbe(idA, 101, "")
	probe.Status.Settings = map[string]any{
		"uri_scheme": "acdc", "cross_ref": false, "search.in_memory": true, "search.max_results": 10,
		"ui.max_results": float64(20), "search.path_boost": 1.25, "search.content_boost": float64(1), "shared_server.linger": "30s",
	}

	got := renderTable(t, serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{Settings: true}), serverlist.TableOptions{Now: fixedNow(t)})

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

UNAVAILABLE
PID  ID  SECTION  REASON
`, got)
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
		for _, opts := range []serverlist.TableOptions{fullOptions(t), {Now: fixedNow(t), Width: 40, Home: "/home/u"}} {
			got := renderTable(t, serverlist.Build(nil, tt.sel), opts)

			assert.Equal(t, strings.Join(tt.want, "\n"), got, "selection %+v, options %+v", tt.sel, opts)
		}
	}
}

func TestRenderTable_BlocksFollowTheSelection(t *testing.T) {
	headers := map[string][]string{"SERVERS": serversHeader, "CLIENTS": clientsHeader, "SETTINGS": settingsHeader, "UNAVAILABLE": unavailableHeader}
	for _, sel := range allSelections {
		for _, opts := range []serverlist.TableOptions{fullOptions(t), {Now: fixedNow(t)}} {
			blocks := parseTable(t, renderTable(t, serverlist.Build(sampleProbes(t), sel), opts))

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

			blocks := parseTable(t, renderTable(t, serverlist.Build(probes, selectAll), serverlist.TableOptions{Now: fixedNow(t)}))

			assert.Equal(t, []string{first[:tt.want], second[:tt.want]}, tableColumn(t, blocks, "SERVERS", "ID"))
			assert.Equal(t, []string{first[:tt.want], second[:tt.want]}, tableColumn(t, blocks, "SETTINGS", "ID"))
		})
	}
}

// The identities that must stay distinct are those of the whole result, not
// of one block: here one appears only under CLIENTS and the other only
// under UNAVAILABLE.
func TestRenderTable_ShortIDIsUniqueAcrossTheBlocks(t *testing.T) {
	attached, stale, probes := twoServersSharing(14)
	probes[0].Status.Clients = []sharedserver.StatusClient{{SessionID: "s"}}
	probes[1] = sharedserver.Probe{Identity: stale, State: sharedserver.ProbeStale}

	blocks := parseTable(t, renderTable(t, serverlist.Build(probes, serverlist.Selection{Clients: true}), serverlist.TableOptions{Now: fixedNow(t)}))

	assert.Equal(t, []string{attached[:15]}, tableColumn(t, blocks, "CLIENTS", "ID"))
	assert.Equal(t, []string{stale[:15]}, tableColumn(t, blocks, "UNAVAILABLE", "ID"))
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

			blocks := parseTable(t, renderTable(t, result, serverlist.TableOptions{Now: now}))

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
			cells := func(opts serverlist.TableOptions) []string {
				blocks := parseTable(t, renderTable(t, result, opts))
				return slices.Concat(tableColumn(t, blocks, "SERVERS", "CONTENT DIR"), tableColumn(t, blocks, "SERVERS", "LOG PATH"))
			}

			assert.Equal(t, []string{tt.want, tt.want}, cells(serverlist.TableOptions{Now: fixedNow(t), Home: home}))
			assert.Equal(t, []string{tt.path, tt.path}, cells(serverlist.TableOptions{Now: fixedNow(t)}), "an empty home disables the abbreviation")
			assert.Equal(t, []string{tt.path, tt.path}, cells(serverlist.TableOptions{Full: true, Now: fixedNow(t), Home: home}), "full paths are complete")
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

// contentDirOffset returns the column at which the content directory cell
// starts in the line of text that ends with dir.
func contentDirOffset(t testing.TB, text, dir string) (line string, offset int) {
	t.Helper()
	for _, candidate := range strings.Split(text, "\n") {
		if before, found := strings.CutSuffix(candidate, dir); found {
			return candidate, utf8.RuneCountInString(before)
		}
	}
	t.Fatalf("no line ends with %q:\n%s", dir, text)
	return "", 0
}

func TestRenderTable_CutsTheContentDirOnTheLeftToFitTheWidth(t *testing.T) {
	result := truncationResult(t)
	untruncated := renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t)})
	row, offset := contentDirOffset(t, untruncated, longContentDir)
	fits := offset + len(longContentDir)
	tests := []struct {
		name  string
		width int
		// kept is how many trailing characters of the directory follow the
		// ellipsis; 0 means the directory is not cut.
		kept int
	}{
		{name: "unlimited", width: 0},
		{name: "wider than the row", width: fits + 10},
		{name: "exactly the row", width: fits},
		{name: "one column short", width: fits - 1, kept: len(longContentDir) - 2},
		{name: "twenty columns short", width: fits - 20, kept: len(longContentDir) - 21},
		{name: "room for the ellipsis and nine", width: offset + 10, kept: 9},
		{name: "room for the ellipsis and eight", width: offset + 9, kept: 8},
		{name: "room for less than eight", width: offset + 5, kept: 8},
		{name: "narrower than the other columns", width: offset - 3, kept: 8},
		{name: "one column", width: 1, kept: 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t), Width: tt.width})

			want := untruncated
			if tt.kept > 0 {
				cut := row[:len(row)-len(longContentDir)] + "…" + longContentDir[len(longContentDir)-tt.kept:]
				want = strings.Replace(untruncated, row, cut, 1)
				if tt.kept > 8 {
					assert.Equal(t, tt.width, utf8.RuneCountInString(cut), "the cut row fills the width exactly")
				}
			}
			assert.Equal(t, want, got, "only the content directory cell of the server row changes: not the header, not another block")
		})
	}
}

func TestRenderTable_CutsOnlyTheRowsThatAreTooWide(t *testing.T) {
	const shortContentDir = "/srv/a"
	result := serverlist.Build([]sharedserver.Probe{truncationProbe(t), readyProbe(repeatID("2"), 2, shortContentDir)}, serverlist.Selection{Servers: true})
	untruncated := renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t)})
	row, offset := contentDirOffset(t, untruncated, longContentDir)
	width := offset + 30

	got := renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t), Width: width})

	cut := row[:len(row)-len(longContentDir)] + "…" + longContentDir[len(longContentDir)-29:]
	assert.Equal(t, strings.Replace(untruncated, row, cut, 1), got)
	assert.Contains(t, got, "  "+shortContentDir+"\n")
}

func TestRenderTable_FullNeverCutsTheContentDir(t *testing.T) {
	result := truncationResult(t)

	narrow := renderTable(t, result, serverlist.TableOptions{Full: true, Now: fixedNow(t), Width: 30})

	assert.Equal(t, renderTable(t, result, serverlist.TableOptions{Full: true, Now: fixedNow(t)}), narrow)
	assert.Contains(t, narrow, longContentDir)
	assert.NotContains(t, narrow, "…")
}

// The width is compared with the row as it is spelled, so a directory that
// fits once its home is abbreviated is not cut.
func TestRenderTable_CutsTheContentDirAfterAbbreviatingHome(t *testing.T) {
	const home = "/srv/content/0123456789"
	abbreviated := "~" + strings.TrimPrefix(longContentDir, home)
	result := truncationResult(t)
	untruncated := renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: home})
	row, offset := contentDirOffset(t, untruncated, abbreviated)
	fits := offset + len(abbreviated)

	assert.Equal(t, untruncated, renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: home, Width: fits}))

	cut := row[:len(row)-len(abbreviated)] + "…" + abbreviated[6:]
	assert.Equal(t,
		strings.Replace(untruncated, row, cut, 1),
		renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: home, Width: fits - 5}))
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
	for name, opts := range map[string]serverlist.TableOptions{
		"full":     fullOptions(t),
		"not full": {Now: fixedNow(t), Home: "/home/u"},
	} {
		t.Run(name, func(t *testing.T) {
			got := renderTable(t, result, opts)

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
			for _, r := range got {
				if r != '\n' && !unicode.IsPrint(r) {
					t.Errorf("the table holds the non-printable rune %U:\n%q", r, got)
				}
			}
			blocks := parseTable(t, got)
			assert.Equal(t, []string{"SERVERS", "CLIENTS", "SETTINGS", "UNAVAILABLE"}, blockTitles(blocks))
			assert.Len(t, blocks[0].Rows, 1, "data must not break a row")
			assert.Len(t, blocks[1].Rows, 1, "data must not break a row")
			assert.Len(t, blocks[2].Rows, 2, "data must not break a row")
		})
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

// The spellings of the two table modes differ, the rows do not.
func TestRenderTable_BothModesHaveTheSameRows(t *testing.T) {
	for _, sel := range allSelections {
		result := serverlist.Build(propertyProbes(t), sel)
		full := parseTable(t, renderTable(t, result, fullOptions(t)))
		short := parseTable(t, renderTable(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: "/home/u", Width: 80}))

		require.Equal(t, blockTitles(full), blockTitles(short), "selection %+v", sel)
		for i := range full {
			assert.Equal(t, full[i].Header, short[i].Header)
			require.Len(t, short[i].Rows, len(full[i].Rows), "block %s of selection %+v", full[i].Title, sel)
			for _, id := range tableColumn(t, full, full[i].Title, "ID") {
				assert.Len(t, id, 32)
			}
			fullIDs, shortIDs := tableColumn(t, full, full[i].Title, "ID"), tableColumn(t, short, short[i].Title, "ID")
			for row := range fullIDs {
				assert.True(t, strings.HasPrefix(fullIDs[row], shortIDs[row]), "row %d of block %s: %q is not a prefix of %q", row, full[i].Title, shortIDs[row], fullIDs[row])
				assert.GreaterOrEqual(t, len(shortIDs[row]), 12)
			}
		}
	}
}
