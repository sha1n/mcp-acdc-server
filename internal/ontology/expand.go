package ontology

import (
	"math"
	"slices"
	"sort"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// Direction tells whether a neighbor was reached over an outgoing edge of the
// previous node (Outgoing) or an incoming one (Incoming).
type Direction int

const (
	Outgoing Direction = iota + 1
	Incoming
)

// ExpandOptions configures Neighborhood.
type ExpandOptions struct {
	// Depth is the maximum number of hops, 1 or 2. Values below 1 yield no
	// neighbors; values above 2 are treated as 2.
	Depth int
	// SkipUtilityHub drops utility hubs entirely (automatic expansion). When
	// false, hubs are listed but never expanded through.
	SkipUtilityHub bool
}

// Neighbor is an entity reached from the expansion root.
type Neighbor struct {
	Node *Node
	// Via is the edge between the previous node on Path and Node, in its
	// stored orientation.
	Via Edge
	// Direction is the orientation of Via relative to the previous node.
	Direction Direction
	Hops      int
	// Score is the product of the relation weights along Path divided by
	// sqrt(max(1, InDegree(Node))).
	Score float64
	// Path lists the node IDs from the root to Node, both included.
	Path []NodeID
}

// Impact is an entity that transitively depends on or implements the blast
// radius root.
type Impact struct {
	Node  *Node
	Depth int
	// Path lists the edges from the root outward: Path[0].To is the root,
	// Path[i].From == Path[i+1].To, and the last edge's From is Node. Among
	// shortest paths it is the one whose node ID sequence from the root is
	// lexicographically least.
	Path []Edge
}

// relationWeight holds the D12 weights used by neighbor scoring.
var relationWeight = map[domain.RelationType]float64{
	domain.RelationDependsOn:  1.0,
	domain.RelationImplements: 1.0,
	domain.RelationGoverns:    0.8,
	domain.RelationConstrains: 0.8,
	domain.RelationSupersedes: 0.5,
}

// maxExpandDepth is the deepest Neighborhood expansion.
const maxExpandDepth = 2

// expansion is a reached node with the product of relation weights along its path.
type expansion struct {
	Neighbor
	weight float64
}

// Neighborhood expands id in both directions by breadth-first search. Each
// node appears at most once, at its shortest hop count. Results are ordered by
// hops ascending, score descending, then ID ascending. An unknown id yields nil.
func (g *Graph) Neighborhood(id NodeID, opts ExpandOptions) []Neighbor {
	root, ok := g.nodes[id]
	if !ok || opts.Depth < 1 {
		return nil
	}
	depth := min(opts.Depth, maxExpandDepth)
	visited := map[NodeID]bool{id: true}
	frontier := []expansion{{Neighbor: Neighbor{Node: root, Path: []NodeID{id}}, weight: 1}}
	var result []Neighbor
	for hop := 1; hop <= depth && len(frontier) > 0; hop++ {
		var level []expansion
		for _, parent := range frontier {
			if hop > 1 && parent.Node.UtilityHub {
				continue
			}
			level = append(level, g.expandFrom(parent, hop, visited, opts.SkipUtilityHub)...)
		}
		// Expanding parents in ID order makes the first discovery of a node
		// its lexicographically least shortest path (D7).
		sort.Slice(level, func(i, j int) bool { return level[i].Node.ID < level[j].Node.ID })
		frontier = level
		ranked := make([]Neighbor, 0, len(level))
		for _, e := range level {
			ranked = append(ranked, e.Neighbor)
		}
		sortNeighbors(ranked)
		result = append(result, ranked...)
	}
	return result
}

func (g *Graph) expandFrom(parent expansion, hop int, visited map[NodeID]bool, skipHubs bool) []expansion {
	var level []expansion
	visit := func(e Edge, other NodeID, dir Direction) {
		n := g.nodes[other]
		if visited[other] || (skipHubs && n.UtilityHub) {
			return
		}
		visited[other] = true
		w := parent.weight * relationWeight[e.Type]
		path := append(append(make([]NodeID, 0, len(parent.Path)+1), parent.Path...), other)
		level = append(level, expansion{
			Neighbor: Neighbor{
				Node: n, Via: e, Direction: dir, Hops: hop,
				Score: w / math.Sqrt(float64(max(1, g.inDegree[other]))),
				Path:  path,
			},
			weight: w,
		})
	}
	from := parent.Node.ID
	for _, e := range g.out[from] {
		visit(e, e.To, Outgoing)
	}
	for _, e := range g.in[from] {
		visit(e, e.From, Incoming)
	}
	return level
}

func sortNeighbors(ns []Neighbor) {
	sort.SliceStable(ns, func(i, j int) bool {
		a, b := ns[i], ns[j]
		if a.Hops != b.Hops {
			return a.Hops < b.Hops
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.Node.ID < b.Node.ID
	})
}

// impactTrail is a blast radius node with the node IDs of its path from the root.
type impactTrail struct {
	Impact
	nodes []NodeID
}

// BlastRadius walks incoming depends_on and implements edges from id up to
// maxDepth hops. Utility hubs are not skipped. Results are ordered by depth,
// then ID. An unknown id or maxDepth below 1 yields nil.
func (g *Graph) BlastRadius(id NodeID, maxDepth int) []Impact {
	root, ok := g.nodes[id]
	if !ok || maxDepth < 1 {
		return nil
	}
	visited := map[NodeID]bool{id: true}
	frontier := []impactTrail{{Impact: Impact{Node: root}, nodes: []NodeID{id}}}
	var result []Impact
	for depth := 1; depth <= maxDepth && len(frontier) > 0; depth++ {
		// Parents in lexicographic path order: the first discovery of a node
		// is its lexicographically least shortest path.
		sort.Slice(frontier, func(i, j int) bool { return slices.Compare(frontier[i].nodes, frontier[j].nodes) < 0 })
		var next []impactTrail
		for _, parent := range frontier {
			next = append(next, g.impactsOf(parent, depth, visited)...)
		}
		sort.Slice(next, func(i, j int) bool { return next[i].Node.ID < next[j].Node.ID })
		for _, t := range next {
			result = append(result, t.Impact)
		}
		frontier = next
	}
	return result
}

func (g *Graph) impactsOf(parent impactTrail, depth int, visited map[NodeID]bool) []impactTrail {
	var found []impactTrail
	for _, e := range g.in[parent.Node.ID] {
		if !propagatesImpact(e.Type) || visited[e.From] {
			continue
		}
		visited[e.From] = true
		found = append(found, impactTrail{
			Impact: Impact{
				Node:  g.nodes[e.From],
				Depth: depth,
				Path:  append(append(make([]Edge, 0, len(parent.Path)+1), parent.Path...), e),
			},
			nodes: append(append(make([]NodeID, 0, len(parent.nodes)+1), parent.nodes...), e.From),
		})
	}
	return found
}

func propagatesImpact(t domain.RelationType) bool {
	return t == domain.RelationDependsOn || t == domain.RelationImplements
}
