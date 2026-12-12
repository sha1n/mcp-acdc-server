package search

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/index/scorch"
	"github.com/blevesearch/bleve/v2/mapping"
	index "github.com/blevesearch/bleve_index_api"
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

var (
	// The in-memory index is scorch with an empty path, not bleve.NewMemOnly,
	// which builds an upsidedown index. Two engines meant a mapping feature
	// scorch supports could be silently ignored in memory — bleve reports no
	// error for a scoring model an index kind cannot honour — so the in-memory
	// mode could rank differently from the on-disk mode. An empty path makes
	// scorch skip persistence entirely, which is safe here because the index
	// is always rebuilt from source and never reopened.
	newMemoryIndex = func(m mapping.IndexMapping) (bleve.Index, error) {
		return bleve.NewUsing("", m, scorch.Name, scorch.Name, nil)
	}
	makeTempDir  = os.MkdirTemp
	removeAll    = os.RemoveAll
	newDiskIndex = bleve.New
)

// SearchResult is a chunk returned by a search.
type SearchResult struct {
	ChunkID     string
	SourceID    string
	SourceURI   string
	ChunkURI    string
	SourceTitle string
	SourcePath  string
	HeadingPath []string
	StartLine   int
	EndLine     int
	Score       float64
	Snippet     []SnippetSpan
	Content     string
}

// Searcher indexes and searches document chunks.
type Searcher interface {
	Search(ctx context.Context, query string, candidateLimit int) ([]SearchResult, error)
	Index(ctx context.Context, chunks <-chan domain.Chunk) error
	Close()
}

// BatchIndexer is a subset of bleve.Index needed for batch indexing
type BatchIndexer interface {
	NewBatch() *bleve.Batch
	Batch(b *bleve.Batch) error
}

type searchIndex interface {
	BatchIndexer
	SearchInContext(ctx context.Context, request *bleve.SearchRequest) (*bleve.SearchResult, error)
	Advanced() (index.Index, error)
	Close() error
	DocCount() (uint64, error)
}

// ErrClosed reports that the service was closed before a prepared index could
// be published.
var ErrClosed = errors.New("search service is closed")

// Service search service using Bleve
type Service struct {
	// buildMu serializes builds so they never interleave; it is never held
	// together with readers, which only wait on mu for the swap.
	buildMu  sync.Mutex
	mu       sync.RWMutex
	settings config.SearchSettings
	index    searchIndex
	indexDir string
	closed   bool
	prepared map[*PreparedIndex]struct{}
	// closing ends when Close is called, cancelling builds in progress so a
	// build waiting on a stalled stream does not outlive the service.
	closing    context.Context
	endClosing context.CancelFunc
}

// PreparedIndex is a complete index that searches do not see until it is
// published. Exactly one of Publish, Discard or the service's Close releases
// it.
type PreparedIndex struct {
	service  *Service
	index    searchIndex
	indexDir string
}

// Ensure Service implements Searcher
var _ Searcher = (*Service)(nil)

// NewService creates a new search service
func NewService(settings config.SearchSettings) *Service {
	closing, endClosing := context.WithCancel(context.Background())
	return &Service{
		settings:   settings,
		prepared:   map[*PreparedIndex]struct{}{},
		closing:    closing,
		endClosing: endClosing,
	}
}

// Index rebuilds the index from a stream of chunks. Searches keep answering
// from the previous index until the new one is complete, and a failed build
// leaves the previous index in place. Close cancels a build in progress, which
// then returns ErrClosed.
func (s *Service) Index(ctx context.Context, chunks <-chan domain.Chunk) error {
	s.buildMu.Lock()
	defer s.buildMu.Unlock()

	index, indexDir, err := s.build(ctx, chunks)
	if err != nil {
		return err
	}

	var retired retiredIndex
	defer func() { retired.release() }()
	s.mu.Lock()
	defer s.mu.Unlock()
	retired, err = s.swapLocked(ctx, index, indexDir)
	return err
}

