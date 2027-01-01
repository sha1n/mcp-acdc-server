package ontology_test

import (
	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

type rels = map[domain.RelationType][]string

func entity(uri string, spec domain.OntologySpec) domain.Document {
	return domain.Document{
		URI:          uri,
		Name:         "Title of " + uri,
		Description:  "Description of " + uri,
		RelativePath: uri[len("acdc://"):] + ".md",
		Fingerprint:  "hash-" + uri,
		Ontology:     &spec,
	}
}

func plainDoc(uri string) domain.Document {
	return domain.Document{URI: uri, Name: uri, RelativePath: uri[len("acdc://"):] + ".md"}
}

// monorepoDocs mirrors the checkout/pricing slice of examples/monorepo-ontology.
func monorepoDocs() []domain.Document {
	return []domain.Document{
		entity("acdc://services/checkout/README", domain.OntologySpec{
			ID: "checkout", Type: domain.EntityModule,
			Owns: []string{"services/checkout/**"},
			Relations: rels{
				domain.RelationDependsOn:  {"logger", "pricing"},
				domain.RelationImplements: {"checkout-api"},
			},
		}),
		entity("acdc://services/checkout/api/CONTRACT", domain.OntologySpec{
			ID: "checkout-api", Type: domain.EntityContract,
			Owns:      []string{"services/checkout/api/**"},
			Relations: rels{domain.RelationDependsOn: {"logger"}},
		}),
		entity("acdc://services/pricing/README", domain.OntologySpec{
			ID: "pricing", Type: domain.EntityModule,
			Owns:      []string{"services/pricing/**"},
			Relations: rels{domain.RelationDependsOn: {"logger"}},
		}),
		entity("acdc://libs/logger/README", domain.OntologySpec{
			ID: "logger", Type: domain.EntityModule, UtilityHub: true,
			Owns: []string{"libs/logger/**"},
		}),
		entity("acdc://docs/invariants/cents", domain.OntologySpec{
			Type:      domain.EntityInvariant,
			Owns:      []string{"docs/**"},
			Relations: rels{domain.RelationConstrains: {"acdc://services/pricing/README", "checkout"}},
		}),
		entity("acdc://docs/adr/0001", domain.OntologySpec{
			Type:      domain.EntityADR,
			Relations: rels{domain.RelationGoverns: {"checkout", "pricing"}},
		}),
		entity("acdc://docs/adr/0002", domain.OntologySpec{
			Type:      domain.EntityADR,
			Relations: rels{domain.RelationSupersedes: {"acdc://docs/adr/0001#context"}},
		}),
		plainDoc("acdc://docs/guide"),
	}
}

const (
	checkoutID    = "acdc://services/checkout/README"
	checkoutAPIID = "acdc://services/checkout/api/CONTRACT"
	pricingID     = "acdc://services/pricing/README"
	loggerID      = "acdc://libs/logger/README"
	centsID       = "acdc://docs/invariants/cents"
	adr1ID        = "acdc://docs/adr/0001"
	adr2ID        = "acdc://docs/adr/0002"
)
