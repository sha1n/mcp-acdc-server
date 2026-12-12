package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"runtime"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/sessionproxy"
	"github.com/spf13/pflag"
)

// RunParams contains dependencies for the run function
type RunParams struct {
	LoadSettings      func(*pflag.FlagSet) (*config.Settings, error)
	ValidSettings     func(*config.Settings) error
	StartSSEServer    func(context.Context, *slog.Logger, *mcp.Server, *config.Settings, ...SSEOption) error
	CreateServer      func(context.Context, *slog.Logger, *config.Settings, string) (Components, error)
	CustomIOTransport mcp.Transport // Optional: for testing with custom IO
	EndpointDir       func() (string, error)
	LogDir            func() (string, error)
	Stderr            io.Writer
	// SpawnSharedServer starts a candidate for the identity and returns its
	// attempt at once; the attempt kills the candidate unless it claims its
	// grant before grantBy.
	SpawnSharedServer func(identity string, grantBy time.Time) sessionproxy.Attempt
	Stdin             io.Reader
	Stdout            io.Writer
	// ListenWebUI, if set, binds a shared server's Web UI instead of an
	// ephemeral port on 127.0.0.1.
	ListenWebUI func() (net.Listener, error)
	// OpenBrowser opens the system browser on a URL; browse warns instead
	// when it is nil or fails.
	OpenBrowser func(url string) error
	// ViewerWindow, if set, replaces how long a viewer of a shared server's
	// Web UI stays live after its last heartbeat.
	ViewerWindow time.Duration
	// UIShutdownGrace, if set, replaces how long a foreground browse waits
	// for in-flight Web UI requests before force-closing their connections;
	// zero keeps the 5s default.
	UIShutdownGrace time.Duration
	// SharedBrowseSignals, if set, wraps shared-mode browse discovery: RunBrowse
	// runs sessionproxy.Browse under the returned context and calls finish as
	// soon as Browse returns, before printing anything. finish may end the
	// process instead of returning.
	SharedBrowseSignals func(ctx context.Context) (context.Context, func())
	// BrowseByPID asks the running shared server with the process ID pid,
	// among those with a socket in dir, for its Web UI URL.
	BrowseByPID func(ctx context.Context, dir string, pid, uiMaxResults int) (sharedserver.ReadyLine, error)
}

// DefaultRunParams returns production dependencies
func DefaultRunParams() RunParams {
	return RunParams{
		LoadSettings:      config.LoadSettingsWithFlags,
		ValidSettings:     config.ValidateSettings,
		StartSSEServer:    StartSSEServer,
		CreateServer:      CreateServer,
		EndpointDir:       sharedserver.DefaultEndpointDir,
		LogDir:            sharedserver.DefaultLogDir,
		Stderr:            os.Stderr,
		SpawnSharedServer: spawnSharedServer,
		Stdin:             os.Stdin,
		Stdout:            os.Stdout,
		BrowseByPID:       sharedserver.BrowseByPID,
	}
}

// RunWithDeps executes the server with the provided dependencies
func RunWithDeps(ctx context.Context, params RunParams, flags *pflag.FlagSet, binary identity.Binary) error {
	return runWithExchangeCap(ctx, params, flags, binary, handoffExchangeCap)
}

// runWithExchangeCap is RunWithDeps with the handoff gate's exchange cap as a
// parameter, so a test process can run the same startup path with a longer cap.
func runWithExchangeCap(ctx context.Context, params RunParams, flags *pflag.FlagSet, binary identity.Binary, exchangeCap time.Duration) error {
	handoff, err := openHandoff(flags)
	if err != nil {
		return err
	}
	if handoff != nil {
		defer func() { _ = handoff.Close() }()
	}

	// Load settings
	settings, err := params.LoadSettings(flags)
	if err != nil {
		return fmt.Errorf("failed to load settings: %w", err)
	}

	if serverIdentity, supplied := sharedServerIdentity(flags); supplied {
		return runSharedServerCandidate(ctx, params, settings, serverIdentity, binary, handoff, exchangeCap)
	}

	// Validate settings for conflicting configurations
	if err := params.ValidSettings(settings); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	if params.Stderr == nil {
		return errors.New("runner requires a stderr writer")
	}
	// Always log to stderr: stdout carries the stdio protocol stream.
	logger := slog.New(slog.NewTextHandler(params.Stderr, nil))

	logger.Info("Starting MCP Acdc server", "version", binary.Version)
	config.LogWithLogger(settings, logger)

	if attemptsDiscovery(logger, runtime.GOOS, settings) {
		return runSessionProxy(ctx, logger, params, settings, binary)
	}

	if settings.Transport == "stdio" {
		// Use custom transport if provided (for testing), otherwise use stdio
		transport := params.CustomIOTransport
		if transport == nil {
			transport = &mcp.StdioTransport{}
		}
		return runPerSession(ctx, logger, params, settings, binary.Version, transport)
	}

	return runSSE(ctx, logger, params, settings, binary.Version)
}

func runSharedServerCandidate(ctx context.Context, params RunParams, settings *config.Settings, serverIdentity string, binary identity.Binary, handoff net.Conn, exchangeCap time.Duration) error {
	if err := params.ValidSettings(withoutAuth(settings)); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	var gate func(context.Context) error
	if handoff != nil {
		gate = handoffGate(handoff, exchangeCap)
	}
	return runSharedServer(ctx, params, settings, serverIdentity, binary, gate)
}

// runSSE serves the SSE transport until ctx is cancelled or the process gets
// SIGINT or SIGTERM, then shuts it down and cleans up its components.
func runSSE(ctx context.Context, logger *slog.Logger, params RunParams, settings *config.Settings, version string) error {
	signalCtx, stop := notifyShutdownSignals(ctx)
	defer stop()
	// Registered before the build so a signal during it is not lost; the build
	// itself keeps the caller's context and is stopped only by a second signal.
	components, err := params.CreateServer(ctx, logger, settings, version)
	if err != nil {
		return err
	}
	if components.Cleanup != nil {
		defer components.Cleanup()
	}
	if signalCtx.Err() != nil && ctx.Err() == nil {
		logger.Info("Shutdown signal received before the SSE server started")
		return nil
	}
	logger.Info("Starting SSE server", "host", settings.Host, "port", settings.Port)
	return params.StartSSEServer(signalCtx, logger, components.MCP, settings, components.SSEOptions...)
}
