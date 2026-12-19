package guard_test

import (
	"fmt"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/ontology/guard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type rels = map[domain.RelationType][]string

const (
	checkoutID         ontology.NodeID = "acdc://services/checkout/README"
	checkoutAPIID      ontology.NodeID = "acdc://services/checkout/api/CONTRACT"
	pricingID          ontology.NodeID = "acdc://services/pricing/README"
	pricingV2ID        ontology.NodeID = "acdc://services/pricing-v2/README"
	pricingAPIID       ontology.NodeID = "acdc://services/pricing/api/CONTRACT"
	pricingBatchAPIID  ontology.NodeID = "acdc://services/pricing/batch-api/CONTRACT"
	promotionsID       ontology.NodeID = "acdc://services/promotions/README"
	promotionsAPIID    ontology.NodeID = "acdc://services/promotions/api/CONTRACT"
	loggerID           ontology.NodeID = "acdc://libs/logger/README"
	legacyAPIID        ontology.NodeID = "acdc://services/legacy/api/CONTRACT"
	invariantID        ontology.NodeID = "acdc://docs/invariants/cents"
	pricingInternalSrc                 = "services/pricing/internal/calc.go"
)

func entity(uri ontology.NodeID, spec domain.OntologySpec) domain.Document {
	u := string(uri)
	return domain.Document{
		URI:          u,
		Name:         "Title of " + u,
		RelativePath: u[len("acdc://"):] + ".md",
		Fingerprint:  "hash-" + u,
		Ontology:     &spec,
	}
}

// boundaryGraph: checkout implements checkout-api and depends on pricing-api
// and promotions-api; pricing and pricing-v2 both implement pricing-api;
// promotions-api's paths nest inside promotions'; logger is a utility hub
// without alias or contracts; legacy-api has no implementer.
func boundaryGraph(t *testing.T) *ontology.Graph {
	t.Helper()
	docs := []domain.Document{
		entity(checkoutID, domain.OntologySpec{
			ID: "checkout", Type: domain.EntityModule,
			Owns: []string{"services/checkout/**"},
			Relations: rels{
				domain.RelationDependsOn:  {"pricing-api", "promotions-api", string(loggerID)},
				domain.RelationImplements: {"checkout-api"},
			},
		}),
		entity(checkoutAPIID, domain.OntologySpec{
			ID: "checkout-api", Type: domain.EntityContract,
			Owns: []string{"services/checkout/api/**"},
		}),
		entity(pricingID, domain.OntologySpec{
			ID: "pricing", Type: domain.EntityModule,
			Owns:      []string{"services/pricing/**"},
			Relations: rels{domain.RelationImplements: {"pricing-api", "pricing-batch-api"}},
		}),
		entity(pricingV2ID, domain.OntologySpec{
			ID: "pricing-v2", Type: domain.EntityModule,
			Owns:      []string{"services/pricing-v2/**"},
			Relations: rels{domain.RelationImplements: {"pricing-api"}},
		}),
		entity(pricingAPIID, domain.OntologySpec{
			ID: "pricing-api", Type: domain.EntityContract,
			Owns: []string{"services/pricing/api/**"},
		}),
		entity(pricingBatchAPIID, domain.OntologySpec{
			ID: "pricing-batch-api", Type: domain.EntityContract,
			Owns: []string{"services/pricing/batch-api/**"},
		}),
		entity(promotionsID, domain.OntologySpec{
			ID: "promotions", Type: domain.EntityModule,
			Owns:      []string{"services/promotions/**"},
			Relations: rels{domain.RelationImplements: {"promotions-api"}},
		}),
		entity(promotionsAPIID, domain.OntologySpec{
			ID: "promotions-api", Type: domain.EntityContract,
			Owns: []string{"services/promotions/api/**"},
		}),
		entity(loggerID, domain.OntologySpec{
			Type: domain.EntityModule, UtilityHub: true,
			Owns: []string{"libs/logger/**"},
		}),
		entity(legacyAPIID, domain.OntologySpec{
			ID: "legacy-api", Type: domain.EntityContract,
			Owns: []string{"services/legacy/api/**"},
		}),
		entity(invariantID, domain.OntologySpec{
			ID: "cents", Type: domain.EntityInvariant,
			Relations: rels{domain.RelationConstrains: {"pricing"}},
		}),
	}
	g, _ := ontology.Build(docs)
	return g
}

func check(t *testing.T, active, path string) guard.Decision {
	t.Helper()
	d, err := guard.NewChecker(boundaryGraph(t)).Check(active, path)
	require.NoError(t, err)
	return d
}

func TestCheck_OwnPathIsAllowed(t *testing.T) {
	d := check(t, "checkout", "services/checkout/handler.go")

	assert.Equal(t, guard.Decision{
		Allowed:      true,
		Owner:        checkoutID,
		OwnerModules: []ontology.NodeID{checkoutID},
		Contracts:    []ontology.NodeID{checkoutAPIID},
		Message:      "services/checkout/handler.go is owned by module checkout.",
	}, d)
}

func TestCheck_ActiveModuleMayBeGivenByURI(t *testing.T) {
	d := check(t, string(checkoutID), "services/checkout/handler.go")

	assert.True(t, d.Allowed)
	assert.Equal(t, checkoutID, d.Owner)
	assert.Equal(t, "services/checkout/handler.go is owned by module checkout.", d.Message)
}

func TestCheck_UnownedPathIsAllowed(t *testing.T) {
	d := check(t, "checkout", "tools/build.sh")

	assert.True(t, d.Allowed)
	assert.Empty(t, d.Owner)
	assert.Empty(t, d.OwnerModules)
	assert.Empty(t, d.Contracts)
	assert.Equal(t, "tools/build.sh is not owned by any module or contract.", d.Message)
}

func TestCheck_AllowMessageUsesNormalizedPathAndLabels(t *testing.T) {
	tests := []struct {
		name    string
		active  string
		path    string
		message string
	}{
		{"own module", "checkout", "./services/checkout/../checkout//handler.go",
			"services/checkout/handler.go is owned by module checkout."},
		{"own module by URI", string(checkoutID), "services/checkout/./handler.go",
			"services/checkout/handler.go is owned by module checkout."},
		{"unowned", "checkout", "a/../b/x.go", "b/x.go is not owned by any module or contract."},
		{"implemented contract", "pricing-v2", "services/pricing/x/../api/types.go",
			"services/pricing/api/types.go is part of contract pricing-api, which pricing-v2 implements."},
		{"active module without alias", string(loggerID), "libs/logger//log.go",
			"libs/logger/log.go is owned by module acdc://libs/logger/README."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := check(t, tt.active, tt.path)

			assert.True(t, d.Allowed)
			assert.Equal(t, tt.message, d.Message)
		})
	}
}

