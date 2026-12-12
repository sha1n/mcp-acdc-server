package mcp

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"text/template"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/prompts"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/sha1n/mcp-acdc-server/internal/search"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateServer(t *testing.T) {
	// Basic smoke test
	serverMeta := domain.ManifestServer{
		Name:         "test-server",
		Version:      "1.0.0",
		Instructions: "Run tests",
	}
	metadata := domain.Manifest{
		Server: serverMeta,
		Tools: []domain.ManifestTool{
			{Name: "search", Description: "Search tool"},
			{Name: "read", Description: "Read tool"},
		},
	}

	resourceProvider, err := resources.NewResourceProvider([]domain.Document{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	promptProvider := prompts.NewPromptProvider([]prompts.PromptDefinition{}, nil)
	searchService := &mockSearcher{}

	server, registrar := CreateServer(slog.New(slog.DiscardHandler), metadata, resourceProvider, promptProvider, searchService, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences}, nil)
	if server == nil {
		t.Fatal("Server should not be nil")
	}
	if registrar == nil {
		t.Fatal("Registrar should not be nil")
	}
}

// TestCreateServer_InstructionsReachClient verifies that server.instructions
// from the metadata is actually delivered to a connected client during MCP
// initialization, not just stored on the Go struct.
func TestCreateServer_InstructionsReachClient(t *testing.T) {
	const wantInstructions = "Search the docs before answering questions about this repository."

	metadata := domain.Manifest{
		Server: domain.ManifestServer{
			Name:         "test-server",
			Version:      "1.0.0",
			Instructions: wantInstructions,
		},
		Tools: []domain.ManifestTool{
			{Name: "search", Description: "Search tool"},
			{Name: "read", Description: "Read tool"},
		},
	}

	resourceProvider, err := resources.NewResourceProvider([]domain.Document{}, nil)
	require.NoError(t, err)
	promptProvider := prompts.NewPromptProvider([]prompts.PromptDefinition{}, nil)

	server, _ := CreateServer(slog.New(slog.DiscardHandler), metadata, resourceProvider, promptProvider, &mockSearcher{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences}, nil)
	require.NotNil(t, server)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	_, err = server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer func() { _ = session.Close() }()

	require.Equal(t, wantInstructions, session.InitializeResult().Instructions)
}

// TestCreateServer_EmptyInstructionsDoesNotBreakCreation ensures an empty
// instructions string (bypassing domain.Validate, which normally requires
// it) does not prevent server creation or client initialization.
func TestCreateServer_EmptyInstructionsDoesNotBreakCreation(t *testing.T) {
	metadata := domain.Manifest{
		Server: domain.ManifestServer{
			Name:         "test-server",
			Version:      "1.0.0",
			Instructions: "",
		},
		Tools: []domain.ManifestTool{
			{Name: "search", Description: "Search tool"},
			{Name: "read", Description: "Read tool"},
		},
	}

	resourceProvider, err := resources.NewResourceProvider([]domain.Document{}, nil)
	require.NoError(t, err)
	promptProvider := prompts.NewPromptProvider([]prompts.PromptDefinition{}, nil)

	server, _ := CreateServer(slog.New(slog.DiscardHandler), metadata, resourceProvider, promptProvider, &mockSearcher{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences}, nil)
	require.NotNil(t, server)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	_, err = server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer func() { _ = session.Close() }()

	require.Empty(t, session.InitializeResult().Instructions)
}

type mockSearcher struct{}

func (m *mockSearcher) Search(_ context.Context, query string, candidateLimit int) ([]search.SearchResult, error) {
	return nil, nil
}

func (m *mockSearcher) Close() {}

func (m *mockSearcher) Index(ctx context.Context, chunks <-chan domain.Chunk) error {
	for range chunks {
		// drain
	}
	return nil
}

// TestCreateServer_InitializeCapabilities pins the capabilities advertised in
// the initialize result. The tool list is fixed for the process lifetime, so
// tools.listChanged must not be advertised, while prompts and resources keep
// listChanged because the catalog can change at runtime.
func TestCreateServer_InitializeCapabilities(t *testing.T) {
	metadata := domain.Manifest{
		Server: domain.ManifestServer{
			Name:         "test-server",
			Version:      "1.0.0",
			Instructions: "Run tests",
		},
		Tools: []domain.ManifestTool{
			{Name: "search", Description: "Search tool"},
			{Name: "read", Description: "Read tool"},
		},
	}

	resourceProvider, err := resources.NewResourceProvider([]domain.Document{
		{
			Name:        "Test Resource",
			URI:         "acdc://test-resource",
			Description: "A test resource",
			MIMEType:    "text/markdown",
			Content:     "# Test Content",
		},
	}, nil)
	require.NoError(t, err)

	tmpl, err := template.New("test-prompt").Parse("Hello")
	require.NoError(t, err)
	promptProvider := prompts.NewPromptProvider([]prompts.PromptDefinition{
		{Name: "test-prompt", Description: "A test prompt", Template: tmpl},
	}, content.NewContentProvider(t.TempDir()))

	caps, capsMap := initializeCapabilities(t, metadata, resourceProvider, promptProvider)

	assert.Contains(t, capsMap, "logging", "logging capability must be advertised")
	if assert.NotNil(t, caps.Prompts, "prompts capability must be advertised") {
		assert.True(t, caps.Prompts.ListChanged, "prompts.listChanged must be true")
	}
	if assert.NotNil(t, caps.Resources, "resources capability must be advertised") {
		assert.True(t, caps.Resources.ListChanged, "resources.listChanged must be true")
	}
	if assert.NotNil(t, caps.Tools, "tools capability must be advertised") {
		assert.False(t, caps.Tools.ListChanged, "tools.listChanged must be false: the tool list is fixed for the process lifetime")
	}
}

func TestCreateServer_InitializeCapabilitiesWithEmptyCatalog(t *testing.T) {
	metadata := domain.Manifest{
		Server: domain.ManifestServer{Name: "test-server", Version: "1.0.0"},
	}
	resourceProvider, err := resources.NewResourceProvider(nil, nil)
	require.NoError(t, err)
	promptProvider := prompts.NewPromptProvider(nil, content.NewContentProvider(t.TempDir()))

	caps, capsMap := initializeCapabilities(t, metadata, resourceProvider, promptProvider)

	assert.Contains(t, capsMap, "logging", "logging capability must be advertised")
	assert.Nil(t, caps.Prompts, "prompts capability must not be advertised without prompts")
	assert.Nil(t, caps.Resources, "resources capability must not be advertised without resources")
	if assert.NotNil(t, caps.Tools, "tools capability must be advertised") {
		assert.False(t, caps.Tools.ListChanged, "tools.listChanged must be false")
	}
}

// initializeCapabilities returns the capabilities from the initialize result,
// both typed and as a JSON map: the Go Logging field is deprecated (SEP-2577)
// while the server still advertises it, so logging is checked via JSON.
func initializeCapabilities(t *testing.T, metadata domain.Manifest, resourceProvider resources.Catalog, promptProvider *prompts.PromptProvider) (*mcp.ServerCapabilities, map[string]json.RawMessage) {
	t.Helper()
	server, _ := CreateServer(slog.New(slog.DiscardHandler), metadata, resourceProvider, promptProvider, &mockSearcher{}, config.SearchSettings{MaxResults: 10, ResultMode: config.SearchResultModeReferences}, nil)
	require.NotNil(t, server)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	_, err := server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	caps := session.InitializeResult().Capabilities
	require.NotNil(t, caps)

	capsJSON, err := json.Marshal(caps)
	require.NoError(t, err)
	var capsMap map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(capsJSON, &capsMap))
	return caps, capsMap
}
