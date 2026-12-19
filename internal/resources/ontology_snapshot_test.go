package resources

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ontologyEntity(uri string, spec domain.OntologySpec) domain.Document {
	return domain.Document{
		ID:           uri,
		URI:          uri,
		Name:         "Title of " + uri,
		Description:  "Description of " + uri,
		RelativePath: strings.TrimPrefix(uri, "acdc://") + ".md",
		Fingerprint:  "hash-" + uri,
		Ontology:     &spec,
	}
}

func plainDocument(uri string) domain.Document {
	return domain.Document{ID: uri, URI: uri, Name: uri, RelativePath: strings.TrimPrefix(uri, "acdc://") + ".md"}
}

// generationDocs returns a module depending on a contract plus one plain
// document, all under acdc://<prefix>/, so a reader can tell which
// generation a graph or catalog belongs to.
func generationDocs(prefix string) []domain.Document {
	return []domain.Document{
		ontologyEntity("acdc://"+prefix+"/module", domain.OntologySpec{
			ID: prefix + "-module", Type: domain.EntityModule,
			Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {prefix + "-contract"}},
		}),
		ontologyEntity("acdc://"+prefix+"/contract", domain.OntologySpec{ID: prefix + "-contract", Type: domain.EntityContract}),
		plainDocument("acdc://" + prefix + "/notes"),
	}
}

func nodeIDs(g *ontology.Graph) []string {
	var ids []string
	for _, node := range g.Nodes() {
		ids = append(ids, string(node.ID))
	}
	return ids
}

func TestResourceProvider_Ontology_BuildsGraphFromDocuments(t *testing.T) {
	provider, err := NewResourceProvider(generationDocs("g1"), nil)
	require.NoError(t, err)

	graph := provider.Ontology()

	require.NotNil(t, graph)
	require.Equal(t, []string{"acdc://g1/contract", "acdc://g1/module"}, nodeIDs(graph))
	require.Equal(t, []ontology.Edge{{From: "acdc://g1/module", To: "acdc://g1/contract", Type: domain.RelationDependsOn}},
		graph.Out("acdc://g1/module"))
}

func TestResourceProvider_Ontology_EmptyGraphWhenNoEntities(t *testing.T) {
	for name, docs := range map[string][]domain.Document{
		"no documents":    nil,
		"plain documents": {plainDocument("acdc://a"), plainDocument("acdc://b")},
	} {
		t.Run(name, func(t *testing.T) {
			provider, err := NewResourceProvider(docs, nil)
			require.NoError(t, err)

			graph := provider.Ontology()

			require.NotNil(t, graph)
			require.Empty(t, graph.Nodes())
		})
	}
}

func TestResourceProvider_OntologyDiagnostics_ReportsBuildProblems(t *testing.T) {
	docs := []domain.Document{
		ontologyEntity("acdc://module", domain.OntologySpec{
			Type:      domain.EntityModule,
			Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {"missing"}},
		}),
	}
	provider, err := NewResourceProvider(docs, nil)
	require.NoError(t, err)

	diags := provider.OntologyDiagnostics()

	require.Len(t, diags.Dangling, 1)
	require.Equal(t, "missing", diags.Dangling[0].Target)
}

func TestResourceProvider_OntologyDiagnostics_ReturnsIndependentCopy(t *testing.T) {
	docs := []domain.Document{
		ontologyEntity("acdc://a", domain.OntologySpec{
			ID: "dup", Type: domain.EntityModule, Owns: []string{"svc/*.go"},
			Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {"missing"}},
		}),
		ontologyEntity("acdc://b", domain.OntologySpec{
			ID: "dup", Type: domain.EntityModule, Owns: []string{"svc/*.go"},
		}),
	}
	provider, err := NewResourceProvider(docs, nil)
	require.NoError(t, err)

	first := provider.OntologyDiagnostics()
	require.NotEmpty(t, first.Dangling)
	require.NotEmpty(t, first.DuplicateAlias)
	require.NotEmpty(t, first.OwnsConflicts)
	want := ontology.Diagnostics{
		Dangling:       append([]ontology.Unresolved(nil), first.Dangling...),
		DuplicateAlias: append([]string(nil), first.DuplicateAlias...),
		OwnsConflicts:  append([]string(nil), first.OwnsConflicts...),
	}

	first.Dangling[0].Target = "mutated"
	first.DuplicateAlias[0] = "mutated"
	first.OwnsConflicts[0] = "mutated"

	assert.Equal(t, want, provider.OntologyDiagnostics())
}

func TestCatalogHolder_Ontology_ReturnsSwappedSnapshotGraph(t *testing.T) {
	first, err := NewResourceProvider(generationDocs("g1"), nil)
	require.NoError(t, err)
	second, err := NewResourceProvider(generationDocs("g2"), nil)
	require.NoError(t, err)
	holder := NewCatalogHolder(first)

	require.NotNil(t, holder.Ontology())
	require.Same(t, first.Ontology(), holder.Ontology())

	holder.Swap(second)

	require.Same(t, second.Ontology(), holder.Ontology())
	require.Equal(t, []string{"acdc://g2/contract", "acdc://g2/module"}, nodeIDs(holder.Ontology()))
}

// Run under -race: readers must never observe a graph from a different
// snapshot than the catalog it is published with.
func TestCatalogHolder_Ontology_ConsistentWithCatalogUnderConcurrentSwap(t *testing.T) {
	providers := map[string]*ResourceProvider{}
	for _, prefix := range []string{"g1", "g2"} {
		provider, err := NewResourceProvider(generationDocs(prefix), nil)
		require.NoError(t, err)
		require.NotNil(t, provider.Ontology())
		providers[prefix] = provider
	}
	holder := NewCatalogHolder(providers["g1"])

	const readers = 8
	const reads = 500
	var stop atomic.Bool
	var swapper sync.WaitGroup
	swapper.Add(1)
	go func() {
		defer swapper.Done()
		for i := 0; !stop.Load(); i++ {
			holder.Swap(providers[[]string{"g1", "g2"}[i%2]])
		}
	}()

	var wg sync.WaitGroup
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range reads {
				graph := holder.Ontology()
				if !assert.True(t, graph == providers["g1"].Ontology() || graph == providers["g2"].Ontology(),
					"holder graph must belong to a published snapshot") {
					return
				}

				snapshot := holder.Current()
				resources := snapshot.ListResources()
				if !assert.NotEmpty(t, resources) {
					return
				}
				prefix := strings.SplitN(strings.TrimPrefix(resources[0].URI, "acdc://"), "/", 2)[0]
				if !assert.Same(t, providers[prefix].Ontology(), snapshot.Ontology(),
					"snapshot graph must match its catalog generation %s", prefix) {
					return
				}
				for _, id := range nodeIDs(snapshot.Ontology()) {
					assert.True(t, strings.HasPrefix(id, "acdc://"+prefix+"/"), "node %s is not from generation %s", id, prefix)
				}
			}
		}()
	}
	wg.Wait()
	stop.Store(true)
	swapper.Wait()
}
