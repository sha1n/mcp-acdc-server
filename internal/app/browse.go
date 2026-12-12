package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/spf13/pflag"
)

// browseIgnoredFlags are settings flags that browse accepts so that the
// arguments of an MCP launch work for it too, but that have no effect on it.
var browseIgnoredFlags = []string{
	"host", "port", "ui-enabled",
	"auth-type", "auth-basic-username", "auth-basic-password", "auth-api-keys",
}

// forwardedToSharedServer reports whether a shared server spawned by browse
// gets the browse flag name.
func forwardedToSharedServer(name string) bool {
	return name != sharedServerIdentityFlag && name != sharedServerHandoffFlag && name != noOpenFlag && !slices.Contains(browseIgnoredFlags, name)
}

// BrowseRunParams returns the production dependencies of browse: a shared
// server it spawns is launched with the settings flags of the browse
// command, not with its command line.
func BrowseRunParams(flags *pflag.FlagSet) RunParams {
	params := DefaultRunParams()
	params.SpawnSharedServer = spawnSharedServerWith(BrowseSharedServerArgs(flags))
	params.OpenBrowser = browserOpener(runtime.GOOS, browserOpenerWait)
	return params
}

// BrowseSharedServerArgs returns the flags set on a browse command as the
// arguments of a shared server launch, without the ignored ones and
// --no-open.
func BrowseSharedServerArgs(flags *pflag.FlagSet) []string {
	var args []string
	flags.Visit(func(f *pflag.Flag) {
		if !forwardedToSharedServer(f.Name) {
			return
		}
		if slice, ok := f.Value.(pflag.SliceValue); ok {
			for _, item := range slice.GetSlice() {
				args = append(args, "--"+f.Name+"="+item)
			}
			return
		}
		args = append(args, "--"+f.Name+"="+f.Value.String())
	})
	return args
}

// RunBrowse finds or starts the shared server for the identity of the
// settings, as a session proxy does, gets the URL of its Web UI and prints
// it on stdout, then opens the system browser on it unless --no-open is
// set. A browser that cannot be opened is a warning, not a failure. A
// requested UI is a required UI: when no URL can be had it fails.
//
// Without a shared server (session server mode, or Windows) it builds the
// catalog itself and serves the Web UI in the foreground on a loopback
// ephemeral port until ctx is cancelled or the process is interrupted, then
// returns nil.
//
// With --pid it instead asks the running shared server with that process ID
// for its Web UI URL, whatever the settings: it starts no server, and fails
// when --pid is combined with any flag but --no-open and --ui-max-results.
func RunBrowse(ctx context.Context, params RunParams, flags *pflag.FlagSet, binary identity.Binary) error {
	if browseByPIDRequested(flags) {
		return runBrowseByPID(ctx, params, flags)
	}
	settings, err := params.LoadSettings(flags)
	if err != nil {
		return fmt.Errorf("failed to load settings: %w", err)
	}
	if err := validateBrowseSettings(params.ValidSettings, settings); err != nil {
		return err
	}
	if params.Stderr == nil || params.Stdout == nil {
		return errors.New("browse requires stderr and stdout")
	}
	logger := slog.New(slog.NewTextHandler(params.Stderr, nil))
	if effectiveServerMode(logger, runtime.GOOS, settings.ServerMode) != config.ServerModeShared {
		return runForegroundBrowse(ctx, params, logger, settings, flags, binary)
	}
	if params.EndpointDir == nil || params.SpawnSharedServer == nil {
		return errors.New("browse requires an endpoint directory and a shared server spawn")
	}

	return runSharedBrowse(ctx, params, flags, binary, logger, settings)
}

