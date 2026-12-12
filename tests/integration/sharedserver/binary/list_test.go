//go:build unix

package binary

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// listedLinger is the linger of a shared server a test lists and then lets
// expire: long enough to be listed several times, short enough to wait out.
const listedLinger = "2s"

type listedServer struct {
	ServerID    string     `json:"server_id"`
	PID         *int       `json:"pid"`
	State       string     `json:"state"`
	Version     *string    `json:"version"`
	StartedAt   *time.Time `json:"started_at"`
	ClientCount *int       `json:"client_count"`
	ViewersLive *bool      `json:"viewers_live"`
	UIURL       *string    `json:"ui_url"`
	LogPath     *string    `json:"log_path"`
	ContentDir  *string    `json:"content_dir"`
}

type listedClient struct {
	ServerID    string     `json:"server_id"`
	ServerPID   *int       `json:"server_pid"`
	SessionID   string     `json:"session_id"`
	ProxyPID    *int       `json:"proxy_pid"`
	HostName    *string    `json:"host_name"`
	HostVersion *string    `json:"host_version"`
	AttachedAt  *time.Time `json:"attached_at"`
}

type listedSettings struct {
	ServerID string         `json:"server_id"`
	PID      *int           `json:"pid"`
	Values   map[string]any `json:"values"`
}

type listedUnavailable struct {
	ServerID string `json:"server_id"`
	PID      *int   `json:"pid"`
	Section  string `json:"section"`
	Reason   string `json:"reason"`
}

// listing is one `list --format json` document; sections holds the
// top-level keys it has.
type listing struct {
	sections    []string
	Servers     []listedServer      `json:"servers"`
	Clients     []listedClient      `json:"clients"`
	Settings    []listedSettings    `json:"settings"`
	Unavailable []listedUnavailable `json:"unavailable"`
}

// runList runs the list command of the binary with args to its exit and
// returns its stdout, requiring exit code 0.
func runList(t *testing.T, env *testkit.BinaryEnv, deadline time.Time, args ...string) string {
	t.Helper()
	result := env.Run(t, deadline, append([]string{"list"}, args...)...)
	require.Equal(t, 0, result.ExitCode, "list %v; stdout:\n%s\nstderr:\n%s", args, result.Stdout, result.Stderr)
	return result.Stdout
}

func listJSON(t *testing.T, env *testkit.BinaryEnv, deadline time.Time, args ...string) listing {
	t.Helper()
	out := runList(t, env, deadline, append([]string{"--format", "json"}, args...)...)
	var doc listing
	require.NoError(t, json.Unmarshal([]byte(out), &doc), "list output:\n%s", out)
	var sections map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(out), &sections))
	for name := range sections {
		doc.sections = append(doc.sections, name)
	}
	slices.Sort(doc.sections)
	return doc
}

// listedBlock is one block of the table `list` prints.
type listedBlock struct {
	title  string
	header []string
	rows   [][]string
}

var listedCellSeparator = regexp.MustCompile(` {2,}`)

