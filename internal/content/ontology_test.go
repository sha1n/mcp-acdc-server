package content

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/stretchr/testify/require"
)

// ontologyMetadata decodes frontmatter the way discovery does, so the parser is
// exercised against real yaml.v3 value types rather than hand-built maps.
func ontologyMetadata(t *testing.T, frontmatter string) map[string]any {
	t.Helper()
	parsed, err := ParseMarkdown([]byte("---\n"+frontmatter+"---\n\n# Body\n"), FrontmatterRequired)
	require.NoError(t, err)
	return parsed.Metadata
}

func TestParseOntology_NotAnEntity(t *testing.T) {
	tests := []struct {
		name         string
		frontmatter  string
		wantWarnings []string
	}{
		{name: "block absent", frontmatter: "name: Guide\n"},
		{name: "block null", frontmatter: "ontology:\n"},
		{name: "explicit null", frontmatter: "ontology: null\n"},
		{name: "top-level type is not an ontology key", frontmatter: "type: decision\nstatus: accepted\n"},
		{name: "scalar block", frontmatter: "ontology: module\n", wantWarnings: []string{"ontology"}},
		{name: "list block", frontmatter: "ontology:\n  - module\n", wantWarnings: []string{"ontology"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, warnings, err := ParseOntology(ontologyMetadata(t, tt.frontmatter))

			require.NoError(t, err)
			require.Nil(t, spec)
			requireWarnings(t, tt.wantWarnings, warnings)
		})
	}
}

func TestParseOntology_NilMetadata(t *testing.T) {
	spec, warnings, err := ParseOntology(nil)

	require.NoError(t, err)
	require.Nil(t, spec)
	require.Empty(t, warnings)
}

func TestParseOntology_ValidBlocks(t *testing.T) {
	tests := []struct {
		name         string
		frontmatter  string
		want         domain.OntologySpec
		wantWarnings []string
	}{
		{
			name:        "minimal module",
			frontmatter: "ontology:\n  type: module\n",
			want:        domain.OntologySpec{Type: domain.EntityModule},
		},
		{
			name:        "contract",
			frontmatter: "ontology:\n  type: contract\n",
			want:        domain.OntologySpec{Type: domain.EntityContract},
		},
		{
			name:        "invariant",
			frontmatter: "ontology:\n  type: invariant\n",
			want:        domain.OntologySpec{Type: domain.EntityInvariant},
		},
		{
			name:        "adr",
			frontmatter: "ontology:\n  type: adr\n",
			want:        domain.OntologySpec{Type: domain.EntityADR},
		},
		{
			name: "full module block",
			frontmatter: "ontology:\n" +
				"  id: checkout\n" +
				"  type: module\n" +
				"  utility_hub: true\n" +
				"  owns:\n" +
				"    - services/checkout/**\n" +
				"    - services/checkout/*.go\n" +
				"  relations:\n" +
				"    depends_on: [pricing, acdc://services/promotions/api/CONTRACT]\n" +
				"    implements: [checkout-api]\n" +
				"    governs: [a]\n" +
				"    constrains: [b]\n" +
				"    supersedes: [c]\n",
			want: domain.OntologySpec{
				ID:         "checkout",
				Type:       domain.EntityModule,
				UtilityHub: true,
				Owns:       []string{"services/checkout/**", "services/checkout/*.go"},
				Relations: map[domain.RelationType][]string{
					domain.RelationDependsOn:  {"acdc://services/promotions/api/CONTRACT", "pricing"},
					domain.RelationImplements: {"checkout-api"},
					domain.RelationGoverns:    {"a"},
					domain.RelationConstrains: {"b"},
					domain.RelationSupersedes: {"c"},
				},
			},
		},
		{
			name: "targets are sorted and deduplicated",
			frontmatter: "ontology:\n  type: module\n  relations:\n" +
				"    depends_on: [zeta, alpha, zeta, mid, alpha]\n",
			want: domain.OntologySpec{
				Type:      domain.EntityModule,
				Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {"alpha", "mid", "zeta"}},
			},
		},
		{
			name:        "self edge is kept for the graph to drop",
			frontmatter: "ontology:\n  id: checkout\n  type: module\n  relations:\n    depends_on: [checkout]\n",
			want: domain.OntologySpec{
				ID:        "checkout",
				Type:      domain.EntityModule,
				Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {"checkout"}},
			},
		},
		{
			name:        "double star owns glob",
			frontmatter: "ontology:\n  type: contract\n  owns: [\"**/api/**\"]\n",
			want:        domain.OntologySpec{Type: domain.EntityContract, Owns: []string{"**/api/**"}},
		},
		{
			name:         "unknown inner key is ignored with a warning",
			frontmatter:  "ontology:\n  type: module\n  colour: blue\n",
			want:         domain.OntologySpec{Type: domain.EntityModule},
			wantWarnings: []string{"colour"},
		},
		{
			name: "unknown relation key is ignored with a warning",
			frontmatter: "ontology:\n  type: module\n  relations:\n" +
				"    depends_on: [pricing]\n    breaks: [logger]\n",
			want: domain.OntologySpec{
				Type:      domain.EntityModule,
				Relations: map[domain.RelationType][]string{domain.RelationDependsOn: {"pricing"}},
			},
			wantWarnings: []string{"breaks"},
		},
		{
			name:         "owns on an invariant is ignored with a warning",
			frontmatter:  "ontology:\n  type: invariant\n  owns: [services/**]\n",
			want:         domain.OntologySpec{Type: domain.EntityInvariant},
			wantWarnings: []string{"owns"},
		},
		{
			name:         "owns on an adr is ignored with a warning",
			frontmatter:  "ontology:\n  type: adr\n  owns: [services/**]\n",
			want:         domain.OntologySpec{Type: domain.EntityADR},
			wantWarnings: []string{"owns"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, warnings, err := ParseOntology(ontologyMetadata(t, tt.frontmatter))

			require.NoError(t, err)
			require.NotNil(t, spec)
			requireSpec(t, tt.want, *spec)
			requireWarnings(t, tt.wantWarnings, warnings)
		})
	}
}

