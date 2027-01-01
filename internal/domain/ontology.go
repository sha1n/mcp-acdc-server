package domain

// EntityType classifies a document that declares an ontology block.
type EntityType string

const (
	EntityModule    EntityType = "module"
	EntityContract  EntityType = "contract"
	EntityInvariant EntityType = "invariant"
	EntityADR       EntityType = "adr"
)

// RelationType names a directed edge from one ontology entity to another.
type RelationType string

const (
	RelationDependsOn  RelationType = "depends_on"
	RelationImplements RelationType = "implements"
	RelationGoverns    RelationType = "governs"
	RelationConstrains RelationType = "constrains"
	RelationSupersedes RelationType = "supersedes"
)

// OntologySpec is the validated `ontology:` frontmatter block of a document.
// Relation targets are raw (a URI or an alias), sorted and deduplicated;
// resolving them is the graph's job.
type OntologySpec struct {
	ID         string
	Type       EntityType
	Owns       []string
	UtilityHub bool
	Relations  map[RelationType][]string
}
