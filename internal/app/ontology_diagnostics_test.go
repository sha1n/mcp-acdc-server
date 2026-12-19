package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
	"github.com/sha1n/mcp-acdc-server/internal/resources"
	"github.com/stretchr/testify/require"
)

// Log contract for graph diagnostics (plan D18): one summary Warn, then one
// Warn per issue in Dangling, DuplicateAlias, OwnsConflicts order, capped.
const (
	ontologySummaryMsg = "ontology graph has diagnostics"
	ontologyIssueMsg   = "ontology diagnostic"
)

type capturedLogs struct{ buf bytes.Buffer }

func (c *capturedLogs) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(&c.buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func (c *capturedLogs) records(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(c.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		out = append(out, rec)
	}
	return out
}

func withMsg(records []map[string]any, msg string) []map[string]any {
	var out []map[string]any
	for _, rec := range records {
		if rec["msg"] == msg {
			out = append(out, rec)
		}
	}
	return out
}

func TestLogOntologyDiagnostics_CapsPerIssueWarns(t *testing.T) {
	diags := ontology.Diagnostics{}
	for i := range 25 {
		diags.Dangling = append(diags.Dangling, ontology.Unresolved{
			From: "acdc://module", Type: domain.RelationDependsOn,
			Target: fmt.Sprintf("missing-%02d", i), Reason: ontology.ReasonUnknownTarget,
		})
	}
	diags.DuplicateAlias = []string{"a: kept x, ignored y", "b: kept x, ignored y", "c: kept x, ignored y"}
	diags.OwnsConflicts = []string{"conflict-1", "conflict-2"}
	logs := &capturedLogs{}

	logOntologyDiagnostics(logs.logger(), diags)

	records := logs.records(t)
	require.Len(t, records, 1+maxOntologyDiagnosticLogs)
	for _, rec := range records {
		require.Equal(t, "WARN", rec["level"])
	}
	summary := withMsg(records, ontologySummaryMsg)
	require.Len(t, summary, 1)
	require.EqualValues(t, 25, summary[0]["dangling"])
	require.EqualValues(t, 3, summary[0]["duplicate_alias"])
	require.EqualValues(t, 2, summary[0]["owns_conflicts"])
	require.EqualValues(t, 30-maxOntologyDiagnosticLogs, summary[0]["omitted"])

	issues := withMsg(records, ontologyIssueMsg)
	require.Len(t, issues, maxOntologyDiagnosticLogs)
	for i, rec := range issues {
		require.Equal(t, "dangling", rec["kind"])
		require.Contains(t, rec["detail"], fmt.Sprintf("missing-%02d", i))
	}
}

func TestLogOntologyDiagnostics_LogsEveryKindBelowCap(t *testing.T) {
	diags := ontology.Diagnostics{
		Dangling: []ontology.Unresolved{{
			From: "acdc://module", Type: domain.RelationDependsOn, Target: "missing", Reason: ontology.ReasonUnknownTarget,
		}},
		DuplicateAlias: []string{"a: kept x, ignored y"},
		OwnsConflicts:  []string{"conflict-1"},
	}
	logs := &capturedLogs{}

	logOntologyDiagnostics(logs.logger(), diags)

	records := logs.records(t)
	require.Len(t, withMsg(records, ontologySummaryMsg), 1)
	require.EqualValues(t, 0, withMsg(records, ontologySummaryMsg)[0]["omitted"])
	issues := withMsg(records, ontologyIssueMsg)
	require.Len(t, issues, 3)
	require.Equal(t, []any{"dangling", "duplicate_alias", "owns_conflict"},
		[]any{issues[0]["kind"], issues[1]["kind"], issues[2]["kind"]})
	require.Contains(t, issues[0]["detail"], "missing")
	require.Contains(t, issues[1]["detail"], "a: kept x, ignored y")
	require.Contains(t, issues[2]["detail"], "conflict-1")
}

func TestLogOntologyDiagnostics_NoIssuesLogsNothing(t *testing.T) {
	logs := &capturedLogs{}

	logOntologyDiagnostics(logs.logger(), ontology.Diagnostics{})

	require.Empty(t, logs.records(t))
}

func TestAssembleResourceProvider_LogsGraphDiagnostics(t *testing.T) {
	spec := domain.OntologySpec{
		Type:      domain.EntityModule,
		Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {"missing"}},
	}
	discovery := resources.DiscoveryResult{Documents: []domain.Document{{
		ID: "acdc://module", URI: "acdc://module", Name: "Module", RelativePath: "module.md", Ontology: &spec,
	}}}
	logs := &capturedLogs{}

	provider, err := assembleResourceProvider(logs.logger(), discovery, false, "acdc")

	require.NoError(t, err)
	require.NotNil(t, provider.Ontology())
	require.Len(t, provider.Ontology().Nodes(), 1)
	records := logs.records(t)
	summary := withMsg(records, ontologySummaryMsg)
	require.Len(t, summary, 1)
	require.EqualValues(t, 1, summary[0]["dangling"])
	issues := withMsg(records, ontologyIssueMsg)
	require.Len(t, issues, 1)
	require.Contains(t, issues[0]["detail"], "missing")
}
