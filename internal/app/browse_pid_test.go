package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	browsePIDTestURL         = "http://127.0.0.1:4321/ui/"
	browsePIDTestEndpointDir = "/run/user/1000/acdc-mcp"
)

var browsePIDTestBinary = identity.Binary{Version: "1.0.0-test", Build: "test"}

type browseByPIDCall struct {
	dir          string
	pid          int
	uiMaxResults int
}

// browsePIDTest is one RunBrowse with injected dependencies. A dependency
// browse --pid must not use fails the test when it is called.
type browsePIDTest struct {
	t      *testing.T
	params RunParams
	stdout bytes.Buffer
	stderr bytes.Buffer
	// reply and replyErr are what BrowseByPID returns.
	reply    sharedserver.ReadyLine
	replyErr error
	calls    []browseByPIDCall
	// loads counts the LoadSettings calls.
	loads  int
	opened []string
	// printedAtOpen is stdout as the browser opener found it.
	printedAtOpen string
}

// newBrowsePIDTest loads settings as a launch in an empty directory with no
// ACDC_MCP_* variable would, unless a test replaces LoadSettings.
func newBrowsePIDTest(t *testing.T) *browsePIDTest {
	t.Helper()
	b := &browsePIDTest{t: t, reply: sharedserver.ReadyLine{Ready: true, UIURL: browsePIDTestURL, Log: "/var/log/acdc/server.log"}}
	b.params = RunParams{
		LoadSettings: func(*pflag.FlagSet) (*config.Settings, error) {
			b.loads++
			return browsePIDTestSettings(), nil
		},
		ValidSettings: func(*config.Settings) error {
			t.Error("browse --pid must not validate the settings of a launch")
			return nil
		},
		CreateServer: func(context.Context, *slog.Logger, *config.Settings, string) (Components, error) {
			t.Error("browse --pid must not build a server")
			return Components{}, errors.New("no server may be built")
		},
		EndpointDir: func() (string, error) { return browsePIDTestEndpointDir, nil },
		SpawnSharedServer: func(string, time.Time) sessionproxy.Attempt {
			t.Error("browse --pid must not spawn a shared server")
			return sessionproxy.FailedAttempt(errors.New("no shared server may be spawned"))
		},
		BrowseByPID: func(_ context.Context, dir string, pid, uiMaxResults int) (sharedserver.ReadyLine, error) {
			b.calls = append(b.calls, browseByPIDCall{dir: dir, pid: pid, uiMaxResults: uiMaxResults})
			return b.reply, b.replyErr
		},
		OpenBrowser: func(url string) error {
			b.opened = append(b.opened, url)
			b.printedAtOpen = b.stdout.String()
			return nil
		},
		Stdout: &b.stdout,
		Stderr: &b.stderr,
	}
	return b
}

// browsePIDTestSettings are settings a launch could not run with: browse
// --pid uses none of them but ui.max_results.
func browsePIDTestSettings() *config.Settings {
	return &config.Settings{
		ContentDir: filepath.Join("/nonexistent", "acdc", "content"),
		Transport:  "stdio",
		ServerMode: config.ServerModeShared,
		UI:         config.UISettings{MaxResults: 13},
	}
}

func (b *browsePIDTest) run(args ...string) error {
	b.t.Helper()
	flags := pflag.NewFlagSet("browse", pflag.ContinueOnError)
	RegisterBrowseFlags(flags)
	require.NoError(b.t, flags.Parse(args))
	return RunBrowse(context.Background(), b.params, flags, browsePIDTestBinary)
}

func TestRegisterBrowseFlags_RegistersPID(t *testing.T) {
	flags := pflag.NewFlagSet("browse", pflag.ContinueOnError)

	RegisterBrowseFlags(flags)

	flag := flags.Lookup("pid")
	require.NotNil(t, flag)
	assert.Equal(t, "int", flag.Value.Type())
	assert.False(t, flag.Hidden)
	assert.Equal(t, "Open the Web UI of the running shared server with this process ID (see acdc-mcp list)", flag.Usage)
}

func TestRegisterFlags_DoesNotRegisterPID(t *testing.T) {
	flags := pflag.NewFlagSet("acdc-mcp", pflag.ContinueOnError)

	RegisterFlags(flags)

	assert.Nil(t, flags.Lookup("pid"), "--pid is a flag of browse only")
}

