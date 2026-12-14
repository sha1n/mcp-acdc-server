package serverlist_test

import (
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/serverlist"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noStatusProbe is a server that gave no status, with the start time and
// content dir its OS process has.
func noStatusProbe(t testing.TB, startedAt, contentDir string) sharedserver.Probe {
	t.Helper()
	probe := sharedserver.Probe{Identity: idA, State: sharedserver.ProbeNoStatus, PID: 55, ProcessContentDir: contentDir}
	if startedAt != "" {
		probe.ProcessStartedAt = *at(t, startedAt)
	}
	return probe
}

func TestBuild_ANoStatusServerHasTheStartTimeAndContentDirOfItsProcess(t *testing.T) {
	probe := noStatusProbe(t, "2025-06-01T12:00:00+02:00", "/srv/docs")

	result := serverlist.Build([]sharedserver.Probe{probe}, selectAll)

	assert.Equal(t, []serverlist.Server{{
		ID: idA, PID: 55, State: sharedserver.ProbeNoStatus,
		StartedAt: at(t, "2025-06-01T10:00:00Z"), ContentDir: "/srv/docs",
	}}, result.Servers)
	require.Len(t, result.Servers, 1)
	require.NotNil(t, result.Servers[0].StartedAt)
	assert.Equal(t, time.UTC, result.Servers[0].StartedAt.Location())
	assert.Equal(t, []serverlist.Unavailable{
		{ServerID: idA, PID: 55, Section: serverlist.SectionClients, Reason: serverlist.ReasonNoStatus},
		{ServerID: idA, PID: 55, Section: serverlist.SectionSettings, Reason: serverlist.ReasonNoStatus},
	}, result.Unavailable)
}

func TestRenderJSON_ANoStatusServerHasTheStartTimeAndContentDirOfItsProcess(t *testing.T) {
	probe := noStatusProbe(t, "2025-06-01T12:00:00+02:00", "/srv/docs")

	out := renderJSON(t, serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{}))

	assert.JSONEq(t, `{
		"servers": [
			{
				"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "pid": 55, "state": "no-status", "version": null,
				"started_at": "2025-06-01T10:00:00Z", "client_count": null, "viewers_live": null,
				"ui_url": null, "log_path": null, "content_dir": "/srv/docs"
			}
		],
		"clients": [],
		"unavailable": [
			{"server_id": "aaaaaaaaaaaa1111aaaaaaaaaaaaaaaa", "pid": 55, "section": "clients", "reason": "no_status"}
		]
	}`, string(out))
}

func TestRenderTable_ANoStatusServerHasTheStartTimeAndContentDirOfItsProcess(t *testing.T) {
	probe := noStatusProbe(t, "2025-06-01T12:00:00+02:00", "/home/u/docs")
	result := serverlist.Build([]sharedserver.Probe{probe}, serverlist.Selection{})

	full := parseTable(t, renderTable(t, result, fullOptions(t)))
	short := parseCompactTable(t, renderCompact(t, result, serverlist.TableOptions{Now: fixedNow(t), Home: "/home/u"}))

	assert.Equal(t, []string{"no-status"}, tableColumn(t, full, "SERVERS", "STATE"))
	assert.Equal(t, []string{"-"}, tableColumn(t, full, "SERVERS", "VERSION"))
	assert.Equal(t, []string{"2025-06-01T10:00:00Z"}, tableColumn(t, full, "SERVERS", "STARTED"))
	assert.Equal(t, []string{"/home/u/docs"}, tableColumn(t, full, "SERVERS", "CONTENT DIR"))
	assert.Equal(t, []string{"6m ago"}, tableColumn(t, short.Blocks, "SERVERS", "STARTED"))
	assert.Equal(t, []string{"~/docs"}, short.Groups, "the content dir is the heading of the server's group")
}

func TestRenderers_ANoStatusServerWithoutProcessInfoShowsItAsUnknown(t *testing.T) {
	tests := []struct {
		name           string
		probe          sharedserver.Probe
		wantStartedAt  any
		wantContentDir any
		wantStarted    string
		wantDir        string
	}{
		{name: "neither known", probe: noStatusProbe(t, "", ""), wantStarted: "-", wantDir: "-"},
		{name: "start time only", probe: noStatusProbe(t, "2025-06-01T10:00:00Z", ""), wantStartedAt: "2025-06-01T10:00:00Z", wantStarted: "2025-06-01T10:00:00Z", wantDir: "-"},
		{name: "content dir only", probe: noStatusProbe(t, "", "/srv/docs"), wantContentDir: "/srv/docs", wantStarted: "-", wantDir: "/srv/docs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := serverlist.Build([]sharedserver.Probe{tt.probe}, serverlist.Selection{Servers: true})

			doc := parseDocument(t, renderJSON(t, result))
			blocks := parseTable(t, renderTable(t, result, fullOptions(t)))

			require.Len(t, doc.Servers, 1)
			assert.Equal(t, tt.wantStartedAt, doc.Servers[0]["started_at"])
			assert.Equal(t, tt.wantContentDir, doc.Servers[0]["content_dir"])
			assert.Equal(t, []string{tt.wantStarted}, tableColumn(t, blocks, "SERVERS", "STARTED"))
			assert.Equal(t, []string{tt.wantDir}, tableColumn(t, blocks, "SERVERS", "CONTENT DIR"))
		})
	}
}

func TestBuild_AReportedStatusWinsOverTheProcessInfo(t *testing.T) {
	reported := readyProbe(idA, 55, "/srv/reported")
	reported.Status.StartedAt = at(t, "2025-06-01T09:00:00Z")
	reported.ProcessStartedAt = *at(t, "2025-06-01T08:00:00Z")
	reported.ProcessContentDir = "/srv/process"

	silent := readyProbe(idB, 66, "")
	silent.ProcessStartedAt = *at(t, "2025-06-01T08:00:00Z")
	silent.ProcessContentDir = "/srv/process"

	result := serverlist.Build([]sharedserver.Probe{reported, silent}, serverlist.Selection{Servers: true})

	require.Len(t, result.Servers, 2)
	assert.Equal(t, idA, result.Servers[0].ID)
	assert.Equal(t, at(t, "2025-06-01T09:00:00Z"), result.Servers[0].StartedAt)
	assert.Equal(t, "/srv/reported", result.Servers[0].ContentDir)
	assert.Equal(t, idB, result.Servers[1].ID)
	assert.Nil(t, result.Servers[1].StartedAt, "a status that omits the start time leaves it unknown")
	assert.Empty(t, result.Servers[1].ContentDir, "a status that omits the content dir leaves it unknown")
}

func TestBuild_ANoStatusServerIsOrderedByTheContentDirOfItsProcess(t *testing.T) {
	probes := []sharedserver.Probe{
		readyProbe(idA, 1, "/srv/b"),
		{Identity: idB, State: sharedserver.ProbeNoStatus, PID: 2, ProcessContentDir: "/srv/a"},
		{Identity: idC, State: sharedserver.ProbeNoStatus, PID: 3},
	}

	result := serverlist.Build(probes, serverlist.Selection{Servers: true})

	ids := []string{}
	for _, server := range result.Servers {
		ids = append(ids, server.ID)
	}
	assert.Equal(t, []string{idB, idA, idC}, ids)
}
