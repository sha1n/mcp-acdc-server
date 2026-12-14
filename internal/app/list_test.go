package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/serverlist"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	listTestEndpointDir = "/run/user/1000/acdc-mcp"
	listTestHome        = "/home/lister"
	listTestServerID    = "0123456789abcdef0123456789abcdef"
	listTestContentDir  = "/home/lister/work/projects/documentation/team-handbook/content"
)

var listTestNow = time.Date(2025, 6, 1, 10, 6, 0, 0, time.UTC)

// listTestProbes is one server whose table differs between the full and the
// short spellings in its identity, times and paths, and one stale socket.
func listTestProbes() []sharedserver.Probe {
	started := listTestNow.Add(-90 * time.Minute)
	attached := listTestNow.Add(-30 * time.Second)
	return []sharedserver.Probe{
		{Identity: listTestServerID, State: sharedserver.ProbeReady, PID: 4242, Status: &sharedserver.StatusLine{
			Identity:  listTestServerID,
			State:     sharedserver.StatusReady,
			Version:   "1.4.0",
			StartedAt: &started,
			LogPath:   "/home/lister/logs/server.log",
			Settings:  map[string]any{"content_dir": listTestContentDir, "cross_ref": true},
			Clients:   []sharedserver.StatusClient{{SessionID: "cafe0001", ProxyPID: 4343, HostName: "host", HostVersion: "1.0", AttachedAt: &attached}},
		}},
		{Identity: "ffffffffffffffffffffffffffffffff", State: sharedserver.ProbeStale},
	}
}

// listTestRun is one RunList with injected dependencies and what it observed.
type listTestRun struct {
	params     ListParams
	stdout     bytes.Buffer
	probedDirs []string
}

func newListTestRun(width int, isTerminal bool) *listTestRun {
	run := &listTestRun{}
	run.params = ListParams{
		EndpointDir: func() (string, error) { return listTestEndpointDir, nil },
		Probe: func(_ context.Context, dir string) ([]sharedserver.Probe, error) {
			run.probedDirs = append(run.probedDirs, dir)
			return listTestProbes(), nil
		},
		Stdout:   &run.stdout,
		Terminal: func() (int, bool) { return width, isTerminal },
		Now:      func() time.Time { return listTestNow },
		HomeDir:  func() string { return listTestHome },
	}
	return run
}