// PrepareIndex builds an index from a stream of chunks without publishing it.
// Searches keep answering from the published index until the returned index
// is published. A failed build leaves nothing behind.
func (s *Service) PrepareIndex(ctx context.Context, chunks <-chan domain.Chunk) (*PreparedIndex, error) {
	s.buildMu.Lock()
	defer s.buildMu.Unlock()

	index, indexDir, err := s.build(ctx, chunks)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.publicationErrLocked(ctx); err != nil {
		discardIndex(index, indexDir)
		return nil, err
	}
	prepared := &PreparedIndex{service: s, index: index, indexDir: indexDir}
	s.prepared[prepared] = struct{}{}
	return prepared, nil
}

// Publish makes the prepared index the one searches answer from and runs
// commit, when not nil, in the same critical section: no search runs between
// the swap and commit, so state commit publishes is never seen paired with
// the other index. commit must not call back into the service. Publish
// returns ErrClosed, without running commit, when the service was closed or
// the index was already released. The replaced index is released after
// searches are let back in, before Publish returns.
func (p *PreparedIndex) Publish(commit func()) error {
	s := p.service
	// Deferred before the unlock so it runs after it, and both run even when
	// commit panics.
	var retired retiredIndex
	defer func() { retired.release() }()
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.prepared[p]; !ok {
		return ErrClosed
	}
	delete(s.prepared, p)
	retired, err := s.swapLocked(context.Background(), p.index, p.indexDir)
	if err == nil && commit != nil {
		commit()
	}
	return err
}

// Discard closes and removes a prepared index that will not be published. It
// is a no-op once the index was published or released.
func (p *PreparedIndex) Discard() {
	s := p.service
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.prepared[p]; !ok {
		return
	}
	delete(s.prepared, p)
	discardIndex(p.index, p.indexDir)
}

// build creates a new index and fills it from chunks, discarding it on
// failure. It returns ErrClosed when the service is closed before or during
// the build, and the caller's context error when that context ends first.
func (s *Service) build(ctx context.Context, chunks <-chan domain.Chunk) (searchIndex, string, error) {
	if s.closing.Err() != nil {
		return nil, "", ErrClosed
	}
	buildCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopCancelOnClose := context.AfterFunc(s.closing, cancel)
	defer stopCancelOnClose()

	index, indexDir, err := s.newIndex()
	if err != nil {
		return nil, "", err
	}
	err = batchIndex(buildCtx, index, chunks, defaultBatchSize)
	// The final flush does not poll the context, so a cancellation during it
	// is only seen here.
	if err == nil {
		err = buildCtx.Err()
	}
	if err != nil {
		discardIndex(index, indexDir)
		return nil, "", s.buildErr(ctx, err)
	}
	return index, indexDir, nil
}

// buildErr reports why a build failed: the caller's context ending wins, then
// Close, then the build's own failure.
func (s *Service) buildErr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if s.closing.Err() != nil {
		return ErrClosed
	}
	return err
}

// publicationErrLocked reports why a built index must not be published. It
// must be called with mu held.
func (s *Service) publicationErrLocked(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.closed {
		return ErrClosed
	}
	return nil
}

// retiredIndex is an index detached from the service that still needs
// releasing.
type retiredIndex struct {
	index    searchIndex
	indexDir string
}

// release closes and removes the index. It must be called without mu held,
// so searches are not stalled while the index is torn down.
func (r retiredIndex) release() {
	if r.index != nil {
		discardIndex(r.index, r.indexDir)
	}
}

// swapLocked swaps in a built index and returns the one it replaces for the
// caller to release once mu is unlocked. Readers hold mu.RLock for the whole
// of their use of s.index, so the old index is unreferenced once detached
// under the write lock. When the index cannot be published, it is returned
// for release instead, with the reason. It must be called with mu held.
func (s *Service) swapLocked(ctx context.Context, index searchIndex, indexDir string) (retiredIndex, error) {
	if err := s.publicationErrLocked(ctx); err != nil {
		return retiredIndex{index: index, indexDir: indexDir}, err
	}
	retired := retiredIndex{index: s.index, indexDir: s.indexDir}
	s.index, s.indexDir = index, indexDir
	return retired, nil
}

