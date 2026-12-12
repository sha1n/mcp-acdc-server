package search

import (
	"context"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// phraseChunk is a chunk whose only text is content.
func phraseChunk(id, content string) domain.Chunk {
	return domain.Chunk{
		ID: id, SourceID: id, SourceURI: "acdc://" + id, ChunkURI: "acdc://" + id,
		SourceTitle: "Untitled", Content: content,
	}
}

// phraseFieldChunk is a chunk with neutral content, so a match can only come
// from the field set by with.
func phraseFieldChunk(id string, with func(*domain.Chunk)) domain.Chunk {
	chunk := phraseChunk(id, "Unrelated body text.")
	with(&chunk)
	return chunk
}

func phraseService(t *testing.T, settings config.SearchSettings, chunks ...domain.Chunk) *Service {
	t.Helper()
	service := NewService(settings)
	t.Cleanup(service.Close)
	indexChunks(t, service, chunks)
	return service
}

func resultIDs(results []SearchResult) []string {
	ids := make([]string, 0, len(results))
	for _, result := range results {
		ids = append(ids, result.ChunkID)
	}
	return ids
}

type phraseCase struct {
	name   string
	chunks []domain.Chunk
	query  string
	want   []string
}

func (tt phraseCase) run(t *testing.T) {
	t.Helper()
	service := phraseService(t, testSettings(), tt.chunks...)
	results, err := service.Search(context.Background(), tt.query, 50)
	require.NoError(t, err)
	require.ElementsMatch(t, tt.want, resultIDs(results), "results for %q", tt.query)
}

func TestSearch_ExactPhraseWordMatching(t *testing.T) {
	punctuation := []domain.Chunk{
		phraseChunk("dot", "Install node.js first."),
		phraseChunk("space", "Install node js first."),
		phraseChunk("dash", "Install node-js first."),
		phraseChunk("joined", "Install nodejs first."),
	}
	tests := []phraseCase{
		{
			name:   "case is ignored",
			chunks: []domain.Chunk{phraseChunk("upper", "Use DOUBLE Quotes here."), phraseChunk("other", "Use single quotes here.")},
			query:  `"double qUOTES"`, want: []string{"upper"},
		},
		{name: "dot separates words", chunks: punctuation, query: `"node.js"`, want: []string{"dot", "space", "dash"}},
		{name: "space separates words", chunks: punctuation, query: `"node js"`, want: []string{"dot", "space", "dash"}},
		{name: "dash separates words", chunks: punctuation, query: `"node-js"`, want: []string{"dot", "space", "dash"}},
		{
			name:   "apostrophe separates words",
			chunks: []domain.Chunk{phraseChunk("apostrophe", "Don't panic."), phraseChunk("split", "Don t panic."), phraseChunk("joined", "Dont panic.")},
			query:  `"don't"`, want: []string{"apostrophe", "split"},
		},
		{
			name:   "c++ behaves like c",
			chunks: []domain.Chunk{phraseChunk("plus", "A c++ compiler."), phraseChunk("bare", "A c compiler."), phraseChunk("cpp", "A cpp compiler.")},
			query:  `"c++ compiler"`, want: []string{"plus", "bare"},
		},
		{
			name:   "no stemming of a plural",
			chunks: []domain.Chunk{phraseChunk("plural", "Use double quotes."), phraseChunk("singular", "Use a double quote.")},
			query:  `"double quotes"`, want: []string{"plural"},
		},
		{
			name: "no stemming of a singular, whose plural extends it",
			chunks: []domain.Chunk{
				phraseChunk("plural", "Use double quotes."), phraseChunk("singular", "Use a double quote."), phraseChunk("stem", "Stop double quoting."),
			},
			query: `"double quote"`, want: []string{"plural", "singular"},
		},
		{
			name:   "single quoted word is exact",
			chunks: []domain.Chunk{phraseChunk("exact", "Quotes matter."), phraseChunk("stem", "A quote matters."), phraseChunk("inflected", "It was quoted.")},
			query:  `"quotes"`, want: []string{"exact"},
		},
		{
			name:   "no typo tolerance",
			chunks: []domain.Chunk{phraseChunk("typo", "Use dubble quotes."), phraseChunk("exact", "Use double quotes.")},
			query:  `"double quotes"`, want: []string{"exact"},
		},
		{
			name:   "stop words are kept",
			chunks: []domain.Chunk{phraseChunk("and", "Cats and dogs."), phraseChunk("or", "Cats or dogs."), phraseChunk("none", "Cats dogs.")},
			query:  `"cats and dogs"`, want: []string{"and"},
		},
		{
			name:   "word order is strict",
			chunks: []domain.Chunk{phraseChunk("ordered", "Double quotes."), phraseChunk("reversed", "Quotes double.")},
			query:  `"double quotes"`, want: []string{"ordered"},
		},
		{
			name:   "words must be adjacent",
			chunks: []domain.Chunk{phraseChunk("adjacent", "Double quotes."), phraseChunk("apart", "Double the quotes.")},
			query:  `"double quotes"`, want: []string{"adjacent"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestSearch_ExactPhraseStaysInsideOneBlock(t *testing.T) {
	control := phraseChunk("control", "Setup install steps.")
	tests := []phraseCase{
		{
			name:   "punctuation inside a block is crossed",
			chunks: []domain.Chunk{control, phraseChunk("colon", "Setup: install the binary.")},
			query:  `"setup install"`, want: []string{"control", "colon"},
		},
		{
			name:   "heading then paragraph",
			chunks: []domain.Chunk{control, phraseChunk("bleed", "# Setup\n\nInstall the binary.\n")},
			query:  `"setup install"`, want: []string{"control"},
		},
		{
			name:   "paragraph then paragraph",
			chunks: []domain.Chunk{control, phraseChunk("bleed", "Run the setup\n\nInstall the binary.\n")},
			query:  `"setup install"`, want: []string{"control"},
		},
		{
			name:   "table cell to table cell",
			chunks: []domain.Chunk{control, phraseChunk("bleed", "| Setup | Install |\n|---|---|\n| a | b |\n")},
			query:  `"setup install"`, want: []string{"control"},
		},
		{
			name:   "table row to table row",
			chunks: []domain.Chunk{control, phraseChunk("bleed", "| a | Setup |\n|---|---|\n| Install | b |\n")},
			query:  `"setup install"`, want: []string{"control"},
		},
		{
			name: "content to title",
			chunks: []domain.Chunk{control, func() domain.Chunk {
				chunk := phraseChunk("bleed", "Install the binary.")
				chunk.SourceTitle = "Setup"
				return chunk
			}()},
			query: `"setup install"`, want: []string{"control"},
		},
		{
			name:   "chunk to chunk",
			chunks: []domain.Chunk{control, phraseChunk("first", "Run the setup"), phraseChunk("second", "Install the binary.")},
			query:  `"setup install"`, want: []string{"control"},
		},
		{
			name: "heading path element to element",
			chunks: []domain.Chunk{control, phraseFieldChunk("bleed", func(c *domain.Chunk) {
				c.HeadingPath = []string{"Guide setup", "Install"}
			})},
			query: `"setup install"`, want: []string{"control"},
		},
		{
			name: "keyword to keyword",
			chunks: []domain.Chunk{control, phraseFieldChunk("bleed", func(c *domain.Chunk) {
				c.Keywords = []string{"setup", "install"}
			})},
			query: `"setup install"`, want: []string{"control"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestSearch_ExactPhraseMatchesEverySearchableField(t *testing.T) {
	tests := []struct {
		name string
		with func(*domain.Chunk)
	}{
		{name: "content", with: func(c *domain.Chunk) { c.Content = "Prefer double quotes here." }},
		{name: "title", with: func(c *domain.Chunk) { c.SourceTitle = "Double Quotes Guide" }},
		{name: "heading path", with: func(c *domain.Chunk) { c.HeadingPath = []string{"Guide", "Using double quotes"} }},
		{name: "keywords", with: func(c *domain.Chunk) { c.Keywords = []string{"style", "double quotes"} }},
		{name: "path labels", with: func(c *domain.Chunk) { c.PathLabels = []string{"docs", "double-quotes"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			phraseCase{
				chunks: []domain.Chunk{
					phraseFieldChunk("match", tt.with),
					phraseChunk("near", "Double the quotes, double the trouble."),
				},
				query: `"double quotes"`, want: []string{"match"},
			}.run(t)
		})
	}
}

func TestSearch_ExactPhrasesAreAllRequired(t *testing.T) {
	chunks := []domain.Chunk{
		phraseChunk("first", "Use double quotes."),
		phraseChunk("second", "Find the exact phrase."),
		phraseChunk("both", "Use double quotes to find the exact phrase."),
		phraseChunk("words", "Double phrase, exact quotes."),
	}
	tests := []phraseCase{
		{name: "one phrase", chunks: chunks, query: `"double quotes"`, want: []string{"first", "both"}},
		{name: "two phrases", chunks: chunks, query: `"double quotes" "exact phrase"`, want: []string{"both"}},
		{name: "curly quotes", chunks: chunks, query: "“double quotes” “exact phrase”", want: []string{"both"}},
		{name: "unquoted words are not required", chunks: chunks, query: `"double quotes" missingword`, want: []string{"first", "both"}},
		{name: "unquoted words do not retrieve", chunks: chunks, query: `"exact phrase" double quotes`, want: []string{"second", "both"}},
		{name: "unterminated quote is plain words", chunks: chunks, query: `"double quotes" "exact`, want: []string{"first", "both"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestSearch_UnquotedWordsRerankPhraseMatches(t *testing.T) {
	service := phraseService(t, testSettings(),
		phraseChunk("phrase", "Use double quotes."),
		phraseChunk("phrase-and-word", "Use double quotes for ranking and ranking again."),
		phraseChunk("word-only", "Ranking, ranking, ranking and double the quotes."),
	)

	results, err := service.Search(context.Background(), `"double quotes" ranking`, 10)
	require.NoError(t, err)
	require.Equal(t, []string{"phrase-and-word", "phrase"}, resultIDs(results))
}

func TestSearch_ExactPhraseSkipsUnboostedFields(t *testing.T) {
	settings := testSettings()
	settings.TitleBoost = 0
	service := phraseService(t, settings,
		phraseFieldChunk("title", func(c *domain.Chunk) { c.SourceTitle = "Double Quotes" }),
		phraseChunk("content", "Use double quotes."),
	)

	results, err := service.Search(context.Background(), `"double quotes"`, 10)
	require.NoError(t, err)
	require.Equal(t, []string{"content"}, resultIDs(results))
}

func TestSearch_NothingSearchableBehavesLikeBlank(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Anything at all, even quotes."))
	blank, err := service.Search(context.Background(), "", 10)
	require.NoError(t, err)

	for _, query := range []string{`""`, `"   "`, `"..."`, `"*"`, "“”", `"" ""`} {
		t.Run(query, func(t *testing.T) {
			results, err := service.Search(context.Background(), query, 10)
			require.NoError(t, err)
			require.Equal(t, blank, results)
		})
	}
}

func TestSearch_StarStillMatchesAll(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("a", "Alpha."), phraseChunk("b", "Beta."))

	results, err := service.Search(context.Background(), "*", 10)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"a", "b"}, resultIDs(results))
}

func TestSearch_MalformedQuotesNeverError(t *testing.T) {
	service := phraseService(t, testSettings(), phraseChunk("doc", "Use double quotes."))
	for _, query := range []string{`"`, `"""`, `foo "bar`, `“`, `”`, `"(" field:"x`, `"+" "-" "OR"`} {
		t.Run(query, func(t *testing.T) {
			_, err := service.Search(context.Background(), query, 10)
			require.NoError(t, err)
			_, err = service.LabelledSearch(context.Background(), query, []string{"guide"}, 10)
			require.NoError(t, err)
		})
	}
}

func TestLabelledSearch_ExactPhrase(t *testing.T) {
	labelled := func(id, content string, labels ...string) domain.Chunk {
		chunk := phraseChunk(id, content)
		chunk.Keywords = labels
		return chunk
	}
	service := phraseService(t, testSettings(),
		labelled("guide-phrase", "Use double quotes.", "guide"),
		labelled("guide-words", "Double the quotes.", "guide"),
		labelled("ref-phrase", "Use double quotes.", "reference"),
	)

	tests := []struct {
		name   string
		query  string
		labels []string
		want   []string
	}{
		{name: "phrase without labels", query: `"double quotes"`, want: []string{"guide-phrase", "ref-phrase"}},
		{name: "phrase with a label", query: `"double quotes"`, labels: []string{"guide"}, want: []string{"guide-phrase"}},
		{name: "phrase and words with a label", query: `"double quotes" use`, labels: []string{"guide"}, want: []string{"guide-phrase"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resultsPage, err := service.LabelledSearch(context.Background(), tt.query, tt.labels, 10)
			results := resultsPage.Hits
			require.NoError(t, err)
			require.ElementsMatch(t, tt.want, labelledIDs(results))
		})
	}
}

func TestLabelledSearch_NothingSearchableBehavesLikeBlank(t *testing.T) {
	labelled := func(id string, labels ...string) domain.Chunk {
		chunk := phraseChunk(id, "Use double quotes.")
		chunk.Keywords = labels
		return chunk
	}
	service := phraseService(t, testSettings(), labelled("a", "guide"), labelled("b", "guide"), labelled("c", "reference"))

	for _, labels := range [][]string{nil, {"guide"}} {
		blankPage, err := service.LabelledSearch(context.Background(), "", labels, 10)
		blank := blankPage.Hits
		require.NoError(t, err)
		for _, query := range []string{`""`, `"..."`, `"*"`} {
			resultsPage, err := service.LabelledSearch(context.Background(), query, labels, 10)
			results := resultsPage.Hits
			require.NoError(t, err)
			require.Equal(t, blank, results, "query %q with labels %v", query, labels)
		}
	}
}
