package mcp

import (
	"log/slog"
	"unicode/utf8"
)

// maxLoggedQueryBytes bounds the query text a log record carries, as a query
// may be up to search.MaxQueryBytes and the shared server log is rotated only
// at startup.
const maxLoggedQueryBytes = 256

// queryLogAttrs returns the log attributes describing query: at most
// maxLoggedQueryBytes of its text, cut on a rune boundary, its full length
// in bytes, and whether the text was cut.
func queryLogAttrs(query string) []any {
	logged := query
	if len(query) > maxLoggedQueryBytes {
		cut := maxLoggedQueryBytes
		for cut > 0 && !utf8.RuneStart(query[cut]) {
			cut--
		}
		logged = query[:cut]
	}
	return []any{
		slog.String("query", logged),
		slog.Int("query_bytes", len(query)),
		slog.Bool("query_truncated", len(logged) < len(query)),
	}
}