func discardIndex(index searchIndex, indexDir string) {
	_ = index.Close()
	if indexDir != "" {
		_ = removeAll(indexDir)
	}
}

func (s *Service) newIndex() (searchIndex, string, error) {
	indexMapping := buildMapping()
	if s.settings.InMemory {
		index, err := newMemoryIndex(indexMapping)
		if err != nil {
			return nil, "", fmt.Errorf("failed to create index: %w", err)
		}
		return index, "", nil
	}

	indexDir, err := makeTempDir("", "acdc_search_")
	if err != nil {
		return nil, "", fmt.Errorf("failed to create temp dir: %w", err)
	}
	if err := removeAll(indexDir); err != nil {
		return nil, "", fmt.Errorf("failed to remove temp dir: %w", err)
	}
	index, err := newDiskIndex(indexDir, indexMapping)
	if err != nil {
		_ = removeAll(indexDir)
		return nil, "", fmt.Errorf("failed to create index: %w", err)
	}
	return index, indexDir, nil
}

// defaultBatchSize is how many chunks Service.Index accumulates before
// introducing a segment. In memory scorch runs no merger goroutine
// (scorch.go gates both background loops on a non-empty path), so this also
// fixes the number of segments a query fans out across — which is why it is
// this large rather than a round hundred: query latency scales with segment
// count, and a handful of segments performs indistinguishably from a single
// one, so the batch size only needs to keep the segment count small, not
// minimize it. Raising it further buys little further query latency for a
// steep rise in build-time heap, since a batch is held in memory whole.
//
// Changing this invalidates the segment counts and latencies quoted in
// docs/configuration.md under "Where the index lives"; re-measure with
// `make bench` against a real corpus and update them together.
const defaultBatchSize = 1000

func batchIndex(ctx context.Context, index BatchIndexer, chunks <-chan domain.Chunk, batchSize int) error {
	writer := newBatchWriter(index, batchSize)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case chunk, ok := <-chunks:
			if !ok {
				return writer.flush()
			}
			if err := writer.add(chunk); err != nil {
				return err
			}
		}
	}
}

// batchWriter accumulates chunks into an index batch and submits it whenever it
// reaches batchSize, so that a batch is never held in memory beyond that size.
type batchWriter struct {
	index     BatchIndexer
	batch     *bleve.Batch
	pending   int
	batchSize int
}

func newBatchWriter(index BatchIndexer, batchSize int) *batchWriter {
	return &batchWriter{
		index:     index,
		batch:     index.NewBatch(),
		batchSize: batchSize,
	}
}

func (w *batchWriter) add(chunk domain.Chunk) error {
	if err := w.batch.Index(chunk.ID, newIndexedChunk(chunk)); err != nil {
		return fmt.Errorf("failed to add chunk to batch: %w", err)
	}
	w.pending++

	if w.pending < w.batchSize {
		return nil
	}
	if err := w.index.Batch(w.batch); err != nil {
		return fmt.Errorf("failed to execute batch index: %w", err)
	}
	w.batch = w.index.NewBatch()
	w.pending = 0

	return nil
}

// flush submits the trailing partial batch, if any.
func (w *batchWriter) flush() error {
	if w.pending == 0 {
		return nil
	}
	if err := w.index.Batch(w.batch); err != nil {
		return fmt.Errorf("failed to execute final batch index: %w", err)
	}

	return nil
}

