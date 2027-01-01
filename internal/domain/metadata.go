package domain

import (
	"fmt"
)

// ManifestServer represents the server section of .acdc/config.yaml
type ManifestServer struct {
	Name         string `yaml:"name"`
	Version      string `yaml:"version"`
	Instructions string `yaml:"instructions"`
}

// ManifestTool represents a tool definition in .acdc/config.yaml
type ManifestTool struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// ManifestIndex represents the index section of .acdc/config.yaml.
type ManifestIndex struct {
	Include []string `yaml:"include"`
	Exclude []string `yaml:"exclude,omitempty"`
}

// Manifest represents the root of .acdc/config.yaml
type Manifest struct {
	Server ManifestServer `yaml:"server"`
	Tools  []ManifestTool `yaml:"tools"`
	Index  *ManifestIndex `yaml:"index,omitempty"`
	// Ontology is nil when the manifest has no ontology block, which leaves
	// the ontology disabled.
	Ontology *ManifestOntology `yaml:"ontology,omitempty"`
}

// ManifestOntology represents the ontology section of .acdc/config.yaml.
type ManifestOntology struct {
	Enabled bool `yaml:"enabled"`
}

// OntologyEnabled reports whether the manifest opts in to the ontology.
func (m *Manifest) OntologyEnabled() bool {
	return m.Ontology != nil && m.Ontology.Enabled
}

// searchDescription is the default search tool description when the ontology
// is disabled.
const searchDescription = `Find relevant standards and guidelines with a full-text search across all indexed documentation.

WHEN TO USE: Use this as your first step before generating code or reviewing implementations. Search for relevant topics to discover which resources apply to your task.

HOW IT WORKS: Searches are performed across source titles, heading paths, file/directory path segments, markdown content, and keywords. Results are chunk citations: each includes the source title, a chunk URI (open it with the read tool), a heading breadcrumb, the matched line range, and a relevant snippet. When the server is configured for content result mode, each result also includes the full text of the matched chunk. The server caps the number of results (10 by default), and this tool has no parameter to change it; refine the query to reach other chunks.`

const searchOntologyContext = `ONTOLOGY CONTEXT: Set graph_depth to 1 to append a Related Ontology Context section with the direct ontology neighbors of the top 3 entity documents among the results (at most 5 each, utility hubs skipped). The section is appended only when at least one eligible neighbor fits; an entity with no neighbors, or only utility-hub neighbors, adds nothing. graph_depth 2 adds hop-2 nodes only when an entity has fewer than 5 listed hop-1 neighbors. The default, 0, adds nothing. With graph_depth > 0, a search that content refreshes keep overtaking fails with a retryable error.`

// DefaultToolMetadata provides sensible defaults for known tools
var DefaultToolMetadata = map[string]ManifestTool{
	"search": {
		Name:        "search",
		Description: searchDescription + "\n\n" + searchOntologyContext,
	},
	"read": {
		Name: "read",
		Description: `Read the full content of a source document, or a single chunk within it. This tool allows you to retrieve markdown content using a URI returned by search or a resource listing.

WHEN TO USE: Use after you have found a relevant URI (e.g., via the search tool or by listing resources) and need to read its content to understand specific standards, guidelines, or instructions.

HOW IT WORKS: Provide a base URI (e.g., 'acdc://guides/getting-started') to read the whole document, or that same URI with a '#fragment' suffix (e.g., 'acdc://guides/getting-started#installation') to read a single chunk, exactly as returned by search. Resource URIs never include a file extension. The scheme defaults to 'acdc://' but may be configured differently by the server operator, so always use the scheme from the URI you were given.`,
	},
	"get_entity_subgraph": {
		Name: "get_entity_subgraph",
		Description: `Describe an ontology entity (a module, contract, ADR or other document that declares an ontology block) and its neighborhood in the architecture graph.

WHEN TO USE: Use before changing code that belongs to a module or contract, to learn what it depends on, what it implements, which decisions govern it, and who depends on it.

HOW IT WORKS: Provide the entity as its document URI, that URI with a '#fragment' suffix as returned by search, or its ontology alias. The result lists the entity's type, owned paths and description, then its outgoing and incoming relations as citations you can open with the read tool. depth 1 (default) lists direct neighbors; depth 2 also lists hop-2 neighbors nested under their hop-1 parent. Utility hubs are listed but never expanded through. Output is bounded; overflow is reported as omitted lines.`,
	},
	"get_blast_radius": {
		Name: "get_blast_radius",
		Description: `List the ontology entities that may be affected by a change to an entity: everything that depends on it or implements it, directly or transitively.

WHEN TO USE: Use before changing a module's or contract's behavior or interface, to find the consumers that must be checked or updated.

HOW IT WORKS: Provide the entity as its document URI, that URI with a '#fragment' suffix as returned by search, or its ontology alias. The tool follows depends_on and implements edges in reverse up to max_depth hops (1 to 5, default 3) and groups impacted entities by depth, each with the path that reaches it. For a module that implements contracts, the result names those contracts; run this tool on a contract to see its consumers. At most 50 impacted entities are listed.`,
	},
	"check_boundary": {
		Name: "check_boundary",
		Description: `Check whether an agent working in one module may edit a file, according to the ownership declared in the ontology.

WHEN TO USE: Use before editing a file outside the module you are working in, to learn whether it belongs to another module or contract and what to use instead.

HOW IT WORKS: Provide active_module (the module's document URI or ontology alias) and path, a repo-relative file path: relative to the server's content dir, without a leading '/' or '..' segments that leave it. The edit is allowed when the path is unowned, owned by the active module, or part of a contract the active module implements; otherwise it is denied with steering text naming the owner and its public contracts. The text result starts with 'allow' or 'deny' on its own line, followed by the explanation. The check is advisory: it does not block edits.`,
	},
}

