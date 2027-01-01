package resources

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
)

var (
	ErrUnknownResource = errors.New("unknown resource")
	ErrUnknownFragment = errors.New("unknown resource fragment")
)

// ContentTransformer transforms resource content before it is returned.
// It receives the raw content and the source containing the resource.
type ContentTransformer func(content string, def domain.Document) string

// Option configures a ResourceProvider.
type Option func(*ResourceProvider)

// WithTransformer adds a content transformer to the provider.
// Multiple transformers are applied in the order they are added.
func WithTransformer(transformer ContentTransformer) Option {
	return func(provider *ResourceProvider) {
		provider.transformers = append(provider.transformers, transformer)
	}
}

// ResourceProvider is an immutable catalog of discovered sources and chunks.
type ResourceProvider struct {
	sources      []domain.Document
	chunks       []domain.Chunk
	sourceByURI  map[string]domain.Document
	sourceByPath map[string]domain.Document
	chunkByURI   map[string]domain.Chunk
	sectionByURI map[string][]domain.Chunk
	transformers []ContentTransformer
	ontology     *ontology.Graph
	ontologyDiag ontology.Diagnostics
}

// NewResourceProvider creates an immutable source and chunk catalog.
func NewResourceProvider(sources []domain.Document, chunks []domain.Chunk, opts ...Option) (*ResourceProvider, error) {
	provider := &ResourceProvider{
		sources:      make([]domain.Document, 0, len(sources)),
		chunks:       make([]domain.Chunk, 0, len(chunks)),
		sourceByURI:  make(map[string]domain.Document, len(sources)),
		sourceByPath: make(map[string]domain.Document, len(sources)),
		chunkByURI:   make(map[string]domain.Chunk, len(chunks)),
		sectionByURI: make(map[string][]domain.Chunk),
	}

	for _, source := range sources {
		if _, exists := provider.sourceByURI[source.URI]; exists {
			return nil, fmt.Errorf("duplicate source URI: %s", source.URI)
		}
		copy := cloneSource(source)
		provider.sources = append(provider.sources, copy)
		provider.sourceByURI[copy.URI] = copy
		if copy.RelativePath != "" {
			provider.sourceByPath[filepath.ToSlash(copy.RelativePath)] = copy
		}
	}

	chunkIDs := make(map[string]struct{}, len(chunks))
	for _, chunk := range chunks {
		if _, exists := chunkIDs[chunk.ID]; exists {
			return nil, fmt.Errorf("duplicate chunk ID: %s", chunk.ID)
		}
		if _, exists := provider.chunkByURI[chunk.ChunkURI]; exists {
			return nil, fmt.Errorf("duplicate chunk URI: %s", chunk.ChunkURI)
		}
		chunkIDs[chunk.ID] = struct{}{}
		copy := cloneChunk(chunk)
		provider.chunks = append(provider.chunks, copy)
		provider.chunkByURI[copy.ChunkURI] = copy
		sectionURI := copy.SourceURI + "#" + copy.SectionFragment
		provider.sectionByURI[sectionURI] = append(provider.sectionByURI[sectionURI], copy)
	}

	provider.ontology, provider.ontologyDiag = ontology.Build(provider.sources)

	for _, option := range opts {
		option(provider)
	}
	return provider, nil
}

// Current returns p itself: a standalone snapshot is always its own current
// snapshot, which lets it serve where a CatalogHolder is expected.
func (p *ResourceProvider) Current() *ResourceProvider {
	return p
}

// Ontology returns the ontology graph built from this snapshot's documents.
func (p *ResourceProvider) Ontology() *ontology.Graph {
	return p.ontology
}

// OntologyDiagnostics returns a copy of the problems found while building
// the graph; callers may modify the result without affecting the provider.
func (p *ResourceProvider) OntologyDiagnostics() ontology.Diagnostics {
	return ontology.Diagnostics{
		Dangling:       slices.Clone(p.ontologyDiag.Dangling),
		DuplicateAlias: slices.Clone(p.ontologyDiag.DuplicateAlias),
		OwnsConflicts:  slices.Clone(p.ontologyDiag.OwnsConflicts),
	}
}

