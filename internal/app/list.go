package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/serverlist"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/spf13/pflag"
)

const (
	listServersFlag  = "servers"
	listClientsFlag  = "clients"
	listSettingsFlag = "settings"
	listFormatFlag   = "format"
	listNoTruncFlag  = "no-trunc"

	listFormatTable = "table"
	listFormatJSON  = "json"
)

// ListParams contains the dependencies of the list command.
type ListParams struct {
	EndpointDir func() (string, error)
	// Probe asks every shared server with a socket in dir for its status.
	Probe  func(ctx context.Context, dir string) ([]sharedserver.Probe, error)
	Stdout io.Writer
	// Terminal reports whether stdout is a terminal and its width in
	// columns, 0 when the width is unknown.
	Terminal func() (width int, isTerminal bool)
	Now      func() time.Time
	// HomeDir returns the home directory paths are abbreviated with, or ""
	// when there is none.
	HomeDir func() string
}

// DefaultListParams returns the production dependencies of the list command.
func DefaultListParams() ListParams {
	return ListParams{
		EndpointDir: sharedserver.DefaultEndpointDir,
		Probe:       sharedserver.ProbeServers,
		Stdout:      os.Stdout,
		Terminal:    func() (int, bool) { return terminalWidth(os.Stdout) },
		Now:         time.Now,
		HomeDir: func() string {
			// Without a home directory paths are simply not abbreviated.
			home, _ := os.UserHomeDir()
			return home
		},
	}
}

// RegisterListFlags registers the flags of the list command. It takes no
// settings flags: list loads no settings.
func RegisterListFlags(flags *pflag.FlagSet) {
	flags.Bool(listServersFlag, false, "List the shared servers")
	flags.Bool(listClientsFlag, false, "List the clients (attached sessions) of the shared servers")
	flags.Bool(listSettingsFlag, false, "List the settings each shared server runs with")
	flags.String(listFormatFlag, listFormatTable, "Output format: table or json")
	flags.Bool(listNoTruncFlag, false, "Print the full table on a terminal, with every server and column and full IDs, timestamps and paths, as when the output is piped")
}

// listOptions are the parsed flags of one list.
type listOptions struct {
	selection serverlist.Selection
	format    string
	noTrunc   bool
}

func parseListOptions(flags *pflag.FlagSet) (listOptions, error) {
	var opts listOptions
	var errs [5]error
	opts.selection.Servers, errs[0] = flags.GetBool(listServersFlag)
	opts.selection.Clients, errs[1] = flags.GetBool(listClientsFlag)
	opts.selection.Settings, errs[2] = flags.GetBool(listSettingsFlag)
	opts.format, errs[3] = flags.GetString(listFormatFlag)
	opts.noTrunc, errs[4] = flags.GetBool(listNoTruncFlag)
	if err := errors.Join(errs[:]...); err != nil {
		return listOptions{}, err
	}
	if opts.format != listFormatTable && opts.format != listFormatJSON {
		return listOptions{}, fmt.Errorf("unknown format %q: must be %s or %s", opts.format, listFormatTable, listFormatJSON)
	}
	return opts, nil
}

// RunList probes the shared servers of this user once and writes the
// selected sections to params.Stdout, which gets nothing else. With none of
// --servers, --clients and --settings it lists servers and clients. A table
// is in its full form when --no-trunc is set or stdout is not a terminal, and
// in its compact form, fitted to the terminal width, otherwise.
//
// A scan that completes is a success whatever it found: no endpoint
// directory, no server, stale or unanswering sockets. It fails on a bad
// flag, an endpoint directory that cannot be resolved or is unsafe (which
// includes a platform without shared servers), and a write error. It loads
// no settings and reads no content directory.
func RunList(ctx context.Context, params ListParams, flags *pflag.FlagSet) error {
	opts, err := parseListOptions(flags)
	if err != nil {
		return err
	}
	dir, err := params.EndpointDir()
	if err != nil {
		return fmt.Errorf("failed to resolve endpoint directory: %w", err)
	}
	probes, err := params.Probe(ctx, dir)
	if err != nil {
		return fmt.Errorf("failed to list the shared servers: %w", err)
	}

	result := serverlist.Build(probes, opts.selection)
	if opts.format == listFormatJSON {
		return serverlist.RenderJSON(params.Stdout, result)
	}
	width, isTerminal := params.Terminal()
	table := serverlist.TableOptions{Full: opts.noTrunc || !isTerminal, Now: params.Now(), Home: params.HomeDir()}
	if !table.Full {
		table.Width = width
	}
	return serverlist.RenderTable(params.Stdout, result, table)
}
