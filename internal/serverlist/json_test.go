package serverlist_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/serverlist"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelection_Normalize(t *testing.T) {
	tests := []struct {
		name string
		sel  serverlist.Selection
		want serverlist.Selection
	}{
		{name: "none selects servers and clients", sel: serverlist.Selection{}, want: serverlist.Selection{Servers: true, Clients: true}},
		{name: "servers only", sel: serverlist.Selection{Servers: true}, want: serverlist.Selection{Servers: true}},
		{name: "clients only", sel: serverlist.Selection{Clients: true}, want: serverlist.Selection{Clients: true}},
		{name: "settings only", sel: serverlist.Selection{Settings: true}, want: serverlist.Selection{Settings: true}},
		{name: "servers and clients", sel: serverlist.Selection{Servers: true, Clients: true}, want: serverlist.Selection{Servers: true, Clients: true}},
		{name: "servers and settings", sel: serverlist.Selection{Servers: true, Settings: true}, want: serverlist.Selection{Servers: true, Settings: true}},
		{name: "clients and settings", sel: serverlist.Selection{Clients: true, Settings: true}, want: serverlist.Selection{Clients: true, Settings: true}},
		{name: "all", sel: selectAll, want: selectAll},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.sel.Normalize()

			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, got.Normalize(), "normalizing is idempotent")
		})
	}
}

func selectedSections(sel serverlist.Selection) []string {
	sel = sel.Normalize()
	keys := []string{}
	if sel.Servers {
		keys = append(keys, "servers")
	}
	if sel.Clients {
		keys = append(keys, "clients")
	}
	if sel.Settings {
		keys = append(keys, "settings")
	}
	return append(keys, "unavailable")
}

func TestRenderJSON_TopLevelKeysAreTheSelectedSectionsInOrderThenUnavailable(t *testing.T) {
	tests := []struct {
		name string
		sel  serverlist.Selection
		want []string
	}{
		{name: "none", sel: serverlist.Selection{}, want: []string{"servers", "clients", "unavailable"}},
		{name: "servers", sel: serverlist.Selection{Servers: true}, want: []string{"servers", "unavailable"}},
		{name: "clients", sel: serverlist.Selection{Clients: true}, want: []string{"clients", "unavailable"}},
		{name: "settings", sel: serverlist.Selection{Settings: true}, want: []string{"settings", "unavailable"}},
		{name: "servers and clients", sel: serverlist.Selection{Servers: true, Clients: true}, want: []string{"servers", "clients", "unavailable"}},
		{name: "servers and settings", sel: serverlist.Selection{Servers: true, Settings: true}, want: []string{"servers", "settings", "unavailable"}},
		{name: "clients and settings", sel: serverlist.Selection{Clients: true, Settings: true}, want: []string{"clients", "settings", "unavailable"}},
		{name: "all", sel: selectAll, want: []string{"servers", "clients", "settings", "unavailable"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for name, probes := range map[string][]sharedserver.Probe{"no probes": nil, "sample probes": sampleProbes(t)} {
				out := renderJSON(t, serverlist.Build(probes, tt.sel))

				assert.Equal(t, tt.want, objectKeys(t, out), "%s:\n%s", name, out)
			}
		})
	}
}

func TestRenderJSON_ASelectedEmptySectionIsAnEmptyArray(t *testing.T) {
	for _, sel := range allSelections {
		doc := buildDocument(t, nil, sel)

		for _, name := range selectedSections(sel) {
			assert.Equal(t, "[]", string(doc.sections[name]), "section %s of selection %+v:\n%s", name, sel, doc.raw)
		}
	}
}

func TestRenderJSON_IsOneDocumentIndentedByTwoSpacesWithATrailingNewline(t *testing.T) {
	for name, probes := range map[string][]sharedserver.Probe{"no probes": nil, "sample probes": sampleProbes(t)} {
		t.Run(name, func(t *testing.T) {
			out := renderJSON(t, serverlist.Build(probes, selectAll))

			var compact, indented bytes.Buffer
			require.NoError(t, json.Compact(&compact, out), "output:\n%s", out)
			require.NoError(t, json.Indent(&indented, compact.Bytes(), "", "  "))
			assert.Equal(t, indented.String()+"\n", string(out))
		})
	}
}

