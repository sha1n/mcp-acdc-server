package app

import (
	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/sha1n/mcp-acdc-server/internal/sharedserver/identity"
)

// statusSettings returns the settings a shared server reports in its status
// line. Each one is named here, so a setting added to config.Settings, and
// every authentication setting, stays unreported until it is listed.
func statusSettings(settings *config.Settings) map[string]any {
	return map[string]any{
		"content_dir":           reportedContentDir(settings.ContentDir),
		"uri_scheme":            settings.Scheme,
		"cross_ref":             settings.CrossRef,
		"search.max_results":    settings.Search.MaxResults,
		"search.in_memory":      settings.Search.InMemory,
		"search.keywords_boost": settings.Search.KeywordsBoost,
		"search.heading_boost":  settings.Search.HeadingBoost,
		"search.title_boost":    settings.Search.TitleBoost,
		"search.path_boost":     settings.Search.PathBoost,
		"search.content_boost":  settings.Search.ContentBoost,
		"search.result_mode":    string(settings.Search.ResultMode),
		"shared_server.linger":  settings.SharedServer.Linger.String(),
	}
}

// reportedContentDir resolves dir as the server identity does, so two
// spellings of one directory are reported alike; a directory that cannot be
// resolved is reported as configured.
func reportedContentDir(dir string) string {
	resolved, err := identity.ResolveContentDir(dir)
	if err != nil {
		return dir
	}
	return resolved
}
