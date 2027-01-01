// Package ontology builds an immutable graph of ontology entities from the
// catalog documents that declare an `ontology:` frontmatter block.
package ontology

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// NodeID is the canonical identity of an entity: its document URI without fragment.
type NodeID string

// Node is an ontology entity.
type Node struct {
	ID          NodeID
	Alias       string
	Type        domain.EntityType
	Title       string
	Description string
	Path        string
	Owns        []string
	UtilityHub  bool
	Hash        string
}

// Edge is a resolved, directed relation between two distinct entities.
type Edge struct {
	From, To NodeID
	Type     domain.RelationType
}

// Reasons recorded in Unresolved.Reason.
const (
	ReasonUnknownTarget = "unknown target"
	ReasonNotAnEntity   = "target is not an ontology entity"
)

// Unresolved is a relation target that does not resolve to an entity.
type Unresolved struct {
	From   NodeID
	Type   domain.RelationType
	Target string
	Reason string
}

// Diagnostics reports authoring problems found while building a graph.
type Diagnostics struct {
	Dangling       []Unresolved
	DuplicateAlias []string // "alias: kept X, ignored Y"
	// OwnsConflicts has one entry per (literal base, wildcard count) bucket
	// that holds rules of more than one node, sorted by base then wildcard
	// count. Each entry names the winning rule and the losing nodes.
	OwnsConflicts []string
}

// Graph is immutable after Build; safe for concurrent readers with no lock.
type Graph struct {
	nodes    map[NodeID]*Node
	order    []NodeID
	alias    map[string]NodeID
	out      map[NodeID][]Edge
	in       map[NodeID][]Edge
	inDegree map[NodeID]int
	owners   []ownerRule
	dangling []Unresolved
}

// relationRank fixes the deterministic order of relation types (D7).
var relationRank = map[domain.RelationType]int{
	domain.RelationDependsOn:  0,
	domain.RelationImplements: 1,
	domain.RelationGoverns:    2,
	domain.RelationConstrains: 3,
	domain.RelationSupersedes: 4,
}

func rankOf(t domain.RelationType) int {
	if r, ok := relationRank[t]; ok {
		return r
	}
	return len(relationRank)
}

// Build builds the graph from catalog documents. Documents with a nil
// Ontology are not nodes but are known, so relations to them are reported
// as dangling with ReasonNotAnEntity.
func Build(docs []domain.Document) (*Graph, Diagnostics) {
	g := &Graph{
		nodes:    map[NodeID]*Node{},
		alias:    map[string]NodeID{},
		out:      map[NodeID][]Edge{},
		in:       map[NodeID][]Edge{},
		inDegree: map[NodeID]int{},
	}
	var diags Diagnostics
	entities, plain := g.addNodes(docs)
	diags.DuplicateAlias = g.indexAliases()
	for _, doc := range entities {
		g.addRelations(doc, plain)
	}
	g.sortAdjacency()
	diags.Dangling = g.Dangling()
	diags.OwnsConflicts = g.buildOwners()
	return g, diags
}

// addNodes registers entity documents in sorted URI order and returns them
// with the set of known non-entity document IDs.
func (g *Graph) addNodes(docs []domain.Document) ([]domain.Document, map[NodeID]bool) {
	sorted := append([]domain.Document(nil), docs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return stripFragment(sorted[i].URI) < stripFragment(sorted[j].URI)
	})
	plain := map[NodeID]bool{}
	var entities []domain.Document
	for _, doc := range sorted {
		id := NodeID(stripFragment(doc.URI))
		if _, dup := g.nodes[id]; dup {
			continue
		}
		if doc.Ontology == nil {
			plain[id] = true
			continue
		}
		g.nodes[id] = newNode(id, doc)
		g.order = append(g.order, id)
		entities = append(entities, doc)
	}
	return entities, plain
}

func newNode(id NodeID, doc domain.Document) *Node {
	spec := doc.Ontology
	n := &Node{
		ID:          id,
		Alias:       spec.ID,
		Type:        spec.Type,
		Title:       doc.Name,
		Description: doc.Description,
		Path:        doc.RelativePath,
		UtilityHub:  spec.UtilityHub,
		Hash:        doc.Fingerprint,
	}
	if canOwn(spec.Type) && len(spec.Owns) > 0 {
		n.Owns = append([]string(nil), spec.Owns...)
	}
	return n
}

