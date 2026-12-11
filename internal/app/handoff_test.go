package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegisterFlags_SharedServerHandoffIsHiddenFromHelp(t *testing.T) {
	cmd := &cobra.Command{Use: "acdc-mcp", RunE: func(*cobra.Command, []string) error { return nil }}
	RegisterFlags(cmd.Flags())
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--help"})

	require.NoError(t, cmd.Execute())

	require.NotNil(t, cmd.Flags().Lookup(sharedServerHandoffFlag), "the flag must be registered")
	assert.NotContains(t, out.String(), "shared-server-handoff")
	assert.Contains(t, out.String(), "--content-dir", "help output must still list public flags")
}

func TestRunWithDeps_SharedServerHandoffEnvironmentVariableHasNoEffect(t *testing.T) {
	endpointDir := t.TempDir()
	t.Setenv("ACDC_MCP_SHARED_SERVER_HANDOFF", "1")

	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	RegisterFlags(flags)
	require.NoError(t, flags.Set("content-dir", t.TempDir()))
	require.NoError(t, flags.Set("transport", "stdio"))
	require.NoError(t, flags.Set("server-mode", "session"))

	stdioUsed := false
	params := RunParams{
		Stderr:        io.Discard,
		LoadSettings:  config.LoadSettingsWithFlags,
		ValidSettings: config.ValidateSettings,
		CreateServer: func(context.Context, *slog.Logger, *config.Settings, string) (Components, error) {
			return Components{MCP: mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0"}, nil)}, nil
		},
		CustomIOTransport: &mockTransport{connectCalled: &stdioUsed},
		EndpointDir:       func() (string, error) { return endpointDir, nil },
	}

	_ = RunWithDeps(context.Background(), params, flags, identity.Binary{Version: "test"})

	assert.True(t, stdioUsed, "an ordinary stdio launch must run")
	entries, err := os.ReadDir(endpointDir)
	require.NoError(t, err)
	assert.Empty(t, entries, "the shared server path must not be reached through the environment")
}

func TestBrowseSharedServerArgs_ExcludesTheHandoffFlag(t *testing.T) {
	flags := pflag.NewFlagSet("browse", pflag.ContinueOnError)
	RegisterFlags(flags)
	require.NoError(t, flags.Set("content-dir", t.TempDir()))
	require.NoError(t, flags.Set(sharedServerHandoffFlag, handoffProtocolVersion))

	args := BrowseSharedServerArgs(flags)

	require.NotEmpty(t, args, "the settings flags must still be forwarded")
	for _, arg := range args {
		assert.False(t, strings.HasPrefix(arg, "--"+sharedServerHandoffFlag), "forwarded %q", arg)
	}
}

func TestOpenHandoff_WithoutTheFlagAdoptsNothing(t *testing.T) {
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	RegisterFlags(flags)
	require.NoError(t, flags.Parse([]string{"--shared-server-identity=" + sharedServerFlagTestIdentity}))

	conn, err := openHandoff(flags)

	require.NoError(t, err)
	assert.Nil(t, conn)
}

func TestOpenHandoff_RejectsAFlagWithoutTheIdentity(t *testing.T) {
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	RegisterFlags(flags)
	require.NoError(t, flags.Parse([]string{"--" + sharedServerHandoffFlag + "=" + handoffProtocolVersion}))

	conn, err := openHandoff(flags)

	require.Error(t, err)
	assert.Nil(t, conn)
	assert.Contains(t, err.Error(), "--shared-server-identity")
}

func TestOpenHandoff_RejectsAVersionOtherThanOne(t *testing.T) {
	for _, version := range []string{"", "0", "2", "1.0"} {
		t.Run(fmt.Sprintf("%q", version), func(t *testing.T) {
			flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
			RegisterFlags(flags)
			require.NoError(t, flags.Parse([]string{
				"--shared-server-identity=" + sharedServerFlagTestIdentity,
				"--" + sharedServerHandoffFlag + "=" + version,
			}))

			conn, err := openHandoff(flags)

			require.Error(t, err)
			assert.Nil(t, conn)
			assert.Contains(t, err.Error(), fmt.Sprintf("%q", version))
		})
	}
}