func TestParseOntology_InvalidBlocks(t *testing.T) {
	tests := []struct {
		name        string
		frontmatter string
		wantErr     string
	}{
		{name: "missing type", frontmatter: "ontology:\n  id: checkout\n", wantErr: "type"},
		{name: "unknown type", frontmatter: "ontology:\n  type: service\n", wantErr: "service"},
		{name: "type is not a string", frontmatter: "ontology:\n  type: [module]\n", wantErr: "type"},
		{name: "alias contains a scheme separator", frontmatter: "ontology:\n  id: acdc://checkout\n  type: module\n", wantErr: "id"},
		{name: "alias is not a string", frontmatter: "ontology:\n  id: [checkout]\n  type: module\n", wantErr: "id"},
		{name: "utility_hub is not a bool", frontmatter: "ontology:\n  type: module\n  utility_hub: maybe\n", wantErr: "utility_hub"},
		{name: "owns is not a list", frontmatter: "ontology:\n  type: module\n  owns: {a: b}\n", wantErr: "owns"},
		{name: "owns entry is not a string", frontmatter: "ontology:\n  type: module\n  owns: [[a]]\n", wantErr: "owns"},
		{name: "owns absolute path", frontmatter: "ontology:\n  type: module\n  owns: [/etc/**]\n", wantErr: "/etc/**"},
		{name: "owns parent escape", frontmatter: "ontology:\n  type: module\n  owns: [../other/**]\n", wantErr: "../other/**"},
		{name: "owns inner parent escape", frontmatter: "ontology:\n  type: module\n  owns: [services/../../x/**]\n", wantErr: "services/../../x/**"},
		{name: "owns windows volume path", frontmatter: "ontology:\n  type: module\n  owns: [\"C:/repo/**\"]\n", wantErr: "C:/repo/**"},
		{name: "owns invalid glob", frontmatter: "ontology:\n  type: module\n  owns: [\"services/[a\"]\n", wantErr: "services/[a"},
		{name: "relations is not a map", frontmatter: "ontology:\n  type: module\n  relations: [pricing]\n", wantErr: "relations"},
		{name: "relation targets are not a list", frontmatter: "ontology:\n  type: module\n  relations:\n    depends_on: {a: b}\n", wantErr: "depends_on"},
		{name: "relation target is not a string", frontmatter: "ontology:\n  type: module\n  relations:\n    depends_on: [[a]]\n", wantErr: "depends_on"},
		{name: "relation target is empty", frontmatter: "ontology:\n  type: module\n  relations:\n    depends_on: [\"\"]\n", wantErr: "depends_on"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, _, err := ParseOntology(ontologyMetadata(t, tt.frontmatter))

			require.Error(t, err)
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, spec)
		})
	}
}

func TestParseOntology_OwnsGlobSegments(t *testing.T) {
	tests := []struct {
		glob    string
		wantErr bool
	}{
		{glob: "./private/**", wantErr: true},
		{glob: "a/./b", wantErr: true},
		{glob: "a/.", wantErr: true},
		{glob: "a//b", wantErr: true},
		{glob: "a/", wantErr: true},
		{glob: "private/**"},
		{glob: "svc/*.go"},
		{glob: "**"},
	}
	for _, tt := range tests {
		t.Run(tt.glob, func(t *testing.T) {
			frontmatter := fmt.Sprintf("ontology:\n  type: module\n  owns: [%q]\n", tt.glob)

			spec, _, err := ParseOntology(ontologyMetadata(t, frontmatter))

			if !tt.wantErr {
				require.NoError(t, err)
				require.Equal(t, []string{tt.glob}, spec.Owns)
				return
			}
			require.Error(t, err)
			require.ErrorContains(t, err, fmt.Sprintf("%q", tt.glob))
			require.ErrorContains(t, err, `must not contain "." or empty path segments`)
			require.Nil(t, spec)
		})
	}
}

// requireSpec compares specs treating a nil and an empty Owns or Relations as
// equal: callers must not depend on which one an empty field holds.
func requireSpec(t *testing.T, want, got domain.OntologySpec) {
	t.Helper()
	require.Equal(t, want.ID, got.ID)
	require.Equal(t, want.Type, got.Type)
	require.Equal(t, want.UtilityHub, got.UtilityHub)
	if len(want.Owns) == 0 {
		require.Empty(t, got.Owns)
	} else {
		require.Equal(t, want.Owns, got.Owns)
	}
	if len(want.Relations) == 0 {
		require.Empty(t, got.Relations)
	} else {
		require.Equal(t, want.Relations, got.Relations)
	}
}

// requireWarnings asserts one warning per expected substring, in any order.
func requireWarnings(t *testing.T, want, got []string) {
	t.Helper()
	require.Len(t, got, len(want), "warnings: %v", got)
	for _, fragment := range want {
		found := false
		for _, warning := range got {
			if strings.Contains(strings.ToLower(warning), strings.ToLower(fragment)) {
				found = true
				break
			}
		}
		require.True(t, found, "no warning mentions %q: %v", fragment, got)
	}
}