func TestDefaultRunParams_BrowsesByPIDThroughTheSharedServerPackage(t *testing.T) {
	assert.NotNil(t, DefaultRunParams().BrowseByPID)
	assert.NotNil(t, BrowseRunParams(pflag.NewFlagSet("browse", pflag.ContinueOnError)).BrowseByPID)
}

func TestRunBrowse_PIDPrintsTheURLOfThatServerAndOpensTheBrowser(t *testing.T) {
	b := newBrowsePIDTest(t)

	err := b.run("--pid", "4242")

	require.NoError(t, err)
	assert.Equal(t, browsePIDTestURL+"\n", b.stdout.String())
	assert.Equal(t, []browseByPIDCall{{dir: browsePIDTestEndpointDir, pid: 4242, uiMaxResults: 13}}, b.calls)
	assert.Equal(t, []string{browsePIDTestURL}, b.opened)
	assert.Equal(t, browsePIDTestURL+"\n", b.printedAtOpen, "the URL is printed before the browser opens")
}

func TestRunBrowse_PIDWithNoOpenPrintsTheURLWithoutOpeningTheBrowser(t *testing.T) {
	b := newBrowsePIDTest(t)
	b.params.OpenBrowser = func(string) error {
		t.Error("the browser must not be opened with --no-open")
		return nil
	}

	err := b.run("--no-open", "--pid", "4242")

	require.NoError(t, err)
	assert.Equal(t, browsePIDTestURL+"\n", b.stdout.String())
	assert.Len(t, b.calls, 1)
}

func TestRunBrowse_PIDWarnsAndSucceedsWhenTheBrowserCannotBeOpened(t *testing.T) {
	tests := []struct {
		name string
		open func(string) error
	}{
		{name: "opener error", open: func(string) error { return errors.New("no display") }},
		{name: "no opener", open: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBrowsePIDTest(t)
			b.params.OpenBrowser = tt.open

			err := b.run("--pid", "4242")

			require.NoError(t, err)
			assert.Equal(t, browsePIDTestURL+"\n", b.stdout.String())
			assert.Contains(t, b.stderr.String(), "level=WARN")
			assert.Contains(t, b.stderr.String(), "Failed to open the browser")
		})
	}
}

func TestRunBrowse_PIDCannotBeCombinedWithOtherFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "content dir", args: []string{"--pid", "1", "--content-dir", "x"}, want: "--pid cannot be combined with --content-dir"},
		{name: "content dir shorthand", args: []string{"-c", "x", "--pid", "1"}, want: "--pid cannot be combined with --content-dir"},
		{name: "two flags are named in sorted order", args: []string{"--server-mode", "shared", "--pid", "1", "--content-dir", "x"}, want: "--pid cannot be combined with --content-dir, --server-mode"},
		{name: "allowed flags are not named", args: []string{"--no-open", "--ui-max-results", "5", "--pid", "1", "--transport", "stdio"}, want: "--pid cannot be combined with --transport"},
		{name: "a flag browse otherwise ignores", args: []string{"--pid", "1", "--host", "h"}, want: "--pid cannot be combined with --host"},
		{name: "many flags", args: []string{"--uri-scheme", "x", "--shared-server-linger", "5s", "--search-in-memory=false", "--pid", "1", "--cross-ref"},
			want: "--pid cannot be combined with --cross-ref, --search-in-memory, --shared-server-linger, --uri-scheme"},
		{name: "the conflict is reported before an invalid pid", args: []string{"--pid", "0", "--content-dir", "x"}, want: "--pid cannot be combined with --content-dir"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBrowsePIDTest(t)

			err := b.run(tt.args...)

			require.EqualError(t, err, tt.want)
			assert.Empty(t, b.calls, "no shared server may be asked")
			assert.Zero(t, b.loads, "the conflict is an error before anything else")
			assert.Empty(t, b.stdout.String())
			assert.Empty(t, b.opened)
		})
	}
}

func TestRunBrowse_PIDAllowsNoOpenAndUIMaxResults(t *testing.T) {
	for _, args := range [][]string{
		{"--pid", "7", "--no-open"},
		{"--pid", "7", "--no-open=false"},
		{"--pid", "7", "--ui-max-results", "13"},
		{"--pid", "7", "--ui-max-results", "13", "--no-open"},
	} {
		b := newBrowsePIDTest(t)

		err := b.run(args...)

		require.NoError(t, err, "args %v", args)
		assert.Equal(t, []browseByPIDCall{{dir: browsePIDTestEndpointDir, pid: 7, uiMaxResults: 13}}, b.calls, "args %v", args)
	}
}

