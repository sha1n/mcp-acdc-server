package sharedserver

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/tests/integration/testkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOntology_SharedServerSessionsCallEntitySubgraphConcurrently(t *testing.T) {
	const sessions = 2
	contentDir := t.TempDir()
	require.NoError(t, os.CopyFS(contentDir, os.DirFS("../../../examples/monorepo-ontology")))
	// A linger nobody can outwait keeps both sessions on one shared server.
	args := testkit.SharedLaunchArgs(contentDir, "--shared-server-linger", "1h")
	h := testkit.NewSharedServerHarness(t)
	gate := testkit.NewLaunchGate()
	launches := make([]*testkit.LaunchUnderTest, sessions)
	for i := range launches {
		launches[i] = h.LaunchBehind(gate, args...)
	}
	gate.Release()

	ctx, cancel := context.WithTimeout(context.Background(), testkit.SharedServerDeadline)
	defer cancel()
	clients := make([]*mcp.ClientSession, sessions)
	for i, l := range launches {
		clients[i] = l.Connect(ctx)
	}

	texts := make([]string, sessions)
	errs := make([]error, sessions)
	var wg sync.WaitGroup
	for i, session := range clients {
		wg.Go(func() {
			texts[i], errs[i] = entitySubgraphText(ctx, session, "checkout")
		})
	}
	wg.Wait()

	for i := range clients {
		require.NoError(t, errs[i], "session %d", i)
		assert.Contains(t, texts[i], "- URI: acdc://services/checkout/README", "session %d", i)
		assert.Contains(t, texts[i], "depends_on → [Pricing Service](acdc://services/pricing/README)", "session %d", i)
	}
	assert.Equal(t, texts[0], texts[1], "both sessions read the same graph snapshot")
	assert.Equal(t, 1, h.Builds(), "both sessions must share one server")
}

func entitySubgraphText(ctx context.Context, session *mcp.ClientSession, entity string) (string, error) {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_entity_subgraph",
		Arguments: map[string]any{"entity": entity},
	})
	if err != nil {
		return "", err
	}
	for _, item := range result.Content {
		if text, ok := item.(*mcp.TextContent); ok {
			if result.IsError {
				return "", fmt.Errorf("get_entity_subgraph %s failed: %s", entity, text.Text)
			}
			return text.Text, nil
		}
	}
	return "", fmt.Errorf("get_entity_subgraph %s returned no text content", entity)
}