func listTestFlags(t *testing.T, args ...string) *pflag.FlagSet {
	t.Helper()
	flags := pflag.NewFlagSet("list", pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	RegisterListFlags(flags)
	require.NoError(t, flags.Parse(args))
	return flags
}

func listTestTable(t *testing.T, sel serverlist.Selection, opts serverlist.TableOptions) string {
	t.Helper()
	var want bytes.Buffer
	require.NoError(t, serverlist.RenderTable(&want, serverlist.Build(listTestProbes(), sel), opts))
	return want.String()
}

func listTestJSON(t *testing.T, sel serverlist.Selection) string {
	t.Helper()
	var want bytes.Buffer
	require.NoError(t, serverlist.RenderJSON(&want, serverlist.Build(listTestProbes(), sel)))
	return want.String()
}

var listTestFullOptions = serverlist.TableOptions{Full: true, Now: listTestNow, Home: listTestHome}

func TestRegisterListFlags_RegistersTheListFlags(t *testing.T) {
	flags := pflag.NewFlagSet("list", pflag.ContinueOnError)

	RegisterListFlags(flags)

	for _, name := range []string{"servers", "clients", "settings", "no-trunc"} {
		flag := flags.Lookup(name)
		require.NotNil(t, flag, "--%s", name)
		assert.Equal(t, "bool", flag.Value.Type(), "--%s", name)
		assert.Equal(t, "false", flag.DefValue, "--%s", name)
	}
	format := flags.Lookup("format")
	require.NotNil(t, format)
	assert.Equal(t, "string", format.Value.Type())
	assert.Equal(t, "table", format.DefValue)
	registered := 0
	flags.VisitAll(func(*pflag.Flag) { registered++ })
	assert.Equal(t, 5, registered, "list takes no settings flags")
}

func TestDefaultListParams_SetsEveryDependency(t *testing.T) {
	params := DefaultListParams()

	assert.NotNil(t, params.EndpointDir)
	assert.NotNil(t, params.Probe)
	assert.Same(t, os.Stdout, params.Stdout)
	assert.NotNil(t, params.Terminal)
	assert.NotNil(t, params.Now)
	assert.NotNil(t, params.HomeDir)
}

func TestRunList_Selection(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want serverlist.Selection
	}{
		{name: "default lists servers and clients", args: nil, want: serverlist.Selection{Servers: true, Clients: true}},
		{name: "servers", args: []string{"--servers"}, want: serverlist.Selection{Servers: true}},
		{name: "clients", args: []string{"--clients"}, want: serverlist.Selection{Clients: true}},
		{name: "settings", args: []string{"--settings"}, want: serverlist.Selection{Settings: true}},
		{name: "servers and settings", args: []string{"--servers", "--settings"}, want: serverlist.Selection{Servers: true, Settings: true}},
		{name: "clients and settings", args: []string{"--settings", "--clients"}, want: serverlist.Selection{Clients: true, Settings: true}},
		{name: "all", args: []string{"--servers", "--clients", "--settings"}, want: serverlist.Selection{Servers: true, Clients: true, Settings: true}},
		{name: "a filter set to false is not selected", args: []string{"--servers=false", "--settings"}, want: serverlist.Selection{Settings: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name+" as a table", func(t *testing.T) {
			run := newListTestRun(0, false)

			err := RunList(context.Background(), run.params, listTestFlags(t, tt.args...))

			require.NoError(t, err)
			assert.Equal(t, listTestTable(t, tt.want, listTestFullOptions), run.stdout.String())
		})
		t.Run(tt.name+" as json", func(t *testing.T) {
			run := newListTestRun(0, false)

			err := RunList(context.Background(), run.params, listTestFlags(t, append([]string{"--format", "json"}, tt.args...)...))

			require.NoError(t, err)
			assert.Equal(t, listTestJSON(t, tt.want), run.stdout.String())
		})
	}
}

func TestRunList_TableIsTheDefaultFormatAndMayBeNamed(t *testing.T) {
	run := newListTestRun(0, false)

	err := RunList(context.Background(), run.params, listTestFlags(t, "--format", "table"))

	require.NoError(t, err)
	assert.Equal(t, listTestTable(t, serverlist.Selection{}, listTestFullOptions), run.stdout.String())
}

func TestRunList_ProbesTheEndpointDirectoryOnce(t *testing.T) {
	for _, args := range [][]string{nil, {"--format", "json"}, {"--servers", "--clients", "--settings"}} {
		run := newListTestRun(0, false)

		require.NoError(t, RunList(context.Background(), run.params, listTestFlags(t, args...)))

		assert.Equal(t, []string{listTestEndpointDir}, run.probedDirs, "args %v", args)
	}
}

func TestRunList_PassesItsContextToTheProbe(t *testing.T) {
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "list")
	run := newListTestRun(0, false)
	var got any
	run.params.Probe = func(ctx context.Context, _ string) ([]sharedserver.Probe, error) {
		got = ctx.Value(contextKey{})
		return nil, nil
	}

	require.NoError(t, RunList(ctx, run.params, listTestFlags(t)))

	assert.Equal(t, "list", got)
}

func TestRunList_TableSpelling(t *testing.T) {
	// Narrower than the content directory heading, ~/work/projects/documentation/team-handbook/content
	// (51 columns), so only the terminal width shortens it in the middle.
	const width = 30
	short := serverlist.TableOptions{Width: width, Now: listTestNow, Home: listTestHome}
	require.Contains(t, listTestTable(t, serverlist.Selection{}, short), "\n~/…/team-handbook/content\n", "precondition: the width shortens the content directory heading")
	require.Contains(t, listTestTable(t, serverlist.Selection{}, serverlist.TableOptions{Now: listTestNow, Home: listTestHome}), "\n~/work/projects/documentation/team-handbook/content\n", "precondition: without a width the heading is whole")
	require.Contains(t, listTestTable(t, serverlist.Selection{}, short), "1h ago", "precondition: ages are relative to the injected time")
	tests := []struct {
		name       string
		args       []string
		width      int
		isTerminal bool
		want       serverlist.TableOptions
	}{
		{name: "a terminal gets the short spelling at its width", width: width, isTerminal: true, want: short},
		{name: "a terminal of unknown width is not cut", width: 0, isTerminal: true, want: serverlist.TableOptions{Now: listTestNow, Home: listTestHome}},
		{name: "not a terminal gets the full spelling", width: 0, isTerminal: false, want: listTestFullOptions},
		{name: "not a terminal ignores a reported width", width: width, isTerminal: false, want: listTestFullOptions},
		{name: "no-trunc on a terminal gets the full spelling", args: []string{"--no-trunc"}, width: width, isTerminal: true, want: listTestFullOptions},
		{name: "no-trunc off a terminal gets the full spelling", args: []string{"--no-trunc"}, width: 0, isTerminal: false, want: listTestFullOptions},
		{name: "no-trunc set to false keeps the short spelling", args: []string{"--no-trunc=false"}, width: width, isTerminal: true, want: short},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := newListTestRun(tt.width, tt.isTerminal)

			err := RunList(context.Background(), run.params, listTestFlags(t, tt.args...))

			require.NoError(t, err)
			assert.Equal(t, listTestTable(t, serverlist.Selection{}, tt.want), run.stdout.String())
		})
	}
}

