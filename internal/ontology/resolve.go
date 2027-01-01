package ontology

// Resolve maps an entity reference (exact URI, URI#fragment, or alias) to its
// canonical node ID.
func (g *Graph) Resolve(ref string) (NodeID, bool) {
	if ref == "" {
		return "", false
	}
	if id := NodeID(stripFragment(ref)); g.nodes[id] != nil {
		return id, true
	}
	id, ok := g.alias[ref]
	return id, ok
}

// Label names an entity by its alias, or by its URI when it has no alias or
// its declared alias was claimed by another entity (a duplicate-alias loser).
func (g *Graph) Label(id NodeID) string {
	if alias, ok := g.ownedAlias(id); ok {
		return alias
	}
	return string(id)
}

// ownedAlias returns the alias id declares when that alias resolves back to id.
func (g *Graph) ownedAlias(id NodeID) (string, bool) {
	n, ok := g.nodes[id]
	if !ok || n.Alias == "" || g.alias[n.Alias] != id {
		return "", false
	}
	return n.Alias, true
}
