package search

import (
	"context"
	"errors"
	"testing"

	index "github.com/blevesearch/bleve_index_api"
	"github.com/stretchr/testify/require"
)

var errIndexReader = errors.New("index reader unavailable")

// unreadableSearchIndex fails to open the low-level reader that exact-phrase
// expansion needs, and counts the searches that still reach it.
type unreadableSearchIndex struct {
	*countingSearchIndex
}

func (*unreadableSearchIndex) Advanced() (index.Index, error) {
	return nil, errIndexReader
}

func unreadableService(t *testing.T) (*Service, *countingSearchIndex) {
	t.Helper()
	service, counting := countingService(t)
	service.index = &unreadableSearchIndex{countingSearchIndex: counting}
	return service, counting
}

func TestSearch_PhraseExpansionFailureIsReported(t *testing.T) {
	service, counting := unreadableService(t)

	results, err := service.Search(context.Background(), `"widget"`, 10)

	require.ErrorIs(t, err, errIndexReader)
	require.ErrorContains(t, err, "search failed")
	require.Nil(t, results)
	require.Zero(t, counting.searches.Load(), "a failed expansion must not reach the index search")
}

func TestLabelledSearch_PhraseExpansionFailureIsReported(t *testing.T) {
	service, counting := unreadableService(t)

	results, err := service.LabelledSearch(context.Background(), `"widget"`, []string{"docs"}, 10)

	require.ErrorIs(t, err, errIndexReader)
	require.ErrorContains(t, err, "labelled search failed")
	require.Equal(t, LabelledResults{}, results)
	require.Zero(t, counting.searches.Load(), "a failed expansion must not reach the index search")
}