func TestRenderJSON_FullResult(t *testing.T) {
	out := renderJSON(t, serverlist.Build(sampleProbes(t), selectAll))

	assert.JSONEq(t, `{
		"servers": [
			{
				"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "pid": 101, "state": "ready", "version": "1.4.0",
				"started_at": "2025-06-01T10:00:00Z", "client_count": 2, "viewers_live": true,
				"ui_url": "http://127.0.0.1:5000/ui/", "log_path": "/home/u/logs/a.log", "content_dir": "/home/u/docs"
			},
			{
				"server_id": "bbbbbbbbbbbb2222bbbbbbbbbbbbbbbb", "pid": null, "state": "stale", "version": null,
				"started_at": null, "client_count": null, "viewers_live": null,
				"ui_url": null, "log_path": null, "content_dir": null
			},
			{
				"server_id": "cccccccccccc3333cccccccccccccccc", "pid": 303, "state": "ready", "version": null,
				"started_at": null, "client_count": null, "viewers_live": null,
				"ui_url": null, "log_path": null, "content_dir": null
			}
		],
		"clients": [
			{
				"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "server_pid": 101, "session_id": "s-2", "proxy_pid": 202,
				"host_name": "claude-code", "host_version": "2.0", "attached_at": "2025-06-01T10:05:00Z"
			},
			{
				"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "server_pid": 101, "session_id": "s-1", "proxy_pid": null,
				"host_name": null, "host_version": null, "attached_at": null
			}
		],
		"settings": [
			{
				"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "pid": 101,
				"values": {
					"content_dir": "/home/u/docs", "cross_ref": true, "search.max_results": 10,
					"search.title_boost": 2.5, "shared_server.linger": "30s"
				}
			}
		],
		"unavailable": [
			{"server_id": "bbbbbbbbbbbb2222bbbbbbbbbbbbbbbb", "pid": null, "section": "clients", "reason": "stale"},
			{"server_id": "bbbbbbbbbbbb2222bbbbbbbbbbbbbbbb", "pid": null, "section": "settings", "reason": "stale"},
			{"server_id": "cccccccccccc3333cccccccccccccccc", "pid": 303, "section": "clients", "reason": "not_reported"},
			{"server_id": "cccccccccccc3333cccccccccccccccc", "pid": 303, "section": "settings", "reason": "not_reported"}
		]
	}`, string(out))
}

func TestRenderJSON_RecordKeysAreInContractOrder(t *testing.T) {
	doc := buildDocument(t, sampleProbes(t), selectAll)
	tests := []struct {
		section string
		records int
		want    []string
	}{
		{section: "servers", records: 3, want: []string{"server_id", "pid", "state", "version", "started_at", "client_count", "viewers_live", "ui_url", "log_path", "content_dir"}},
		{section: "clients", records: 2, want: []string{"server_id", "server_pid", "session_id", "proxy_pid", "host_name", "host_version", "attached_at"}},
		{section: "settings", records: 1, want: []string{"server_id", "pid", "values"}},
		{section: "unavailable", records: 4, want: []string{"server_id", "pid", "section", "reason"}},
	}
	for _, tt := range tests {
		t.Run(tt.section, func(t *testing.T) {
			keys := recordKeys(t, doc.sections[tt.section])

			require.Len(t, keys, tt.records)
			for _, recordKeys := range keys {
				assert.Equal(t, tt.want, recordKeys)
			}
		})
	}
}

func TestRenderJSON_TimesAreUTC(t *testing.T) {
	probe := readyProbe(idA, 1, "/docs")
	probe.Status.StartedAt = at(t, "2025-06-01T12:00:00+02:00")
	probe.Status.Clients = []sharedserver.StatusClient{{SessionID: "s", AttachedAt: at(t, "2025-06-01T05:30:00-05:00")}}

	doc := buildDocument(t, []sharedserver.Probe{probe}, serverlist.Selection{})

	require.Len(t, doc.Servers, 1)
	assert.Equal(t, "2025-06-01T10:00:00Z", doc.Servers[0]["started_at"])
	require.Len(t, doc.Clients, 1)
	assert.Equal(t, "2025-06-01T10:30:00Z", doc.Clients[0]["attached_at"])
}