// DefaultIndexInclude selects the documentation layout assumed when no manifest is present.
var DefaultIndexInclude = []string{"README.md", "docs/**/*.md"}

// defaultInstructionsFormat is the server instructions used when no manifest is present.
// %s is substituted with the raw repository name.
const defaultInstructionsFormat = `Documentation for the %s repository: guides, references, design documents, specs and plans kept under docs/, plus the top-level README.

Search here before answering questions about this repository's conventions, architecture, decisions, or planned work. Prefer these documents over assumptions drawn from source code alone.`

// DefaultMetadata builds the metadata used when the content directory has no .acdc/config.yaml.
// repoName identifies the indexed repository in the server's display name and instructions.
func DefaultMetadata(repoName, version string) Manifest {
	return Manifest{
		Server: ManifestServer{
			Name:         repoName + " Documentation",
			Version:      version,
			Instructions: fmt.Sprintf(defaultInstructionsFormat, repoName),
		},
		Index: &ManifestIndex{Include: append([]string(nil), DefaultIndexInclude...)},
	}
}

// GetToolMetadata returns metadata for the specified tool name, using overrides if provided
// in the config, otherwise falling back to defaults.
func (m *Manifest) GetToolMetadata(name string) ManifestTool {
	for _, t := range m.Tools {
		if t.Name == name {
			return t
		}
	}
	return DefaultToolMetadata[name]
}

// SearchToolMetadata returns the search tool metadata. Without the ontology,
// the default description omits the graph_depth guidance.
func (m *Manifest) SearchToolMetadata() ManifestTool {
	meta := m.GetToolMetadata("search")
	if !m.OntologyEnabled() && !m.hasToolOverride("search") {
		meta.Description = searchDescription
	}
	return meta
}

func (m *Manifest) hasToolOverride(name string) bool {
	for _, t := range m.Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// ToolsMap returns tools as a map for easy lookup
func (m *Manifest) ToolsMap() (map[string]ManifestTool, error) {
	tools := make(map[string]ManifestTool)
	for _, t := range m.Tools {
		if _, exists := tools[t.Name]; exists {
			return nil, fmt.Errorf("duplicate tool name: %s", t.Name)
		}
		tools[t.Name] = t
	}
	return tools, nil
}

// Validate checks for required fields
func (m *Manifest) Validate() error {
	if m.Server.Name == "" {
		return fmt.Errorf("server name is required")
	}
	if m.Server.Version == "" {
		return fmt.Errorf("server version is required")
	}
	if m.Server.Instructions == "" {
		return fmt.Errorf("server instructions are required")
	}
	if m.Index != nil && len(m.Index.Include) == 0 {
		return fmt.Errorf("index.include requires at least one pattern")
	}

	for i, t := range m.Tools {
		if t.Name == "" {
			return fmt.Errorf("tool at index %d missing name", i)
		}
		if t.Description == "" {
			return fmt.Errorf("tool at index %d missing description", i)
		}
	}

	if _, err := m.ToolsMap(); err != nil {
		return err
	}

	return nil
}