func TestCheck_ImplementedContractPathIsAllowed(t *testing.T) {
	tests := []struct {
		name    string
		active  string
		path    string
		owner   ontology.NodeID
		message string
	}{
		{"own contract", "checkout", "services/checkout/api/types.go", checkoutAPIID,
			"services/checkout/api/types.go is part of contract checkout-api, which checkout implements."},
		{"contract nested in own module", "promotions", "services/promotions/api/types.go", promotionsAPIID,
			"services/promotions/api/types.go is part of contract promotions-api, which promotions implements."},
		{"shared contract, second implementer", "pricing-v2", "services/pricing/api/types.go", pricingAPIID,
			"services/pricing/api/types.go is part of contract pricing-api, which pricing-v2 implements."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := check(t, tt.active, tt.path)

			assert.True(t, d.Allowed)
			assert.Equal(t, tt.owner, d.Owner)
			assert.Equal(t, tt.message, d.Message)
		})
	}
}

func TestCheck_DependedOnContractPathIsDenied(t *testing.T) {
	d := check(t, "checkout", "services/pricing/api/types.go")

	assert.Equal(t, guard.Decision{
		Allowed:      false,
		Owner:        pricingAPIID,
		OwnerModules: []ontology.NodeID{pricingV2ID, pricingID},
		Contracts:    []ontology.NodeID{pricingAPIID, pricingBatchAPIID},
		Message: "services/pricing/api/types.go is part of contract pricing-api, implemented by pricing-v2, pricing. " +
			"Do not edit it from checkout; depend on pricing-api instead.",
	}, d)
}