func TestRenderJSON_ClientCount(t *testing.T) {
	reported := readyProbe(idA, 1, "/a")
	reported.Status.Clients = []sharedserver.StatusClient{{SessionID: "1"}, {SessionID: "2"}, {SessionID: "3"}}
	none := readyProbe(idB, 2, "/b")
	notReported := readyProbe(idC, 3, "/c")
	notReported.Status.Clients = nil
	probes := []sharedserver.Probe{reported, none, notReported}

	// The count is the server's, whether or not the clients are listed.
	for _, sel := range []serverlist.Selection{{Servers: true}, {Servers: true, Clients: true}} {
		out := renderJSON(t, serverlist.Build(probes, sel))
		doc := parseDocument(t, out)

		require.Len(t, doc.Servers, 3)
		assert.Equal(t, float64(3), doc.Servers[0]["client_count"])
		assert.Equal(t, float64(0), doc.Servers[1]["client_count"], "no attached session is 0, not null:\n%s", out)
		assert.Nil(t, doc.Servers[2]["client_count"], "clients not reported is null, not 0:\n%s", out)
	}
}

func TestRenderJSON_ContentDirComesFromTheReportedSettings(t *testing.T) {
	tests := []struct {
		name     string
		settings map[string]any
		want     any
	}{
		{name: "string", settings: map[string]any{"content_dir": "/srv/docs"}, want: "/srv/docs"},
		{name: "not a string", settings: map[string]any{"content_dir": 42}, want: nil},
		{name: "missing key", settings: map[string]any{"cross_ref": true}, want: nil},
		{name: "empty settings", settings: map[string]any{}, want: nil},
		{name: "settings not reported", settings: nil, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe := readyProbe(idA, 1, "")
			probe.Status.Settings = tt.settings

			// The settings section does not have to be selected.
			doc := buildDocument(t, []sharedserver.Probe{probe}, serverlist.Selection{Servers: true})

			require.Len(t, doc.Servers, 1)
			assert.Equal(t, tt.want, doc.Servers[0]["content_dir"])
		})
	}
}

func TestRenderJSON_SettingsValuesKeepTheirNativeTypes(t *testing.T) {
	probe := readyProbe(idA, 7, "")
	probe.Status.Settings = map[string]any{
		"content_dir": "/srv/docs", "cross_ref": false, "search.in_memory": true,
		"search.max_results": 10, "ui.max_results": float64(20), "search.path_boost": 1.25, "shared_server.linger": "1m0s",
	}

	doc := buildDocument(t, []sharedserver.Probe{probe}, serverlist.Selection{Settings: true})

	require.Len(t, doc.Settings, 1)
	assert.JSONEq(t, `[{"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "pid": 7, "values": {
		"content_dir": "/srv/docs", "cross_ref": false, "search.in_memory": true,
		"search.max_results": 10, "ui.max_results": 20, "search.path_boost": 1.25, "shared_server.linger": "1m0s"
	}}]`, string(doc.sections["settings"]))
}

func TestRenderJSON_EmptyReportedSettingsAreARecordWithNoValues(t *testing.T) {
	probe := readyProbe(idA, 7, "")
	probe.Status.Settings = map[string]any{}

	doc := buildDocument(t, []sharedserver.Probe{probe}, serverlist.Selection{Settings: true})

	assert.JSONEq(t, `[{"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "pid": 7, "values": {}}]`, string(doc.sections["settings"]))
	assert.Empty(t, doc.Unavailable)
}

func TestRenderJSON_AnUnknownStatePassesThrough(t *testing.T) {
	probe := readyProbe(idA, 9, "/docs")
	probe.State, probe.Status.State = "draining", "draining"

	doc := buildDocument(t, []sharedserver.Probe{probe}, selectAll)

	require.Len(t, doc.Servers, 1)
	assert.Equal(t, "draining", doc.Servers[0]["state"])
	assert.Len(t, doc.Settings, 1)
	assert.Empty(t, doc.Unavailable, "a state does not make a reported section unavailable")
}

func TestRenderJSON_ABuildingServerIsListedWithWhatItReports(t *testing.T) {
	probe := readyProbe(idA, 9, "/docs")
	probe.State, probe.Status.State = sharedserver.ProbeBuilding, sharedserver.StatusBuilding

	doc := buildDocument(t, []sharedserver.Probe{probe}, selectAll)

	require.Len(t, doc.Servers, 1)
	assert.Equal(t, "building", doc.Servers[0]["state"])
	assert.Equal(t, float64(0), doc.Servers[0]["client_count"])
	assert.Empty(t, doc.Unavailable)
}

