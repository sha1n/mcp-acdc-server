package search

import "github.com/blevesearch/bleve/v2/search/query"

// textQuery is the text query a search builds for queryStr.
func (s *Service) textQuery(queryStr string) query.Query {
	return s.parsedTextQuery(parseQuery(queryStr))
}