func TestCheck_ContractNestedInAnotherModuleIsDenied(t *testing.T) {
	d := check(t, "checkout", "services/promotions/api/types.go")

	assert.False(t, d.Allowed)
	assert.Equal(t, promotionsAPIID, d.Owner)
	assert.Equal(t, []ontology.NodeID{promotionsID}, d.OwnerModules)
	assert.Equal(t, []ontology.NodeID{promotionsAPIID}, d.Contracts)
	assert.Equal(t,
		"services/promotions/api/types.go is part of contract promotions-api, implemented by promotions. "+
			"Do not edit it from checkout; depend on promotions-api instead.",
		d.Message)
}

func TestCheck_ContractWithoutImplementerIsDenied(t *testing.T) {
	d := check(t, "checkout", "services/legacy/api/types.go")

	assert.False(t, d.Allowed)
	assert.Equal(t, legacyAPIID, d.Owner)
	assert.Empty(t, d.OwnerModules)
	assert.Empty(t, d.Contracts)
	assert.Equal(t,
		"services/legacy/api/types.go is part of contract legacy-api, implemented by no module. "+
			"Do not edit it from checkout; depend on legacy-api instead.",
		d.Message)
}

func TestCheck_OtherModulePathIsDeniedWithItsContracts(t *testing.T) {
	d := check(t, "checkout", pricingInternalSrc)

	assert.Equal(t, guard.Decision{
		Allowed:      false,
		Owner:        pricingID,
		OwnerModules: []ontology.NodeID{pricingID},
		Contracts:    []ontology.NodeID{pricingAPIID, pricingBatchAPIID},
		Message: pricingInternalSrc + " is owned by module pricing. " +
			"Do not edit it from checkout; use its public contracts: pricing-api, pricing-batch-api.",
	}, d)
}

func TestCheck_ModuleImplementingTheContractIsStillDeniedOtherModulePaths(t *testing.T) {
	// pricing-v2 shares pricing-api with pricing but not pricing's internals.
	d := check(t, "pricing-v2", pricingInternalSrc)

	assert.False(t, d.Allowed)
	assert.Equal(t, pricingID, d.Owner)
	assert.Equal(t,
		pricingInternalSrc+" is owned by module pricing. "+
			"Do not edit it from pricing-v2; use its public contracts: pricing-api, pricing-batch-api.",
		d.Message)
}

func TestCheck_UtilityHubOwnedPathIsDeniedAndModuleWithoutContractsSaysSo(t *testing.T) {
	d := check(t, "checkout", "libs/logger/log.go")

	assert.False(t, d.Allowed)
	assert.Equal(t, loggerID, d.Owner)
	assert.Equal(t, []ontology.NodeID{loggerID}, d.OwnerModules)
	assert.Empty(t, d.Contracts)
	assert.Equal(t,
		"libs/logger/log.go is owned by module acdc://libs/logger/README. "+
			"Do not edit it from checkout; it exposes no public contracts, coordinate with its owners.",
		d.Message)
}

func TestCheck_ActiveModuleWithoutAliasIsNamedByID(t *testing.T) {
	d := check(t, string(loggerID), pricingInternalSrc)

	assert.False(t, d.Allowed)
	assert.Equal(t,
		pricingInternalSrc+" is owned by module pricing. "+
			"Do not edit it from acdc://libs/logger/README; use its public contracts: pricing-api, pricing-batch-api.",
		d.Message)
}

