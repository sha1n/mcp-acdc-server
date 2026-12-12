package search

import (
	"context"
	"math"
	"sort"
	"strings"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/sha1n/mcp-acdc-server/internal/content"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// labelsField holds each chunk's normalised labels as whole-value keyword
// terms, so a label filter is an exact match and never a token match.
const labelsField = "labels"

var documentOrder = []string{domain.FieldSourceURI, domain.FieldStartLine, domain.FieldChunkID}

// markdownField stores each chunk's raw markdown body for display. It is not
// indexed: the content field indexes the body's plain-text projection instead,
// so that markdown syntax such as link destinations is not searchable.
const markdownField = "content_markdown"

// indexedChunk is the document bleve indexes for a chunk: the chunk's own
// fields, with its content replaced by the content's plain-text projection,
// plus its labels, which domain.Chunk derives rather than stores, and its raw
// markdown content.
type indexedChunk struct {
	domain.Chunk
	Labels   []string `json:"labels"`
	Markdown string   `json:"content_markdown"`
	// ContentExact is the content's projection with its block, cell and row
	// boundaries marked; see exactContentText.
	ContentExact string `json:"content_exact"`
	PathExact    string `json:"path_labels_exact"`
}

func newIndexedChunk(chunk domain.Chunk) indexedChunk {
	markdown := chunk.Content
	projection := content.ProjectPlainText(markdown)
	chunk.Content = projection.Text
	return indexedChunk{
		Chunk:        chunk,
		Labels:       chunk.Labels(),
		Markdown:     markdown,
		ContentExact: exactContentText(projection),
		PathExact:    exactPathText(chunk),
	}
}

// LabelledResult is a search result enriched for the web UI.
type LabelledResult struct {
	ChunkID     string
	SourceURI   string
	ChunkURI    string
	SourceTitle string
	SourcePath  string
	HeadingPath []string
	Labels      []string
	StartLine   int
	EndLine     int
	Score       float64
	Snippet     []SnippetSpan
	Content     string
}

// LabelledResults is one page of a labelled search.
type LabelledResults struct {
	Hits []LabelledResult
	// Total counts every chunk matching the query and labels, regardless of
	// the limit that bounds Hits.
	Total int
}

// LabelCount is the number of indexed chunks carrying a label.
type LabelCount struct {
	Name  string
	Count int
}

// LabelledSearch runs a text query narrowed to chunks carrying every label.
// With label filters and no query it returns the matching chunks in document
// order, unranked.
func (s *Service) LabelledSearch(ctx context.Context, queryStr string, labels []string, limit int) (LabelledResults, error) {
	empty := LabelledResults{Hits: []LabelledResult{}}
	parsed, err := validateAndParseQuery(ctx, queryStr)
	if err != nil {
		return LabelledResults{}, err
	}
	labels = domain.Labels(labels, nil)
	if parsed.blank() && len(labels) == 0 {
		return unlessDone(ctx, empty)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	// The context may have ended while waiting behind an index rebuild.
	if err := ctx.Err(); err != nil {
		return LabelledResults{}, err
	}
	if s.index == nil {
		return empty, nil
	}

	expansions, err := s.expandPhrases(ctx, parsed)
	if err := backendError(ctx, "labelled search failed", err); err != nil {
		return LabelledResults{}, err
	}
	request := s.labelledSearchRequest(parsed, expansions, labels)
	request.Size = s.resultLimit(limit)
	searchResult, err := s.index.SearchInContext(ctx, request)
	if err := backendError(ctx, "labelled search failed", err); err != nil {
		return LabelledResults{}, err
	}

	scored := !parsed.blank()
	results := LabelledResults{
		Hits:  make([]LabelledResult, 0, len(searchResult.Hits)),
		Total: int(searchResult.Total),
	}
	for _, hit := range searchResult.Hits {
		results.Hits = append(results.Hits, labelledResult(hit, expansions[domain.FieldContentExact], scored))
	}
	return unlessDone(ctx, results)
}

// labelledSearchRequest filters at boost 0 so that a text query scores and
// ranks exactly as Search does over the chunks that survive the filter.
func (s *Service) labelledSearchRequest(parsed parsedQuery, expansions phraseExpansions, labels []string) *bleve.SearchRequest {
	filters := make([]query.Query, 0, len(labels)+1)
	for _, label := range labels {
		filter := bleve.NewTermQuery(label)
		filter.SetField(labelsField)
		filter.SetBoost(0)
		filters = append(filters, filter)
	}

	if parsed.blank() {
		request := bleve.NewSearchRequest(bleve.NewConjunctionQuery(filters...))
		request.Fields = []string{"*"}
		request.SortBy(documentOrder)
		return request
	}

	q := s.parsedTextQuery(parsed, expansions)
	if len(filters) > 0 {
		q = bleve.NewConjunctionQuery(append([]query.Query{q}, filters...)...)
	}
	request := bleve.NewSearchRequest(q)
	request.Fields = []string{"*"}
	request.IncludeLocations = true
	request.SortBy(rankedSortOrder)
	return request
}

func labelledResult(hit *search.DocumentMatch, phrases []exactPhrase, scored bool) LabelledResult {
	markdown := fieldString(hit.Fields, markdownField)
	title := fieldString(hit.Fields, domain.FieldSourceTitle)
	result := LabelledResult{
		ChunkID:     fieldStringOr(hit.Fields, domain.FieldChunkID, hit.ID),
		SourceURI:   fieldString(hit.Fields, domain.FieldSourceURI),
		ChunkURI:    fieldString(hit.Fields, domain.FieldChunkURI),
		SourceTitle: title,
		SourcePath:  fieldString(hit.Fields, domain.FieldSourcePath),
		HeadingPath: nonNilStrings(fieldStrings(hit.Fields, domain.FieldHeadingPath)),
		Labels:      nonNilStrings(fieldStrings(hit.Fields, labelsField)),
		StartLine:   fieldInt(hit.Fields, domain.FieldStartLine),
		EndLine:     fieldInt(hit.Fields, domain.FieldEndLine),
		Snippet:     snippetSpans(hit.Locations, phrases, markdown, title),
		Content:     markdown,
	}
	if scored {
		result.Score = hit.Score
	}
	return result
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// Labels lists indexed labels starting with prefix, most used first.
func (s *Service) Labels(ctx context.Context, prefix string, limit int) ([]LabelCount, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	prefix = strings.ToLower(strings.TrimSpace(prefix))

	s.mu.RLock()
	defer s.mu.RUnlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if s.index == nil {
		return []LabelCount{}, nil
	}

	var q query.Query = bleve.NewMatchAllQuery()
	if prefix != "" {
		prefixQuery := bleve.NewPrefixQuery(prefix)
		prefixQuery.SetField(labelsField)
		q = prefixQuery
	}
	request := bleve.NewSearchRequestOptions(q, 0, 0, false)
	// The facet must report every distinct label: truncating it would rank by
	// bleve's ordering before the prefix filter and limit below are applied.
	request.AddFacet(labelsField, bleve.NewFacetRequest(labelsField, math.MaxInt))

	searchResult, err := s.index.SearchInContext(ctx, request)
	if err := backendError(ctx, "label listing failed", err); err != nil {
		return nil, err
	}
	return unlessDone(ctx, labelCounts(searchResult.Facets[labelsField], prefix, limit))
}

// labelCounts keeps the facet terms starting with prefix. A prefix query
// selects chunks with at least one matching label, so the facet also counts
// those chunks' other labels.
func labelCounts(facet *search.FacetResult, prefix string, limit int) []LabelCount {
	counts := []LabelCount{}
	for _, term := range facet.Terms.Terms() {
		if strings.HasPrefix(term.Term, prefix) {
			counts = append(counts, LabelCount{Name: term.Term, Count: term.Count})
		}
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].Count != counts[j].Count {
			return counts[i].Count > counts[j].Count
		}
		return counts[i].Name < counts[j].Name
	})
	if limit > 0 && len(counts) > limit {
		counts = counts[:limit]
	}
	return counts
}