func TestRunList_JSONIsTheSameOnATerminal(t *testing.T) {
	for _, args := range [][]string{{"--format", "json"}, {"--format", "json", "--no-trunc"}} {
		run := newListTestRun(40, true)

		require.NoError(t, RunList(context.Background(), run.params, listTestFlags(t, args...)))

		assert.Equal(t, listTestJSON(t, serverlist.Selection{}), run.stdout.String(), "args %v", args)
	}
}

func TestRunList_NoServersIsACompletedScan(t *testing.T) {
	for name, probes := range map[string][]sharedserver.Probe{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			run := newListTestRun(0, false)
			run.params.Probe = func(context.Context, string) ([]sharedserver.Probe, error) { return probes, nil }

			require.NoError(t, RunList(context.Background(), run.params, listTestFlags(t, "--format", "json")))

			assert.JSONEq(t, `{"servers": [], "clients": [], "unavailable": []}`, run.stdout.String())
		})
	}
}

func TestRunList_UnknownFormatFailsWithNothingOnStdout(t *testing.T) {
	for _, format := range []string{"nope", "yaml"} {
		t.Run(format, func(t *testing.T) {
			run := newListTestRun(0, false)

			err := RunList(context.Background(), run.params, listTestFlags(t, "--format", format))

			require.EqualError(t, err, `unknown format "`+format+`": must be table or json`)
			assert.Empty(t, run.stdout.String())
		})
	}
}

func TestRunList_ReturnsTheEndpointDirectoryError(t *testing.T) {
	errUnsupported := errors.New("shared server is not supported on windows")
	for _, args := range [][]string{nil, {"--format", "json"}} {
		run := newListTestRun(0, false)
		run.params.EndpointDir = func() (string, error) { return "", errUnsupported }

		err := RunList(context.Background(), run.params, listTestFlags(t, args...))

		require.ErrorIs(t, err, errUnsupported)
		assert.Contains(t, err.Error(), "shared server is not supported on windows")
		assert.Empty(t, run.probedDirs, "nothing is probed without an endpoint directory")
		assert.Empty(t, run.stdout.String())
	}
}

func TestRunList_ReturnsTheProbeError(t *testing.T) {
	errUnsafe := errors.New("endpoint directory has mode 0755")
	for _, args := range [][]string{nil, {"--format", "json"}} {
		run := newListTestRun(0, false)
		run.params.Probe = func(context.Context, string) ([]sharedserver.Probe, error) { return nil, errUnsafe }

		err := RunList(context.Background(), run.params, listTestFlags(t, args...))

		require.ErrorIs(t, err, errUnsafe)
		assert.Empty(t, run.stdout.String())
	}
}

var errListTestWrite = errors.New("broken pipe")

type listTestFailingWriter struct{}

func (listTestFailingWriter) Write([]byte) (int, error) { return 0, errListTestWrite }

func TestRunList_ReturnsTheWriteError(t *testing.T) {
	for _, args := range [][]string{nil, {"--format", "json"}} {
		run := newListTestRun(0, false)
		run.params.Stdout = listTestFailingWriter{}

		err := RunList(context.Background(), run.params, listTestFlags(t, args...))

		require.ErrorIs(t, err, errListTestWrite, "args %v", args)
	}
}