func TestRunBrowse_PIDMustBePositive(t *testing.T) {
	for _, pid := range []int{0, -1, -4242} {
		t.Run(fmt.Sprint(pid), func(t *testing.T) {
			b := newBrowsePIDTest(t)

			err := b.run(fmt.Sprintf("--pid=%d", pid), "--no-open")

			require.EqualError(t, err, fmt.Sprintf("--pid must be a positive process ID, got: %d", pid))
			assert.Empty(t, b.calls)
			assert.Empty(t, b.stdout.String())
		})
	}
}

func TestRunBrowse_PIDResolvesUIMaxResultsAsALaunchDoes(t *testing.T) {
	tests := []struct {
		name string
		env  string
		args []string
		want int
	}{
		{name: "default", want: config.DefaultUIMaxResults},
		{name: "environment", env: "33", want: 33},
		{name: "flag", args: []string{"--ui-max-results", "7"}, want: 7},
		{name: "flag over environment", env: "33", args: []string{"--ui-max-results", "7"}, want: 7},
		{name: "lowest", args: []string{"--ui-max-results", "1"}, want: 1},
		{name: "highest", args: []string{"--ui-max-results", "100"}, want: config.MaxUIResultLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// No .env file of the repository may supply a setting.
			t.Chdir(t.TempDir())
			if tt.env != "" {
				t.Setenv("ACDC_MCP_UI_MAX_RESULTS", tt.env)
			}
			b := newBrowsePIDTest(t)
			b.params.LoadSettings = config.LoadSettingsWithFlags

			err := b.run(append([]string{"--pid", "4242", "--no-open"}, tt.args...)...)

			require.NoError(t, err)
			assert.Equal(t, []browseByPIDCall{{dir: browsePIDTestEndpointDir, pid: 4242, uiMaxResults: tt.want}}, b.calls)
		})
	}
}

func TestRunBrowse_PIDRejectsOutOfRangeUIMaxResultsBeforeAskingTheServer(t *testing.T) {
	for _, maxResults := range []int{0, -1, 101} {
		t.Run(fmt.Sprint(maxResults), func(t *testing.T) {
			b := newBrowsePIDTest(t)
			settings := browsePIDTestSettings()
			settings.UI.MaxResults = maxResults
			b.params.LoadSettings = func(*pflag.FlagSet) (*config.Settings, error) { return settings, nil }

			err := b.run("--pid", "4242")

			require.Error(t, err)
			assert.Contains(t, err.Error(), "ui.max_results must be between 1 and 100")
			assert.Empty(t, b.calls)
			assert.Empty(t, b.stdout.String())
			assert.Empty(t, b.opened)
		})
	}
}

func TestRunBrowse_PIDReturnsTheSettingsLoadError(t *testing.T) {
	errLoad := errors.New("malformed duration")
	b := newBrowsePIDTest(t)
	b.params.LoadSettings = func(*pflag.FlagSet) (*config.Settings, error) { return nil, errLoad }

	err := b.run("--pid", "4242")

	require.ErrorIs(t, err, errLoad)
	assert.Empty(t, b.calls)
}

// Settings a launch would refuse, or that would send browse down another
// path, do not matter: the server is already running.
func TestRunBrowse_PIDIgnoresEveryOtherSetting(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*config.Settings)
	}{
		{name: "session server mode", modify: func(s *config.Settings) { s.ServerMode = config.ServerModeSession }},
		{name: "unknown server mode", modify: func(s *config.Settings) { s.ServerMode = "nope" }},
		{name: "sse transport", modify: func(s *config.Settings) { s.Transport = "sse" }},
		{name: "unknown transport", modify: func(s *config.Settings) { s.Transport = "nope" }},
		{name: "incomplete authentication", modify: func(s *config.Settings) { s.Auth = config.AuthSettings{Type: config.AuthTypeBasic} }},
		{name: "invalid scheme and search settings", modify: func(s *config.Settings) { s.Scheme, s.Search.MaxResults = "1 bad", -1 }},
		{name: "invalid linger and connect wait", modify: func(s *config.Settings) { s.SharedServer = config.SharedServerSettings{ConnectWait: -1, Linger: -1} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBrowsePIDTest(t)
			settings := browsePIDTestSettings()
			tt.modify(settings)
			b.params.LoadSettings = func(*pflag.FlagSet) (*config.Settings, error) { return settings, nil }

			err := b.run("--pid", "4242")

			require.NoError(t, err)
			assert.Equal(t, browsePIDTestURL+"\n", b.stdout.String())
			assert.Equal(t, []browseByPIDCall{{dir: browsePIDTestEndpointDir, pid: 4242, uiMaxResults: 13}}, b.calls)
			assert.Equal(t, []string{browsePIDTestURL}, b.opened)
		})
	}
}