func buildMapping() mapping.IndexMapping {
	storedIdentifier := bleve.NewKeywordFieldMapping()
	storedIdentifier.Store = true
	storedIdentifier.IncludeInAll = false

	searchableText := bleve.NewTextFieldMapping()
	searchableText.Store = true
	// Nothing queries bleve's composite _all field: every clause Search builds
	// names an explicit field. Composing into it would index every token twice.
	searchableText.IncludeInAll = false
	searchableText.Analyzer = searchableAnalyzerName

	// The content field indexes a chunk's plain-text projection, which is
	// re-derived from the stored markdown for display, so storing it too
	// would only duplicate every body in the index.
	searchableBody := bleve.NewTextFieldMapping()
	searchableBody.Store = false
	searchableBody.IncludeInAll = false
	searchableBody.Analyzer = searchableAnalyzerName

	storedMarkdown := bleve.NewTextFieldMapping()
	storedMarkdown.Index = false
	storedMarkdown.Store = true
	storedMarkdown.IncludeInAll = false
	storedMarkdown.IncludeTermVectors = false

	lineNumber := bleve.NewNumericFieldMapping()
	lineNumber.Store = true
	lineNumber.IncludeInAll = false

	chunkMapping := bleve.NewDocumentMapping()
	// Index exactly the fields declared below. Dynamic mapping would also index
	// the Chunk fields with no entry here — section_fragment, fragment, part,
	// part_count — under the standard analyzer, where no query reads them and
	// their tokens leak into _all past the IncludeInAll settings above.
	chunkMapping.Dynamic = false
	for _, field := range []string{
		domain.FieldChunkID,
		domain.FieldSourceID,
		domain.FieldSourceURI,
		domain.FieldChunkURI,
		domain.FieldSourcePath,
		labelsField,
	} {
		chunkMapping.AddFieldMappingsAt(field, storedIdentifier)
	}
	for _, field := range []string{
		domain.FieldSourceTitle,
		domain.FieldPathLabels,
		domain.FieldHeadingPath,
		domain.FieldKeywords,
	} {
		chunkMapping.AddFieldMappingsAt(field, searchableText)
	}
	for _, field := range []string{
		domain.FieldSourceTitle,
		domain.FieldHeadingPath,
		domain.FieldKeywords,
	} {
		chunkMapping.AddFieldMappingsAt(field, exactTextMapping(exactFields[field], exactAnalyzerName))
	}
	chunkMapping.AddFieldMappingsAt(domain.FieldPathLabelsExact, exactTextMapping(domain.FieldPathLabelsExact, exactAnalyzerName))
	chunkMapping.AddFieldMappingsAt(domain.FieldContentExact, exactTextMapping(domain.FieldContentExact, exactContentAnalyzerName))
	chunkMapping.AddFieldMappingsAt(domain.FieldContent, searchableBody)
	chunkMapping.AddFieldMappingsAt(markdownField, storedMarkdown)
	chunkMapping.AddFieldMappingsAt(domain.FieldStartLine, lineNumber)
	chunkMapping.AddFieldMappingsAt(domain.FieldEndLine, lineNumber)

	indexMapping := bleve.NewIndexMapping()
	indexMapping.DefaultMapping = chunkMapping
	return indexMapping
}

// Search finds chunks matching query.
func (s *Service) Search(ctx context.Context, queryStr string, candidateLimit int) ([]SearchResult, error) {
	parsed, err := validateAndParseQuery(ctx, queryStr)
	if err != nil {
		return nil, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	// The context may have ended while waiting for an index swap.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.index == nil {
		return []SearchResult{}, nil
	}

	expansions, err := s.expandPhrases(ctx, parsed)
	if err := backendError(ctx, "search failed", err); err != nil {
		return nil, err
	}
	searchRequest := bleve.NewSearchRequest(s.parsedTextQuery(parsed, expansions))
	searchRequest.Size = s.resultLimit(candidateLimit)
	searchRequest.Fields = []string{"*"}
	searchRequest.IncludeLocations = true
	searchRequest.SortBy(rankedSortOrder)

	searchResult, err := s.index.SearchInContext(ctx, searchRequest)
	if err := backendError(ctx, "search failed", err); err != nil {
		return nil, err
	}

	results := make([]SearchResult, 0, len(searchResult.Hits))
	for _, hit := range searchResult.Hits {
		markdown := fieldString(hit.Fields, markdownField)
		title := fieldString(hit.Fields, domain.FieldSourceTitle)
		results = append(results, SearchResult{
			ChunkID:     fieldStringOr(hit.Fields, domain.FieldChunkID, hit.ID),
			SourceID:    fieldString(hit.Fields, domain.FieldSourceID),
			SourceURI:   fieldString(hit.Fields, domain.FieldSourceURI),
			ChunkURI:    fieldString(hit.Fields, domain.FieldChunkURI),
			SourceTitle: title,
			SourcePath:  fieldString(hit.Fields, domain.FieldSourcePath),
			HeadingPath: fieldStrings(hit.Fields, domain.FieldHeadingPath),
			StartLine:   fieldInt(hit.Fields, domain.FieldStartLine),
			EndLine:     fieldInt(hit.Fields, domain.FieldEndLine),
			Score:       hit.Score,
			Snippet:     snippetSpans(hit.Locations, expansions[domain.FieldContentExact], markdown, title),
			Content:     markdown,
		})
	}
	return unlessDone(ctx, results)
}