func unavailableEntry(id string, pid any, section, reason string) map[string]any {
	return map[string]any{"server_id": id, "pid": pid, "section": section, "reason": reason}
}

func TestRenderJSON_UnavailableReasons(t *testing.T) {
	notReported := func(clients, settings bool) sharedserver.Probe {
		probe := sharedserver.Probe{Identity: idA, State: sharedserver.ProbeReady, PID: 55, Status: &sharedserver.StatusLine{Identity: idA, State: sharedserver.StatusReady}}
		if clients {
			probe.Status.Clients = []sharedserver.StatusClient{}
		}
		if settings {
			probe.Status.Settings = map[string]any{}
		}
		return probe
	}
	pid := float64(55)
	tests := []struct {
		name         string
		probe        sharedserver.Probe
		wantState    string
		wantPID      any
		wantClients  string
		wantSettings string
	}{
		{name: "no status", probe: sharedserver.Probe{Identity: idA, State: sharedserver.ProbeNoStatus, PID: 55}, wantState: "no-status", wantPID: pid, wantClients: "no_status", wantSettings: "no_status"},
		{name: "stale", probe: sharedserver.Probe{Identity: idA, State: sharedserver.ProbeStale}, wantState: "stale", wantPID: nil, wantClients: "stale", wantSettings: "stale"},
		{name: "unreachable", probe: sharedserver.Probe{Identity: idA, State: sharedserver.ProbeUnreachable}, wantState: "unreachable", wantPID: nil, wantClients: "unreachable", wantSettings: "unreachable"},
		{name: "neither reported", probe: notReported(false, false), wantState: "ready", wantPID: pid, wantClients: "not_reported", wantSettings: "not_reported"},
		{name: "clients not reported", probe: notReported(false, true), wantState: "ready", wantPID: pid, wantClients: "not_reported"},
		{name: "settings not reported", probe: notReported(true, false), wantState: "ready", wantPID: pid, wantSettings: "not_reported"},
		{name: "both reported", probe: notReported(true, true), wantState: "ready", wantPID: pid},
	}
	for _, tt := range tests {
		for _, sel := range allSelections {
			t.Run(tt.name, func(t *testing.T) {
				normalized := sel.Normalize()
				want := []map[string]any{}
				if normalized.Clients && tt.wantClients != "" {
					want = append(want, unavailableEntry(idA, tt.wantPID, "clients", tt.wantClients))
				}
				if normalized.Settings && tt.wantSettings != "" {
					want = append(want, unavailableEntry(idA, tt.wantPID, "settings", tt.wantSettings))
				}

				doc := buildDocument(t, []sharedserver.Probe{tt.probe}, sel)

				assert.Equal(t, want, doc.Unavailable, "selection %+v:\n%s", sel, doc.raw)
				if normalized.Servers {
					require.Len(t, doc.Servers, 1)
					assert.Equal(t, tt.wantState, doc.Servers[0]["state"])
					assert.Equal(t, tt.wantPID, doc.Servers[0]["pid"])
				}
				if normalized.Clients {
					assert.Empty(t, doc.Clients)
				}
				if normalized.Settings && tt.wantSettings != "" {
					assert.Empty(t, doc.Settings, "a server without reported settings has no settings record")
				}
			})
		}
	}
}

func TestRenderJSON_UnavailableIsEmptyWithOnlyServersSelected(t *testing.T) {
	doc := buildDocument(t, sampleProbes(t), serverlist.Selection{Servers: true})

	assert.Len(t, doc.Servers, 3)
	assert.Equal(t, "[]", string(doc.sections["unavailable"]))
}

