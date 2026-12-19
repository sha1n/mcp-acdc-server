package mcp

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type depthParam struct {
	tool    string
	name    string
	entity  string
	def     int
	max     int
	invalid []int
	render  func(*ontology.Graph, ontology.NodeID, int) string
	target  ontology.NodeID
}

var depthParams = []depthParam{
	{tool: ToolNameEntitySubgraph, name: "depth", entity: "checkout", target: checkoutURI, def: 1, max: 2, invalid: []int{0, -1, 3}, render: ontology.RenderSubgraph},
	{tool: ToolNameBlastRadius, name: "max_depth", entity: "logger", target: loggerURI, def: 3, max: 5, invalid: []int{0, -1, 6}, render: ontology.RenderBlastRadius},
}

func ontologyToolsSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	session, _ := ontologyTestServer(t, domain.Manifest{Server: domain.ManifestServer{Name: "s", Version: "1"}}, ontologyDocs())
	return session
}

func TestOntologyTools_OmittedDepthUsesDefaultOverMCP(t *testing.T) {
	session := ontologyToolsSession(t)
	g := fixtureGraph(t)
	for _, p := range depthParams {
		t.Run(p.tool, func(t *testing.T) {
			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: p.tool, Arguments: map[string]any{"entity": p.entity}})

			require.NoError(t, err)
			require.False(t, res.IsError, "%v", res.Content)
			assert.Equal(t, p.render(g, p.target, p.def), toolText(t, res))
		})
	}
}

func TestOntologyTools_ValidDepthIsHonouredOverMCP(t *testing.T) {
	session := ontologyToolsSession(t)
	g := fixtureGraph(t)
	for _, p := range depthParams {
		for depth := 1; depth <= p.max; depth++ {
			t.Run(fmt.Sprintf("%s/%s=%d", p.tool, p.name, depth), func(t *testing.T) {
				res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: p.tool, Arguments: map[string]any{"entity": p.entity, p.name: depth}})

				require.NoError(t, err)
				require.False(t, res.IsError, "%v", res.Content)
				assert.Equal(t, p.render(g, p.target, depth), toolText(t, res))
			})
		}
	}
}

func TestOntologyTools_ZeroOrOutOfRangeDepthIsRejectedOverMCP(t *testing.T) {
	session := ontologyToolsSession(t)
	for _, p := range depthParams {
		for _, depth := range p.invalid {
			t.Run(fmt.Sprintf("%s/%s=%d", p.tool, p.name, depth), func(t *testing.T) {
				res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: p.tool, Arguments: map[string]any{"entity": p.entity, p.name: depth}})

				if err != nil {
					assert.Contains(t, err.Error(), p.name)
					return
				}
				require.True(t, res.IsError, "%s=%d must be rejected, got %v", p.name, depth, res.Content)
				assert.Contains(t, toolText(t, res), p.name)
			})
		}
	}
}