// ListResources lists all available source resources.
func (p *ResourceProvider) ListResources() []mcp.Resource {
	resources := make([]mcp.Resource, len(p.sources))
	for i, source := range p.sources {
		resources[i] = mcp.Resource{
			URI:         source.URI,
			Name:        source.Name,
			Description: source.Description,
			MIMEType:    source.MIMEType,
		}
	}
	return resources
}

// Source returns a copy of the document registered under uri.
func (p *ResourceProvider) Source(uri string) (domain.Document, bool) {
	return lookupSource(p.sourceByURI, uri)
}

// SourceWithContent returns a copy of the document registered under uri
// together with its content as ReadResource serves it.
func (p *ResourceProvider) SourceWithContent(uri string) (domain.Document, string, bool) {
	source, ok := p.sourceByURI[uri]
	if !ok {
		return domain.Document{}, "", false
	}
	return cloneSource(source), p.transform(source.Content, source), true
}

// SourceByPath returns a copy of the document at the catalog-relative slash path.
func (p *ResourceProvider) SourceByPath(relativePath string) (domain.Document, bool) {
	return lookupSource(p.sourceByPath, relativePath)
}

func lookupSource(index map[string]domain.Document, key string) (domain.Document, bool) {
	source, ok := index[key]
	if !ok {
		return domain.Document{}, false
	}
	return cloneSource(source), true
}

// ReadResource reads a source, exact chunk, or logical section URI.
func (p *ResourceProvider) ReadResource(uri string) (string, error) {
	if source, ok := p.sourceByURI[uri]; ok {
		return p.transform(source.Content, source), nil
	}
	if chunk, ok := p.chunkByURI[uri]; ok {
		return p.transform(chunk.Content, p.chunkSource(chunk)), nil
	}
	if chunks, ok := p.sectionByURI[uri]; ok {
		parts := make([]string, len(chunks))
		for i, chunk := range chunks {
			parts[i] = chunk.Content
		}
		return p.transform(strings.Join(parts, "\n\n"), p.chunkSource(chunks[0])), nil
	}

	base, _, hasFragment := strings.Cut(uri, "#")
	if _, exists := p.sourceByURI[base]; hasFragment && exists {
		return "", fmt.Errorf("%w: %s", ErrUnknownFragment, uri)
	}
	return "", fmt.Errorf("%w: %s", ErrUnknownResource, uri)
}

// StreamChunks streams transformed copies in deterministic discovery order.
func (p *ResourceProvider) StreamChunks(ctx context.Context, ch chan<- domain.Chunk) error {
	for _, catalogChunk := range p.chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := cloneChunk(catalogChunk)
		chunk.Content = p.transform(chunk.Content, p.chunkSource(chunk))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ch <- chunk:
		}
	}
	return nil
}

func (p *ResourceProvider) transform(body string, source domain.Document) string {
	for _, transformer := range p.transformers {
		body = transformer(body, source)
	}
	return body
}

func (p *ResourceProvider) chunkSource(chunk domain.Chunk) domain.Document {
	if source, ok := p.sourceByURI[chunk.SourceURI]; ok {
		return source
	}
	return domain.Document{ID: chunk.SourceID, URI: chunk.SourceURI}
}

func cloneSource(source domain.Document) domain.Document {
	source.Keywords = append([]string(nil), source.Keywords...)
	source.PathLabels = append([]string(nil), source.PathLabels...)
	source.Ontology = cloneOntology(source.Ontology)
	return source
}

func cloneOntology(spec *domain.OntologySpec) *domain.OntologySpec {
	if spec == nil {
		return nil
	}
	clone := *spec
	clone.Owns = slices.Clone(spec.Owns)
	if spec.Relations != nil {
		clone.Relations = make(map[domain.RelationType][]string, len(spec.Relations))
		for relation, targets := range spec.Relations {
			clone.Relations[relation] = slices.Clone(targets)
		}
	}
	return &clone
}

func cloneChunk(chunk domain.Chunk) domain.Chunk {
	chunk.PathLabels = append([]string(nil), chunk.PathLabels...)
	chunk.HeadingPath = append([]string(nil), chunk.HeadingPath...)
	chunk.Keywords = append([]string(nil), chunk.Keywords...)
	return chunk
}
