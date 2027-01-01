package guard_test

import (
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/ontology/guard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	alphaID    ontology.NodeID = "acdc://services/alpha/README"
	alphaAPIID ontology.NodeID = "acdc://services/alpha/api/CONTRACT"
	betaID     ontology.NodeID = "acdc://services/beta/README"
	hubID      ontology.NodeID = "acdc://libs/hub/README"
)

// misdeclaredImplementsGraph: alpha implements its contract alpha-api and,
// wrongly, the module beta and the utility hub; implements only grants rights
// over contracts.
func misdeclaredImplementsGraph(t *testing.T) *ontology.Graph {
	t.Helper()
	g, _ := ontology.Build([]domain.Document{
		entity(alphaID, domain.OntologySpec{
			ID: "alpha", Type: domain.EntityModule,
			Owns:      []string{"services/alpha/**"},
			Relations: rels{domain.RelationImplements: {"alpha-api", "beta", "hub"}},
		}),
		entity(alphaAPIID, domain.OntologySpec{
			ID: "alpha-api", Type: domain.EntityContract,
			Owns: []string{"services/alpha/api/**"},
		}),
		entity(betaID, domain.OntologySpec{
			ID: "beta", Type: domain.EntityModule,
			Owns: []string{"services/beta/**"},
		}),
		entity(hubID, domain.OntologySpec{
			ID: "hub", Type: domain.EntityModule, UtilityHub: true,
			Owns: []string{"libs/hub/**"},
		}),
	})
	return g
}

func TestCheck_ImplementsOfANonContractGrantsNoAccess(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		owner ontology.NodeID
		label string
	}{
		{"module implements module", "services/beta/main.go", betaID, "beta"},
		{"module implements utility hub", "libs/hub/log.go", hubID, "hub"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := guard.NewChecker(misdeclaredImplementsGraph(t)).Check("alpha", tt.path)
			require.NoError(t, err)

			assert.False(t, d.Allowed)
			assert.Equal(t, tt.owner, d.Owner)
			assert.Equal(t, []ontology.NodeID{tt.owner}, d.OwnerModules)
			assert.Empty(t, d.Contracts)
			assert.Equal(t,
				tt.path+" is owned by module "+tt.label+". "+
					"Do not edit it from alpha; it exposes no public contracts, coordinate with its owners.",
				d.Message)
		})
	}
}

func TestCheck_ContractsListOnlyContractTargetsOfImplements(t *testing.T) {
	d, err := guard.NewChecker(misdeclaredImplementsGraph(t)).Check("beta", "services/alpha/main.go")
	require.NoError(t, err)

	assert.Equal(t, guard.Decision{
		Allowed:      false,
		Owner:        alphaID,
		OwnerModules: []ontology.NodeID{alphaID},
		Contracts:    []ontology.NodeID{alphaAPIID},
		Message: "services/alpha/main.go is owned by module alpha. " +
			"Do not edit it from beta; use its public contracts: alpha-api.",
	}, d)
}

const (
	dupWinnerID ontology.NodeID = "acdc://services/a-dup/README"
	dupLoserID  ontology.NodeID = "acdc://services/b-dup/README"
)

// duplicateAliasGraph: two modules declare alias "dup"; the first in sorted
// ID order (a-dup) keeps it.
func duplicateAliasGraph(t *testing.T) *ontology.Graph {
	t.Helper()
	g, diags := ontology.Build([]domain.Document{
		entity(dupWinnerID, domain.OntologySpec{
			ID: "dup", Type: domain.EntityModule,
			Owns: []string{"services/a-dup/**"},
		}),
		entity(dupLoserID, domain.OntologySpec{
			ID: "dup", Type: domain.EntityModule,
			Owns: []string{"services/b-dup/**"},
		}),
	})
	require.Len(t, diags.DuplicateAlias, 1)
	return g
}

func TestCheck_DuplicateAliasLoserIsNamedByURI(t *testing.T) {
	tests := []struct {
		name    string
		active  string
		path    string
		message string
	}{
		{
			"loser is the denied owner", "dup", "services/b-dup/main.go",
			"services/b-dup/main.go is owned by module " + string(dupLoserID) + ". " +
				"Do not edit it from dup; it exposes no public contracts, coordinate with its owners.",
		},
		{
			"loser is the active module", string(dupLoserID), "services/a-dup/main.go",
			"services/a-dup/main.go is owned by module dup. " +
				"Do not edit it from " + string(dupLoserID) + "; it exposes no public contracts, coordinate with its owners.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := guard.NewChecker(duplicateAliasGraph(t)).Check(tt.active, tt.path)
			require.NoError(t, err)

			assert.False(t, d.Allowed)
			assert.Equal(t, tt.message, d.Message)
		})
	}
}