func listTable(t *testing.T, env *testkit.BinaryEnv, deadline time.Time, args ...string) []listedBlock {
	t.Helper()
	out := runList(t, env, deadline, args...)
	require.True(t, strings.HasSuffix(out, "\n"), "list output:\n%q", out)
	var blocks []listedBlock
	for _, chunk := range strings.Split(strings.TrimSuffix(out, "\n"), "\n\n") {
		lines := strings.Split(chunk, "\n")
		require.GreaterOrEqual(t, len(lines), 2, "a block is a title line and a header row:\n%s", out)
		block := listedBlock{title: lines[0], header: listedCellSeparator.Split(strings.TrimRight(lines[1], " "), -1)}
		for _, line := range lines[2:] {
			cells := listedCellSeparator.Split(strings.TrimRight(line, " "), -1)
			require.Len(t, cells, len(block.header), "row %q of block %s", line, block.title)
			block.rows = append(block.rows, cells)
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// cells returns the cells under header of the block titled title.
func cells(t *testing.T, blocks []listedBlock, title, header string) []string {
	t.Helper()
	for _, block := range blocks {
		if block.title != title {
			continue
		}
		column := slices.Index(block.header, header)
		require.GreaterOrEqual(t, column, 0, "block %s has no column %q: %v", title, header, block.header)
		values := []string{}
		for _, row := range block.rows {
			values = append(values, row[column])
		}
		return values
	}
	require.Failf(t, "missing block", "no block %s", title)
	return nil
}

func blockTitles(blocks []listedBlock) []string {
	var titles []string
	for _, block := range blocks {
		titles = append(titles, block.title)
	}
	return titles
}

func resolvedPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	return resolved
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func ptr[T any](v T) *T { return &v }

func TestBinary_ListShowsARunningSharedServerAndItsAttachedSessions(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	beforeStart := time.Now().Add(-time.Second)
	s := startAttachedSession(t, deadline)
	second := s.env.Start(t, s.args...)
	handshake(t, second, deadline)
	secondSession, _ := awaitIsolatedAttach(t, s.env, second, deadline)
	require.Equal(t, s.owned.PID(), awaitServerRun(t, s.logPath, "attached:"+secondSession, deadline).PID)
	id := s.endpoints.Identity(s.args)

	doc := listJSON(t, s.env, deadline)

	assert.Equal(t, []string{"clients", "servers", "unavailable"}, doc.sections)
	require.Len(t, doc.Servers, 1)
	server := doc.Servers[0]
	assert.Equal(t, id, server.ServerID)
	assert.Equal(t, ptr(s.owned.PID()), server.PID, "the PID is the real process ID of the shared server")
	assert.Equal(t, "ready", server.State)
	assert.Equal(t, ptr("dev"), server.Version)
	assert.Equal(t, ptr(2), server.ClientCount)
	assert.Equal(t, ptr(false), server.ViewersLive)
	assert.Nil(t, server.UIURL, "no Web UI is running")
	assert.Equal(t, ptr(s.logPath), server.LogPath)
	assert.Equal(t, ptr(resolvedPath(t, s.contentDir)), server.ContentDir)
	require.NotNil(t, server.StartedAt)
	assert.WithinRange(t, *server.StartedAt, beforeStart, time.Now().Add(time.Second))

	require.Len(t, doc.Clients, 2)
	proxies := map[string]int{s.session: s.launch.PID(), secondSession: second.PID()}
	listed := map[string]int{}
	for _, client := range doc.Clients {
		assert.Equal(t, id, client.ServerID)
		assert.Equal(t, ptr(s.owned.PID()), client.ServerPID)
		assert.Equal(t, ptr("binary-tier"), client.HostName, "the MCP host name of the initialize request")
		assert.Equal(t, ptr("1.0"), client.HostVersion)
		require.NotNil(t, client.AttachedAt)
		assert.WithinRange(t, *client.AttachedAt, *server.StartedAt, time.Now().Add(time.Second))
		require.NotNil(t, client.ProxyPID)
		listed[client.SessionID] = *client.ProxyPID
	}
	assert.Equal(t, proxies, listed, "one client per attached session, with the PID of its session proxy")
	assert.Equal(t, []string{s.session, secondSession}, []string{doc.Clients[0].SessionID, doc.Clients[1].SessionID}, "clients are in attach order")
	assert.Empty(t, doc.Unavailable)

	endSession(t, second, deadline)
	endSession(t, s.launch, deadline)
}

func TestBinary_ListSelectsTheSameSectionsAsATableAndAsJSON(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	s := startAttachedSession(t, deadline)
	id := s.endpoints.Identity(s.args)
	pid := strconv.Itoa(s.owned.PID())
	tests := []struct {
		args   []string
		keys   []string
		titles []string
	}{
		{args: nil, keys: []string{"clients", "servers", "unavailable"}, titles: []string{"SERVERS", "CLIENTS", "UNAVAILABLE"}},
		{args: []string{"--servers"}, keys: []string{"servers", "unavailable"}, titles: []string{"SERVERS", "UNAVAILABLE"}},
		{args: []string{"--clients"}, keys: []string{"clients", "unavailable"}, titles: []string{"CLIENTS", "UNAVAILABLE"}},
		{args: []string{"--settings"}, keys: []string{"settings", "unavailable"}, titles: []string{"SETTINGS", "UNAVAILABLE"}},
		{args: []string{"--servers", "--clients"}, keys: []string{"clients", "servers", "unavailable"}, titles: []string{"SERVERS", "CLIENTS", "UNAVAILABLE"}},
		{args: []string{"--settings", "--servers"}, keys: []string{"servers", "settings", "unavailable"}, titles: []string{"SERVERS", "SETTINGS", "UNAVAILABLE"}},
		{args: []string{"--settings", "--clients"}, keys: []string{"clients", "settings", "unavailable"}, titles: []string{"CLIENTS", "SETTINGS", "UNAVAILABLE"}},
		{args: []string{"--servers", "--clients", "--settings"}, keys: []string{"clients", "servers", "settings", "unavailable"}, titles: []string{"SERVERS", "CLIENTS", "SETTINGS", "UNAVAILABLE"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			doc := listJSON(t, s.env, deadline, tt.args...)
			blocks := listTable(t, s.env, deadline, tt.args...)

			assert.Equal(t, tt.keys, doc.sections)
			assert.Equal(t, tt.titles, blockTitles(blocks))
			assert.Empty(t, doc.Unavailable)
			assert.Empty(t, cells(t, blocks, "UNAVAILABLE", "ID"))
			if slices.Contains(tt.keys, "servers") {
				require.Len(t, doc.Servers, 1)
				// Stdout is a pipe, so the table has the full spellings.
				assert.Equal(t, []string{id}, cells(t, blocks, "SERVERS", "ID"))
				assert.Equal(t, []string{pid}, cells(t, blocks, "SERVERS", "PID"))
				assert.Equal(t, []string{"ready"}, cells(t, blocks, "SERVERS", "STATE"))
				assert.Equal(t, []string{"1"}, cells(t, blocks, "SERVERS", "CLIENTS"))
				assert.Equal(t, []string{resolvedPath(t, s.contentDir)}, cells(t, blocks, "SERVERS", "CONTENT DIR"))
				assert.Equal(t, []string{doc.Servers[0].StartedAt.UTC().Format(time.RFC3339)}, cells(t, blocks, "SERVERS", "STARTED"))
			}
			if slices.Contains(tt.keys, "clients") {
				require.Len(t, doc.Clients, 1)
				assert.Equal(t, []string{s.session}, cells(t, blocks, "CLIENTS", "SESSION"))
				assert.Equal(t, []string{strconv.Itoa(s.launch.PID())}, cells(t, blocks, "CLIENTS", "PROXY PID"))
				assert.Equal(t, []string{"binary-tier 1.0"}, cells(t, blocks, "CLIENTS", "MCP HOST"))
				assert.Equal(t, []string{pid}, cells(t, blocks, "CLIENTS", "SERVER PID"))
				assert.Equal(t, []string{id}, cells(t, blocks, "CLIENTS", "ID"))
			}
			if slices.Contains(tt.keys, "settings") {
				require.Len(t, doc.Settings, 1)
				assert.Equal(t, id, doc.Settings[0].ServerID)
				assert.Equal(t, ptr(s.owned.PID()), doc.Settings[0].PID)
				assert.Equal(t, map[string]any{
					"content_dir":           resolvedPath(t, s.contentDir),
					"uri_scheme":            "acdc",
					"cross_ref":             false,
					"search.max_results":    float64(10),
					"search.in_memory":      true,
					"search.keywords_boost": 3.0,
					"search.heading_boost":  2.5,
					"search.title_boost":    2.0,
					"search.path_boost":     1.25,
					"search.content_boost":  1.0,
					"search.result_mode":    "references",
					"shared_server.linger":  "1m0s",
				}, doc.Settings[0].Values, "the reported settings are those of the shared server, and nothing else")
				assert.Equal(t, []string{
					"content_dir", "cross_ref", "search.content_boost", "search.heading_boost", "search.in_memory",
					"search.keywords_boost", "search.max_results", "search.path_boost", "search.result_mode",
					"search.title_boost", "shared_server.linger", "uri_scheme",
				}, cells(t, blocks, "SETTINGS", "KEY"))
				assert.Equal(t, []string{
					resolvedPath(t, s.contentDir), "false", "1", "2.5", "true", "3", "10", "1.25", "references", "2", "1m0s", "acdc",
				}, cells(t, blocks, "SETTINGS", "VALUE"))
			}
		})
	}
	endSession(t, s.launch, deadline)
}

func TestBinary_ListReportsNoCredentials(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	env.Setenv("ACDC_MCP_AUTH_TYPE=apikey", "ACDC_MCP_AUTH_API_KEYS=sentinel-api-key-1,sentinel-api-key-2")
	launch := env.Start(t, sharedLaunchArgs(testkit.CreateTestContentDir(t, nil), "--shared-server-linger", listedLinger)...)
	handshake(t, launch, deadline)
	awaitIsolatedAttach(t, env, launch, deadline)

	for _, args := range [][]string{{"--servers", "--clients", "--settings"}, {"--servers", "--clients", "--settings", "--format", "json"}} {
		out := runList(t, env, deadline, args...)

		assert.Contains(t, out, "shared_server.linger", "precondition: the settings are listed")
		assert.NotContains(t, out, "sentinel")
		assert.NotContains(t, out, "apikey")
	}
	endSession(t, launch, deadline)
}

func TestBinary_ListWithNoEndpointDirectoryPrintsEmptySectionsAndCreatesNothing(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)

	doc := listJSON(t, env, deadline, "--servers", "--clients", "--settings")
	blocks := listTable(t, env, deadline)

	assert.Equal(t, []string{"clients", "servers", "settings", "unavailable"}, doc.sections)
	assert.Empty(t, doc.Servers)
	assert.Empty(t, doc.Clients)
	assert.Empty(t, doc.Settings)
	assert.Empty(t, doc.Unavailable)
	assert.Equal(t, []string{"SERVERS", "CLIENTS", "UNAVAILABLE"}, blockTitles(blocks))
	requireAbsent(t, env.EndpointDir())
	requireAbsent(t, env.LogDir())
}

// leaveStaleSocket binds the socket of id in the endpoint directory of env
// and closes its listener without removing the socket file, as a shared
// server that was killed leaves it.
func leaveStaleSocket(t *testing.T, env *testkit.BinaryEnv, id string) {
	t.Helper()
	socket, err := env.EndpointHarness(t).Endpoint().SocketPath(id)
	require.NoError(t, err)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	require.NoError(t, err)
	listener.SetUnlinkOnClose(false)
	require.NoError(t, listener.Close())
	require.FileExists(t, socket)
}

func TestBinary_ListShowsAStaleSocketAndLeavesTheEndpointDirectoryAsItIs(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	id := strings.Repeat("0a", 16)
	leaveStaleSocket(t, env, id)
	before := dirEntries(t, env.EndpointDir())
	require.Equal(t, []string{id + ".sock"}, before)

	doc := listJSON(t, env, deadline, "--servers", "--clients", "--settings")
	blocks := listTable(t, env, deadline, "--servers", "--clients", "--settings")

	assert.Equal(t, []listedServer{{ServerID: id, State: "stale"}}, doc.Servers)
	assert.Empty(t, doc.Clients)
	assert.Empty(t, doc.Settings)
	assert.Equal(t, []listedUnavailable{
		{ServerID: id, Section: "clients", Reason: "stale"},
		{ServerID: id, Section: "settings", Reason: "stale"},
	}, doc.Unavailable)
	assert.Equal(t, []string{"stale"}, cells(t, blocks, "SERVERS", "STATE"))
	assert.Equal(t, []string{"-"}, cells(t, blocks, "SERVERS", "PID"))
	assert.Equal(t, []string{id}, cells(t, blocks, "SERVERS", "ID"))
	assert.Equal(t, []string{"clients", "settings"}, cells(t, blocks, "UNAVAILABLE", "SECTION"))
	assert.Equal(t, []string{"stale", "stale"}, cells(t, blocks, "UNAVAILABLE", "REASON"))
	assert.Equal(t, before, dirEntries(t, env.EndpointDir()), "list creates no lock file and removes no stale socket")
	requireAbsent(t, env.LogDir())
}

// The session ends and list keeps probing the shared server more often than
// its linger: a probe that counted as a session, or that restarted the
// linger, would keep the server running.
func TestBinary_ListDoesNotKeepASharedServerAlivePastItsLinger(t *testing.T) {
	deadline := time.Now().Add(binaryTestBudget)
	env := testkit.NewBinaryEnv(t, acdcBinary)
	launch := env.Start(t, sharedLaunchArgs(testkit.CreateTestContentDir(t, nil), "--shared-server-linger", listedLinger)...)
	handshake(t, launch, deadline)
	session, logPath := awaitIsolatedAttach(t, env, launch, deadline)
	run := awaitServerRun(t, logPath, "attached:"+session, deadline)
	attached := listJSON(t, env, deadline)
	require.Len(t, attached.Servers, 1)
	require.Equal(t, ptr(run.PID), attached.Servers[0].PID, "the listed PID is the one the shared server logs")
	entries := dirEntries(t, env.EndpointDir())

	endSession(t, launch, deadline)
	stopBy := time.Now().Add(30 * time.Second)
	lists := 0
	for !serverRunStopped(t, logPath, run.PID) {
		require.True(t, time.Now().Before(stopBy), "shared server %d still runs after %d lists, long past its %s linger", run.PID, lists, listedLinger)
		doc := listJSON(t, env, deadline)
		lists++
		require.LessOrEqual(t, len(doc.Servers), 1)
		assert.Empty(t, doc.Clients, "the session has ended, and a list is not a client")
		assert.Subset(t, entries, dirEntries(t, env.EndpointDir()), "list adds nothing to the endpoint directory")
	}

	assert.GreaterOrEqual(t, lists, 2, "the shared server was listed while it lingered")
	stopped := awaitServerStopped(t, logPath, run.PID, deadline)
	assert.False(t, stopped.LingerExpired.IsZero(), "the shared server stopped because its linger expired")
	assert.Equal(t, []string{"attached:" + session, "detached:" + session}, stopped.Sessions, "a list logs no attach entry")
	assert.Empty(t, listJSON(t, env, deadline).Servers)
}

func serverRunStopped(t *testing.T, logPath string, pid int) bool {
	t.Helper()
	runs, err := testkit.ReadServerRuns(logPath)
	require.NoError(t, err)
	return slices.ContainsFunc(runs, func(run testkit.ServerRun) bool { return run.PID == pid && !run.Stopped.IsZero() })
}
