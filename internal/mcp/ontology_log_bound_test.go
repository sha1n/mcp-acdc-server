package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const maxLoggedArgBytes = 256

// oversizedArg is longer than the bound, and "é" starting at odd offsets
// after prefix "a" puts byte 256 inside a rune, so the cut backs off to 255.
func oversizedArg(prefix string) string {
	return prefix + "a" + strings.Repeat("é", 400)
}

type toolCall func(ctx context.Context, logger *slog.Logger) error

func jsonLogRecords(t *testing.T, ctx context.Context, call toolCall) (map[string]map[string]any, error) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	callErr := call(ctx, logger)

	records := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records[record["msg"].(string)] = record
	}
	return records, callErr
}

func requireBoundedArg(t *testing.T, record map[string]any, name, value string) {
	t.Helper()
	logged, ok := record[name].(string)
	require.True(t, ok, "record carries a %s attribute", name)
	assert.True(t, utf8.ValidString(logged), "%s is valid UTF-8", name)
	assert.LessOrEqual(t, len(logged), maxLoggedArgBytes, "%s is bounded", name)
	assert.True(t, strings.HasPrefix(value, logged), "%s is a prefix of the argument", name)
	assert.Greater(t, len(logged), maxLoggedArgBytes-utf8.UTFMax, "%s keeps all whole runes up to the bound", name)
	assert.EqualValues(t, len(value), record[name+"_bytes"], "%s_bytes", name)
	assert.Equal(t, true, record[name+"_truncated"], "%s_truncated", name)
}

func cancelledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestOntologyTools_RequestLogBoundsArguments(t *testing.T) {
	entity := oversizedArg("")
	activeModule := oversizedArg("m")
	path := oversizedArg("/abs/")

	subgraph := func(ctx context.Context, logger *slog.Logger) error {
		handler := NewEntitySubgraphToolHandler(logger, &countingGraphSource{graph: fixtureGraph(t)}, noopRevalidator{})
		_, _, err := handler(ctx, &mcp.CallToolRequest{}, EntitySubgraphArgument{Entity: entity})
		return err
	}
	blast := func(ctx context.Context, logger *slog.Logger) error {
		handler := NewBlastRadiusToolHandler(logger, &countingGraphSource{graph: fixtureGraph(t)}, noopRevalidator{})
		_, _, err := handler(ctx, &mcp.CallToolRequest{}, BlastRadiusArgument{Entity: entity})
		return err
	}
	boundaryCall := func(module string) toolCall {
		return func(ctx context.Context, logger *slog.Logger) error {
			handler := NewCheckBoundaryToolHandler(logger, &countingGraphSource{graph: fixtureGraph(t)}, noopRevalidator{})
			_, _, err := handler(ctx, &mcp.CallToolRequest{}, CheckBoundaryArgument{ActiveModule: module, Path: path})
			return err
		}
	}
	boundary := boundaryCall(activeModule)

	tests := []struct {
		name    string
		ctx     context.Context
		call    toolCall
		msg     string
		args    map[string]string
		wantErr string
	}{
		{name: "subgraph unknown entity", ctx: context.Background(), call: subgraph, msg: "Entity subgraph request", args: map[string]string{"entity": entity}},
		{name: "subgraph cancelled", ctx: cancelledContext(), call: subgraph, msg: "Entity subgraph request", args: map[string]string{"entity": entity}},
		{name: "blast radius unknown entity", ctx: context.Background(), call: blast, msg: "Blast radius request", args: map[string]string{"entity": entity}},
		{name: "blast radius cancelled", ctx: cancelledContext(), call: blast, msg: "Blast radius request", args: map[string]string{"entity": entity}},
		{name: "check boundary unknown module", ctx: context.Background(), call: boundary, msg: "Check boundary request", args: map[string]string{"active_module": activeModule, "path": path}, wantErr: "is not a known entity"},
		{name: "check boundary absolute path", ctx: context.Background(), call: boundaryCall("checkout"), msg: "Check boundary request", args: map[string]string{"path": path}, wantErr: "must be relative to the repository root"},
		{name: "check boundary cancelled", ctx: cancelledContext(), call: boundary, msg: "Check boundary request", args: map[string]string{"active_module": activeModule, "path": path}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records, err := jsonLogRecords(t, tt.ctx, tt.call)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			}

			record, ok := records[tt.msg]
			require.True(t, ok, "%s is logged", tt.msg)
			assert.Equal(t, "INFO", record["level"])
			for name, value := range tt.args {
				requireBoundedArg(t, record, name, value)
			}
		})
	}
}

func TestOntologyTools_RequestLogKeepsShortArguments(t *testing.T) {
	records, _ := jsonLogRecords(t, context.Background(), func(ctx context.Context, logger *slog.Logger) error {
		handler := NewCheckBoundaryToolHandler(logger, &countingGraphSource{graph: fixtureGraph(t)}, noopRevalidator{})
		_, _, err := handler(ctx, &mcp.CallToolRequest{}, CheckBoundaryArgument{ActiveModule: "checkout", Path: "services/checkout/x.go"})
		return err
	})

	record := records["Check boundary request"]
	require.NotNil(t, record)
	assert.Equal(t, "checkout", record["active_module"])
	assert.EqualValues(t, len("checkout"), record["active_module_bytes"])
	assert.Equal(t, false, record["active_module_truncated"])
	assert.Equal(t, "services/checkout/x.go", record["path"])
	assert.EqualValues(t, len("services/checkout/x.go"), record["path_bytes"])
	assert.Equal(t, false, record["path_truncated"])
}
