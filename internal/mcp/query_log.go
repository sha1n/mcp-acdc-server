package mcp

import (
	"log/slog"
	"unicode/utf8"
)

// maxLoggedQueryBytes bounds the text a log record carries for each
// caller-supplied string argument, as a query may be up to
// search.MaxQueryBytes, ontology tool arguments are not length-limited, and
// the shared server log is rotated only at startup.
const maxLoggedQueryBytes = 256

func queryLogAttrs(query string) []any {
	return boundedArgLogAttrs("query", query)
}

func boundedArgLogAttrs(name, value string) []any {
	logged := value
	if len(value) > maxLoggedQueryBytes {
		cut := maxLoggedQueryBytes
		for cut > 0 && !utf8.RuneStart(value[cut]) {
			cut--
		}
		logged = value[:cut]
	}
	return []any{
		slog.String(name, logged),
		slog.Int(name+"_bytes", len(value)),
		slog.Bool(name+"_truncated", len(logged) < len(value)),
	}
}