func TestRunBrowse_PIDWrapsTheFailureAndNamesTheLogOfTheReply(t *testing.T) {
	errBrowse := errors.New("failed to start the web UI: address in use")
	tests := []struct {
		name  string
		reply sharedserver.ReadyLine
		want  string
	}{
		{name: "with a log path", reply: sharedserver.ReadyLine{Log: "/var/log/acdc/server.log", Error: errBrowse.Error()},
			want: "failed to get the Web UI URL: failed to start the web UI: address in use (shared server log: /var/log/acdc/server.log)"},
		{name: "without a log path", reply: sharedserver.ReadyLine{},
			want: "failed to get the Web UI URL: failed to start the web UI: address in use"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBrowsePIDTest(t)
			b.reply, b.replyErr = tt.reply, errBrowse

			err := b.run("--pid", "4242")

			require.EqualError(t, err, tt.want)
			require.ErrorIs(t, err, errBrowse)
			assert.Empty(t, b.stdout.String())
			assert.Empty(t, b.opened)
		})
	}
}

func TestRunBrowse_PIDOfNoSharedServerFails(t *testing.T) {
	b := newBrowsePIDTest(t)
	b.reply, b.replyErr = sharedserver.ReadyLine{}, sharedserver.ErrNoServerWithPID

	err := b.run("--pid", "4242", "--no-open")

	require.ErrorIs(t, err, sharedserver.ErrNoServerWithPID)
	assert.EqualError(t, err, "failed to get the Web UI URL: "+sharedserver.ErrNoServerWithPID.Error())
	assert.Empty(t, b.stdout.String())
}

func TestRunBrowse_PIDReturnsTheEndpointDirectoryError(t *testing.T) {
	errUnsupported := errors.New("shared server is not supported on windows")
	b := newBrowsePIDTest(t)
	b.params.EndpointDir = func() (string, error) { return "", errUnsupported }

	err := b.run("--pid", "4242")

	require.ErrorIs(t, err, errUnsupported)
	assert.Contains(t, err.Error(), "shared server is not supported on windows")
	assert.Empty(t, b.calls)
	assert.Empty(t, b.stdout.String())
	assert.Empty(t, b.opened)
}

func TestRunBrowse_PIDPassesItsContextToTheRequest(t *testing.T) {
	b := newBrowsePIDTest(t)
	b.params.BrowseByPID = func(ctx context.Context, _ string, _, _ int) (sharedserver.ReadyLine, error) {
		<-ctx.Done()
		return sharedserver.ReadyLine{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	flags := pflag.NewFlagSet("browse", pflag.ContinueOnError)
	RegisterBrowseFlags(flags)
	require.NoError(t, flags.Parse([]string{"--pid", "4242"}))

	err := RunBrowse(ctx, b.params, flags, browsePIDTestBinary)

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, b.stdout.String())
}

// Without --pid nothing changes: settings are validated as before and no
// server is asked by PID.
func TestRunBrowse_WithoutPIDDoesNotBrowseByPID(t *testing.T) {
	for name, args := range map[string][]string{"no flags": nil, "other flags": {"--no-open", "--ui-max-results", "5"}} {
		t.Run(name, func(t *testing.T) {
			b := newBrowsePIDTest(t)
			settings := browsePIDTestSettings()
			settings.Transport = "sse"
			b.params.LoadSettings = func(*pflag.FlagSet) (*config.Settings, error) { return settings, nil }
			validated := 0
			b.params.ValidSettings = func(*config.Settings) error {
				validated++
				return nil
			}

			err := b.run(args...)

			require.EqualError(t, err, "browse does not support the sse transport")
			assert.Equal(t, 1, validated)
			assert.Empty(t, b.calls)
			assert.Empty(t, b.stdout.String())
		})
	}
}