func canOwn(t domain.EntityType) bool {
	return t == domain.EntityModule || t == domain.EntityContract
}

// indexAliases assigns each alias to the first node in sorted ID order.
func (g *Graph) indexAliases() []string {
	var dups []string
	for _, id := range g.order {
		a := g.nodes[id].Alias
		if a == "" {
			continue
		}
		if kept, taken := g.alias[a]; taken {
			dups = append(dups, fmt.Sprintf("%s: kept %s, ignored %s", a, kept, id))
			continue
		}
		g.alias[a] = id
	}
	return dups
}

func (g *Graph) addRelations(doc domain.Document, plain map[NodeID]bool) {
	from := NodeID(stripFragment(doc.URI))
	for relType, targets := range doc.Ontology.Relations {
		seen := map[NodeID]bool{}
		for _, target := range targets {
			to, ok := g.Resolve(target)
			if !ok {
				g.dangling = append(g.dangling, unresolved(from, relType, target, plain))
				continue
			}
			if to == from || seen[to] {
				continue
			}
			seen[to] = true
			e := Edge{From: from, To: to, Type: relType}
			g.out[from] = append(g.out[from], e)
			g.in[to] = append(g.in[to], e)
			if structural(relType) {
				g.inDegree[to]++
			}
		}
	}
}

// structural reports whether edges of type t count towards in-degree.
func structural(t domain.RelationType) bool {
	return t == domain.RelationDependsOn || t == domain.RelationImplements
}

func unresolved(from NodeID, t domain.RelationType, target string, plain map[NodeID]bool) Unresolved {
	reason := ReasonUnknownTarget
	if plain[NodeID(stripFragment(target))] {
		reason = ReasonNotAnEntity
	}
	return Unresolved{From: from, Type: t, Target: target, Reason: reason}
}

func (g *Graph) sortAdjacency() {
	for _, edges := range g.out {
		sort.Slice(edges, func(i, j int) bool {
			return edgeLess(edges[i].Type, edges[i].To, edges[j].Type, edges[j].To)
		})
	}
	for _, edges := range g.in {
		sort.Slice(edges, func(i, j int) bool {
			return edgeLess(edges[i].Type, edges[i].From, edges[j].Type, edges[j].From)
		})
	}
	d := g.dangling
	sort.Slice(d, func(i, j int) bool {
		if d[i].From != d[j].From {
			return d[i].From < d[j].From
		}
		if rankOf(d[i].Type) != rankOf(d[j].Type) {
			return rankOf(d[i].Type) < rankOf(d[j].Type)
		}
		return d[i].Target < d[j].Target
	})
}

func edgeLess(ta domain.RelationType, a NodeID, tb domain.RelationType, b NodeID) bool {
	if rankOf(ta) != rankOf(tb) {
		return rankOf(ta) < rankOf(tb)
	}
	if ta != tb {
		return ta < tb
	}
	return a < b
}

func stripFragment(uri string) string {
	if i := strings.IndexByte(uri, '#'); i >= 0 {
		return uri[:i]
	}
	return uri
}

// Node returns the entity with the given canonical ID.
func (g *Graph) Node(id NodeID) (*Node, bool) {
	n, ok := g.nodes[id]
	return n, ok
}

// Len returns the number of entities in the graph.
func (g *Graph) Len() int {
	return len(g.nodes)
}

// Nodes returns all entities sorted by ID.
func (g *Graph) Nodes() []*Node {
	nodes := make([]*Node, 0, len(g.order))
	for _, id := range g.order {
		nodes = append(nodes, g.nodes[id])
	}
	return nodes
}

// Out returns the outgoing edges of id, sorted by relation rank then target ID.
func (g *Graph) Out(id NodeID) []Edge {
	return append([]Edge(nil), g.out[id]...)
}

// In returns the incoming edges of id, sorted by relation rank then source ID.
func (g *Graph) In(id NodeID) []Edge {
	return append([]Edge(nil), g.in[id]...)
}

// InDegree returns the number of resolved incoming depends_on and implements
// edges of id. Governs, constrains and supersedes edges are excluded so that
// attaching ADRs to a node does not dampen its neighbor score.
func (g *Graph) InDegree(id NodeID) int {
	return g.inDegree[id]
}

// Dangling returns the unresolved relation targets, sorted by source ID,
// relation rank, then target.
func (g *Graph) Dangling() []Unresolved {
	return append([]Unresolved(nil), g.dangling...)
}