func TestCheck_ActiveModuleMustResolveToAModule(t *testing.T) {
	tests := []struct {
		name   string
		active string
	}{
		{"unknown alias", "billing"},
		{"unknown URI", "acdc://services/billing/README"},
		{"empty", ""},
		{"contract", "pricing-api"},
		{"invariant", "cents"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := guard.NewChecker(boundaryGraph(t)).Check(tt.active, "services/checkout/handler.go")

			require.Error(t, err)
			if tt.active != "" {
				assert.Contains(t, err.Error(), tt.active)
			}
		})
	}
}

func TestCheck_PathIsNormalized(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"leading dot segment", "./services/pricing/internal/calc.go"},
		{"duplicate slashes", "services//pricing/internal//calc.go"},
		{"inner parent segment", "services/checkout/../pricing/internal/calc.go"},
		{"trailing dot segment", "services/pricing/internal/./calc.go"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := check(t, "checkout", tt.path)

			assert.False(t, d.Allowed)
			assert.Equal(t, pricingID, d.Owner)
			assert.Equal(t,
				pricingInternalSrc+" is owned by module pricing. "+
					"Do not edit it from checkout; use its public contracts: pricing-api, pricing-batch-api.",
				d.Message)
		})
	}
}

// Backslashes are separators and drive-qualified paths are absolute on every
// host OS, so the answer does not depend on where the server runs.
func TestCheck_AbsoluteOrEscapingPathIsAnError(t *testing.T) {
	const (
		absolute = "path %q must be relative to the repository root"
		escapes  = "path %q escapes the repository root"
	)
	tests := []struct {
		name    string
		path    string
		message string
	}{
		{"absolute", "/services/pricing/internal/calc.go", absolute},
		{"parent", "..", escapes},
		{"leading parent", "../services/pricing/internal/calc.go", escapes},
		{"escapes after clean", "services/../../pricing/internal/calc.go", escapes},
		{"drive with slashes", "C:/repo/private/x.go", absolute},
		{"drive with backslashes", `C:\repo\x.go`, absolute},
		{"lowercase drive", "c:/services/pricing/internal/calc.go", absolute},
		{"drive relative", "C:services/pricing/internal/calc.go", absolute},
		{"UNC", `\\server\share\x`, absolute},
		{"backslash rooted", `\abs`, absolute},
		{"backslash leading parent", `..\x`, escapes},
		{"backslash escapes after clean", `services\..\..\x.go`, escapes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := guard.NewChecker(boundaryGraph(t)).Check("checkout", tt.path)

			require.Error(t, err)
			assert.EqualError(t, err, fmt.Sprintf(tt.message, tt.path))
		})
	}
}

func TestCheck_BackslashPathIsDeniedLikeSlashPath(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"backslashes", `services\pricing\internal\calc.go`},
		{"mixed separators", `services/pricing\internal/calc.go`},
		{"backslash dot segments", `.\services\checkout\..\pricing\internal\calc.go`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := check(t, "checkout", tt.path)

			assert.Equal(t, guard.Decision{
				Allowed:      false,
				Owner:        pricingID,
				OwnerModules: []ontology.NodeID{pricingID},
				Contracts:    []ontology.NodeID{pricingAPIID, pricingBatchAPIID},
				Message: pricingInternalSrc + " is owned by module pricing. " +
					"Do not edit it from checkout; use its public contracts: pricing-api, pricing-batch-api.",
			}, d)
		})
	}
}

// A file-edit check needs a file: empty input and any path that cleans to
// the repository root are rejected before ownership lookup.
func TestCheck_EmptyOrRootPathIsAnError(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"empty", ""},
		{"dot", "."},
		{"dot slash", "./"},
		{"dir then parent", "dir/.."},
		{"nested back to root", "services/checkout/../.."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := guard.NewChecker(boundaryGraph(t)).Check("checkout", tt.path)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.path)
		})
	}
}
