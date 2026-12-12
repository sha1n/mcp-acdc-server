package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/spf13/pflag"
)

// pidFlag makes browse open the Web UI of one running shared server.
const pidFlag = "pid"

// pidUsage is the help text of --pid.
const pidUsage = "Open the Web UI of the running shared server with this process ID (see acdc-mcp list)"

// browseByPIDRequested reports whether --pid is set on flags.
func browseByPIDRequested(flags *pflag.FlagSet) bool {
	return flags != nil && flags.Changed(pidFlag)
}

// pidConflicts returns the flags set beside --pid that it cannot be combined
// with, sorted: every flag but the two that still mean something for a
// server that is already running.
func pidConflicts(flags *pflag.FlagSet) []string {
	var conflicts []string
	// Visit walks the set flags in lexical order.
	flags.Visit(func(f *pflag.Flag) {
		switch f.Name {
		case pidFlag, noOpenFlag, "ui-max-results":
		default:
			conflicts = append(conflicts, "--"+f.Name)
		}
	})
	return conflicts
}

// runBrowseByPID asks the running shared server with the process ID of
// --pid for its Web UI URL, then prints and opens it as RunBrowse does. It
// never starts a shared server and never serves in the foreground: the
// server either runs or the command fails. Of the settings only
// ui.max_results is used and validated, since the server already runs with
// its own.
//
// The wait for the server's reply ends with ctx. No signal handling is
// installed for it: unlike a browse that spawned a candidate, an interrupted
// browse by PID has nothing to clean up.
func runBrowseByPID(ctx context.Context, params RunParams, flags *pflag.FlagSet) error {
	if conflicts := pidConflicts(flags); len(conflicts) > 0 {
		return fmt.Errorf("--%s cannot be combined with %s", pidFlag, strings.Join(conflicts, ", "))
	}
	pid, err := flags.GetInt(pidFlag)
	if err != nil {
		return err
	}
	if pid < 1 {
		return fmt.Errorf("--%s must be a positive process ID, got: %d", pidFlag, pid)
	}
	settings, err := params.LoadSettings(flags)
	if err != nil {
		return fmt.Errorf("failed to load settings: %w", err)
	}
	if err := config.ValidateUIMaxResults(settings.UI.MaxResults); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	if params.Stderr == nil || params.Stdout == nil {
		return errors.New("browse requires stderr and stdout")
	}
	if params.EndpointDir == nil || params.BrowseByPID == nil {
		return errors.New("browse by PID requires an endpoint directory and a shared server request")
	}
	endpointDir, err := params.EndpointDir()
	if err != nil {
		return fmt.Errorf("failed to resolve endpoint directory: %w", err)
	}

	ready, err := params.BrowseByPID(ctx, endpointDir, pid, settings.UI.MaxResults)
	return presentWebUI(slog.New(slog.NewTextHandler(params.Stderr, nil)), params, flags, ready, err)
}