func runSharedBrowse(ctx context.Context, params RunParams, flags *pflag.FlagSet, binary identity.Binary, logger *slog.Logger, settings *config.Settings) error {
	var startedIdentity string
	var ambiguousIdentity bool
	ready, err := browseShared(ctx, params, sessionproxy.BrowseConfig{
		EndpointDir: params.EndpointDir,
		Identity:    func() (string, error) { return identity.Compute(settings, binary) },
		ConnectWait: settings.SharedServer.ConnectWait,
		Spawn: func(id string, grantBy time.Time) sessionproxy.Attempt {
			if startedIdentity != "" && startedIdentity != id {
				ambiguousIdentity = true
			}
			startedIdentity = id
			return params.SpawnSharedServer(id, grantBy)
		},
		UIMaxResults: settings.UI.MaxResults,
		Logger:       logger,
	})
	if ready.Log == "" && !ambiguousIdentity && sessionproxy.IsSharedServerStartupFailure(err) {
		ready.Log = browseStartupLog(params, startedIdentity)
	}
	return presentWebUI(logger, params, flags, ready, err)
}

func browseStartupLog(params RunParams, id string) string {
	if id == "" || params.LogDir == nil {
		return ""
	}
	dir, err := params.LogDir()
	if err != nil {
		return ""
	}
	endpointDir, err := params.EndpointDir()
	if err != nil {
		return ""
	}
	return sharedserver.ExistingStartupLogPath(dir, endpointDir, id)
}

// presentWebUI ends a browse that asked a shared server for its Web UI: it
// fails with the server's log path when the request failed, and otherwise
// prints the URL on stdout and opens the browser unless --no-open is set.
func presentWebUI(logger *slog.Logger, params RunParams, flags *pflag.FlagSet, ready sharedserver.ReadyLine, err error) error {
	if err != nil {
		if ready.Log != "" {
			return fmt.Errorf("failed to get the Web UI URL: %w (shared server log: %s)", err, ready.Log)
		}
		return fmt.Errorf("failed to get the Web UI URL: %w", err)
	}
	logger.Info("Web UI ready", "url", ready.UIURL, "log", ready.Log)
	if _, err := fmt.Fprintln(params.Stdout, ready.UIURL); err != nil {
		return err
	}
	if !noOpen(flags) {
		openBrowser(logger, params.OpenBrowser, ready.UIURL)
	}
	return nil
}

// browseShared runs sessionproxy.Browse under params.SharedBrowseSignals when
// it is set, and calls its finish before anything is printed.
func browseShared(ctx context.Context, params RunParams, cfg sessionproxy.BrowseConfig) (sharedserver.ReadyLine, error) {
	if params.SharedBrowseSignals == nil {
		return sessionproxy.Browse(ctx, cfg)
	}
	signalCtx, finish := params.SharedBrowseSignals(ctx)
	ready, err := sessionproxy.Browse(signalCtx, cfg)
	finish()
	return ready, err
}

// noOpen reports whether --no-open is set on flags.
func noOpen(flags *pflag.FlagSet) bool {
	if flags == nil || flags.Lookup(noOpenFlag) == nil {
		return false
	}
	set, err := flags.GetBool(noOpenFlag)
	return err == nil && set
}

// openBrowser opens the browser on url with open, and only warns when it
// cannot: the URL is already printed.
func openBrowser(logger *slog.Logger, open func(string) error, url string) {
	err := errors.New("no browser opener")
	if open != nil {
		err = open(url)
	}
	switch {
	case errors.Is(err, errBrowserOpenUnconfirmed):
		logger.Warn("Could not confirm the browser opened; open the Web UI URL manually if it did not", "url", url, "error", err)
	case err != nil:
		logger.Warn("Failed to open the browser; open the Web UI URL manually", "url", url, "error", err)
	default:
		logger.Info("Opened the browser", "url", url)
	}
}

// validateBrowseSettings validates the settings browse uses: authentication,
// host and port are ignored, and ui.max_results is checked whether or not
// ui.enabled is set.
func validateBrowseSettings(validate func(*config.Settings) error, settings *config.Settings) error {
	checked := withoutAuth(settings)
	checked.UI.Enabled = true
	if err := validate(checked); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	if settings.Transport != "stdio" {
		return fmt.Errorf("browse does not support the %s transport", settings.Transport)
	}
	return nil
}
