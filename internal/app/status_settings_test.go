package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sha1n/mcp-acdc-server/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statusSettingsKeys is the whole allow-list of reported settings.
var statusSettingsKeys = []string{
	"content_dir",
	"cross_ref",
	"search.content_boost",
	"search.heading_boost",
	"search.in_memory",
	"search.keywords_boost",
	"search.max_results",
	"search.path_boost",
	"search.result_mode",
	"search.title_boost",
	"shared_server.linger",
	"uri_scheme",
}

// statusSettingsAuthSentinels are the values of every authentication field
// of statusSettingsTestSettings.
var statusSettingsAuthSentinels = []string{"sentinel-auth-type", "sentinel-username", "sentinel-password", "sentinel-api-key-1", "sentinel-api-key-2"}

// statusSettingsTestSettings sets every field of the settings to a value
// that is neither its zero value nor its default.
func statusSettingsTestSettings(contentDir string) *config.Settings {
	return &config.Settings{
		ContentDir: contentDir,
		Transport:  "sentinel-transport",
		Host:       "sentinel-host",
		Port:       54321,
		Scheme:     "docs",
		CrossRef:   true,
		Search: config.SearchSettings{
			MaxResults:    7,
			InMemory:      true,
			KeywordsBoost: 3.5,
			HeadingBoost:  2.75,
			TitleBoost:    2.25,
			PathBoost:     1.5,
			ContentBoost:  0.5,
			ResultMode:    config.SearchResultModeContent,
		},
		Auth: config.AuthSettings{
			Type:    "sentinel-auth-type",
			Basic:   config.BasicAuthSettings{Username: "sentinel-username", Password: "sentinel-password"},
			APIKeys: []string{"sentinel-api-key-1", "sentinel-api-key-2"},
		},
		UI:           config.UISettings{Enabled: true, MaxResults: 77},
		ServerMode:   "sentinel-server-mode",
		SharedServer: config.SharedServerSettings{ConnectWait: 43 * time.Second, Linger: 90 * time.Second},
	}
}

func resolvedDir(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	return resolved
}

func TestStatusSettings_ReportsExactlyTheAllowListedSettings(t *testing.T) {
	contentDir := resolvedDir(t, t.TempDir())

	got := statusSettings(statusSettingsTestSettings(contentDir))

	// Equal compares the dynamic types too: a boost is a float64, the
	// result mode a plain string, the linger a duration string.
	assert.Equal(t, map[string]any{
		"content_dir":           contentDir,
		"uri_scheme":            "docs",
		"cross_ref":             true,
		"search.max_results":    7,
		"search.in_memory":      true,
		"search.keywords_boost": 3.5,
		"search.heading_boost":  2.75,
		"search.title_boost":    2.25,
		"search.path_boost":     1.5,
		"search.content_boost":  0.5,
		"search.result_mode":    "content",
		"shared_server.linger":  "1m30s",
	}, got)
}

func TestStatusSettings_KeySetIsTheAllowList(t *testing.T) {
	for name, settings := range map[string]*config.Settings{
		"every field set": statusSettingsTestSettings(t.TempDir()),
		"zero settings":   {},
	} {
		t.Run(name, func(t *testing.T) {
			got := statusSettings(settings)

			keys := make([]string, 0, len(got))
			for key := range got {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			assert.Equal(t, statusSettingsKeys, keys)
		})
	}
}

func TestStatusSettings_ValueTypes(t *testing.T) {
	got := statusSettings(statusSettingsTestSettings(t.TempDir()))

	for key, want := range map[string]any{
		"content_dir":           "",
		"uri_scheme":            "",
		"cross_ref":             false,
		"search.max_results":    0,
		"search.in_memory":      false,
		"search.keywords_boost": float64(0),
		"search.heading_boost":  float64(0),
		"search.title_boost":    float64(0),
		"search.path_boost":     float64(0),
		"search.content_boost":  float64(0),
		"search.result_mode":    "",
		"shared_server.linger":  "",
	} {
		assert.IsType(t, want, got[key], "type of %s", key)
	}
}

func TestStatusSettings_LingerIsAGoDurationString(t *testing.T) {
	for linger, want := range map[time.Duration]string{
		30 * time.Second:        "30s",
		time.Second:             "1s",
		90 * time.Second:        "1m30s",
		1500 * time.Millisecond: "1.5s",
	} {
		settings := statusSettingsTestSettings(t.TempDir())
		settings.SharedServer.Linger = linger

		assert.Equal(t, want, statusSettings(settings)["shared_server.linger"])
	}
}

func TestStatusSettings_NeverReportsAuthentication(t *testing.T) {
	got := statusSettings(statusSettingsTestSettings(t.TempDir()))

	require.NotEmpty(t, got)
	for key, value := range got {
		for _, sentinel := range statusSettingsAuthSentinels {
			assert.NotContains(t, key, sentinel)
			assert.NotContains(t, fmt.Sprintf("%#v", value), sentinel, "value of %s", key)
		}
		assert.False(t, strings.Contains(key, "auth"), "key %s", key)
	}
}

func TestStatusSettings_ContentDirIsResolvedThroughSymlinks(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	require.NoError(t, os.Mkdir(target, 0o700))
	link := filepath.Join(base, "link")
	require.NoError(t, os.Symlink(target, link))

	got := statusSettings(statusSettingsTestSettings(link))

	assert.Equal(t, resolvedDir(t, target), got["content_dir"])
}

func TestStatusSettings_ContentDirIsMadeAbsolute(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(base, "docs"), 0o700))
	t.Chdir(base)

	got := statusSettings(statusSettingsTestSettings("docs"))

	assert.Equal(t, filepath.Join(resolvedDir(t, base), "docs"), got["content_dir"])
}

func TestStatusSettings_ContentDirFallsBackToTheConfiguredValue(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "docs")

	got := statusSettings(statusSettingsTestSettings(missing))

	assert.Equal(t, missing, got["content_dir"])
}
