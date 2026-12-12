package search

import (
	"context"

	"github.com/blevesearch/bleve/v2/search/query"
)

// textQuery is the text query a search builds for queryStr.
func (s *Service) textQuery(queryStr string) query.Query {
	parsed := parseQuery(queryStr)
	expansions, err := s.expandPhrases(context.Background(), parsed)
	if err != nil {
		panic(err)
	}
	return s.parsedTextQuery(parsed, expansions)
}