// orderingProbes returns servers whose result order is 3, 1, 2, 0, 4 by
// identity digit: content directory first, a server without one last, the
// identity breaking ties.
func orderingProbes(t testing.TB) []sharedserver.Probe {
	t.Helper()
	first := readyProbe(repeatID("3"), 30, "/a")
	first.Status.Clients = []sharedserver.StatusClient{
		{SessionID: "c", AttachedAt: at(t, "2025-06-01T10:00:02Z")},
		{SessionID: "a"},
		{SessionID: "z", AttachedAt: at(t, "2025-06-01T10:00:01Z")},
		{SessionID: "0"},
		{SessionID: "b", AttachedAt: at(t, "2025-06-01T10:00:01Z")},
	}
	second := readyProbe(repeatID("1"), 10, "/b")
	second.Status.Clients = []sharedserver.StatusClient{{SessionID: "B", AttachedAt: at(t, "2025-06-01T09:00:00Z")}}
	third := readyProbe(repeatID("2"), 20, "/b")
	third.Status.Clients = nil
	last := readyProbe(repeatID("4"), 40, "")
	last.Status.Clients = []sharedserver.StatusClient{{SessionID: "A", AttachedAt: at(t, "2025-06-01T08:00:00Z")}}
	stale := sharedserver.Probe{Identity: repeatID("0"), State: sharedserver.ProbeStale}
	return []sharedserver.Probe{stale, second, third, first, last}
}

func TestRenderJSON_ServersAreOrderedByContentDirThenIdentityWithUnknownLast(t *testing.T) {
	doc := buildDocument(t, orderingProbes(t), serverlist.Selection{Servers: true})

	assert.Equal(t, []string{repeatID("3"), repeatID("1"), repeatID("2"), repeatID("0"), repeatID("4")}, column(doc.Servers, "server_id"))
	assert.Equal(t, []string{"/a", "/b", "/b", "<null>", "<null>"}, column(doc.Servers, "content_dir"))
}

func TestRenderJSON_ClientsAreOrderedByServerThenAttachTimeThenSessionWithUnknownLast(t *testing.T) {
	// The order is the same whether or not the servers are listed.
	for _, sel := range []serverlist.Selection{{Clients: true}, {}, selectAll} {
		doc := buildDocument(t, orderingProbes(t), sel)

		assert.Equal(t, []string{"b", "z", "c", "0", "a", "B", "A"}, column(doc.Clients, "session_id"), "selection %+v", sel)
		assert.Equal(t, []string{
			repeatID("3"), repeatID("3"), repeatID("3"), repeatID("3"), repeatID("3"), repeatID("1"), repeatID("4"),
		}, column(doc.Clients, "server_id"), "selection %+v", sel)
	}
}

func TestRenderJSON_SettingsAreInServerOrder(t *testing.T) {
	for _, sel := range []serverlist.Selection{{Settings: true}, selectAll} {
		doc := buildDocument(t, orderingProbes(t), sel)

		assert.Equal(t, []string{repeatID("3"), repeatID("1"), repeatID("2")}, column(doc.Settings, "server_id"), "selection %+v", sel)
	}
}

func TestRenderJSON_UnavailableIsInServerOrderWithClientsBeforeSettings(t *testing.T) {
	doc := buildDocument(t, orderingProbes(t), serverlist.Selection{Clients: true, Settings: true})

	assert.Equal(t, []map[string]any{
		unavailableEntry(repeatID("2"), float64(20), "clients", "not_reported"),
		unavailableEntry(repeatID("0"), nil, "clients", "stale"),
		unavailableEntry(repeatID("0"), nil, "settings", "stale"),
		unavailableEntry(repeatID("4"), float64(40), "settings", "not_reported"),
	}, doc.Unavailable)
}

func TestBuild_DoesNotDependOnTheOrderOfTheProbes(t *testing.T) {
	probes := orderingProbes(t)
	reversed := orderingProbes(t)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}

	for _, sel := range allSelections {
		assert.Equal(t,
			string(renderJSON(t, serverlist.Build(probes, sel))),
			string(renderJSON(t, serverlist.Build(reversed, sel))), "selection %+v", sel)
	}
}

func TestBuild_NormalizesTheSelection(t *testing.T) {
	assert.Equal(t,
		string(renderJSON(t, serverlist.Build(sampleProbes(t), serverlist.Selection{Servers: true, Clients: true}))),
		string(renderJSON(t, serverlist.Build(sampleProbes(t), serverlist.Selection{}))))
}

func TestRenderJSON_ReturnsTheWriteError(t *testing.T) {
	err := serverlist.RenderJSON(failingWriter{}, serverlist.Build(sampleProbes(t), selectAll))

	require.ErrorIs(t, err, errWrite)
}

func TestRenderJSON_HasNoEscapeBytes(t *testing.T) {
	out := renderJSON(t, serverlist.Build(hostileProbes(t), selectAll))

	assert.NotContains(t, string(out), "\x1b")
	assert.True(t, json.Valid(out))
}