// ContextErrOr returns the context's error once it has ended, otherwise err.
// Call it right after a backend call: Bleve polls the context only during
// collection, so a call can succeed after its caller has gone, and a failure
// after cancellation may be caused by it, so the cancellation must win.
func ContextErrOr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}

// backendError wraps a backend failure with op, unless ContextErrOr reports
// the ended context instead.
func backendError(ctx context.Context, op string, err error) error {
	if err != nil {
		err = fmt.Errorf("%s: %w", op, err)
	}
	return ContextErrOr(ctx, err)
}

// unlessDone returns results only while ctx is live, so work done after the
// last context check never publishes a result to a caller that has gone.
func unlessDone[T any](ctx context.Context, results T) (T, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	return results, nil
}

var rankedSortOrder = []string{"-_score", domain.FieldSourceURI, domain.FieldChunkID}

func (s *Service) resultLimit(limit int) int {
	if limit > 0 {
		return limit
	}
	return s.settings.MaxResults
}

type boostedField struct {
	name  string
	boost float64
}

// boostedFields lists the searchable fields in clause order, without those
// whose boost is not positive. The guard is <= 0, not == 0, because NewService
// accepts an unvalidated SearchSettings: a negative boost would feed a negative
// weight into bleve's sumOfSquaredWeights, producing a NaN queryNorm and NaN
// scores for every clause, not just its own.
func (s *Service) boostedFields() []boostedField {
	fields := []boostedField{
		{domain.FieldKeywords, s.settings.KeywordsBoost},
		{domain.FieldHeadingPath, s.settings.HeadingBoost},
		{domain.FieldSourceTitle, s.settings.TitleBoost},
		{domain.FieldPathLabels, s.settings.PathBoost},
		{domain.FieldContent, s.settings.ContentBoost},
	}
	boosted := fields[:0]
	for _, f := range fields {
		if f.boost > 0 {
			boosted = append(boosted, f)
		}
	}
	return boosted
}

func fieldString(fields map[string]interface{}, field string) string {
	value, _ := fields[field].(string)
	return value
}

func fieldStringOr(fields map[string]interface{}, field, fallback string) string {
	if value := fieldString(fields, field); value != "" {
		return value
	}
	return fallback
}

func fieldStrings(fields map[string]interface{}, field string) []string {
	switch value := fields[field].(type) {
	case []string:
		return append([]string(nil), value...)
	case []interface{}:
		values := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok {
				values = append(values, text)
			}
		}
		return values
	case string:
		return []string{value}
	default:
		return nil
	}
}

func fieldInt(fields map[string]interface{}, field string) int {
	switch value := fields[field].(type) {
	case float64:
		return int(value)
	case float32:
		return int(value)
	case int:
		return value
	case int64:
		return int(value)
	default:
		return 0
	}
}

// Close cleans up resources, including prepared indexes not yet published.
// It cancels builds in progress without waiting for them; each releases its
// index and returns ErrClosed.
func (s *Service) Close() {
	s.endClosing()
	s.mu.Lock()
	defer s.mu.Unlock()

	s.closed = true
	for prepared := range s.prepared {
		discardIndex(prepared.index, prepared.indexDir)
	}
	clear(s.prepared)
	if s.index != nil {
		_ = s.index.Close()
		s.index = nil
	}
	if s.indexDir != "" {
		_ = removeAll(s.indexDir)
		s.indexDir = ""
	}
}

// ChunkCount returns number of chunks in index
func (s *Service) ChunkCount() (uint64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.index == nil {
		return 0, nil
	}
	return s.index.DocCount()
}
