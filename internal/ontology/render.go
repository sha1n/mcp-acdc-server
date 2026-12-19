package ontology

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
)

// Rendering budgets (D14-D16), in runes unless stated otherwise.
const (
	subgraphBudget       = 6000
	summaryBudget        = 1200
	lineBudget           = 160
	directionLineCap     = 25 // lines per subgraph direction
	ownsCap              = 20 // owns globs in the 0-hop summary
	headingTitleMax      = 120
	summaryLineMax       = 200
	omittedLineRunes     = 32 // room reserved for "… N more omitted"
	blastCap             = 50 // impacted entities listed
	relatedBudget        = 1500
	relatedEntities      = 3
	relatedNeighbors     = 5
	sectionHeadingFormat = "\n## %s\n\n"
)

// RenderSubgraph renders the entity summary of id and its neighborhood to the
// given depth (1 or 2) as Markdown within a 6,000-rune budget. Utility hubs
// are listed but not expanded through. Each direction lists at most 25
// neighbors, chosen in (hops, score, ID) order before hop-2 lines are nested
// under their hop-1 parent; the rest is reported as "… N more omitted". An
// unknown id yields "".
func RenderSubgraph(g *Graph, id NodeID, depth int) string {
	n, ok := g.Node(id)
	if !ok {
		return ""
	}
	head := renderSummary(g, n)
	var b strings.Builder
	b.WriteString(head)
	ns := g.Neighborhood(id, ExpandOptions{Depth: depth})
	headings := runeLen(fmt.Sprintf(sectionHeadingFormat, "Outgoing")) + runeLen(fmt.Sprintf(sectionHeadingFormat, "Incoming"))
	sectionBudget := (subgraphBudget - runeLen(head) - headings) / 2
	writeSection(&b, g, "Outgoing", sectionMembers(ns, Outgoing), sectionBudget)
	writeSection(&b, g, "Incoming", sectionMembers(ns, Incoming), sectionBudget)
	return b.String()
}

// renderSummary renders the 0-hop block, ending with the description line.
// Together with the blank line before "## Outgoing" it fits summaryBudget.
func renderSummary(g *Graph, n *Node) string {
	meta := []string{"- URI: " + string(n.ID), "- Type: " + string(n.Type)}
	if alias, ok := g.ownedAlias(n.ID); ok {
		meta = append(meta, "- Alias: "+alias)
	}
	if n.UtilityHub {
		meta = append(meta, "- Utility hub: yes")
	}
	if len(n.Owns) > 0 {
		meta = append(meta, "- Owns: "+formatOwns(n.Owns))
	}
	if u := unresolvedOf(g, n.ID); u != "" {
		meta = append(meta, "- Unresolved: "+u)
	}
	var b strings.Builder
	b.WriteString("# " + truncateRunes(titleOf(n), headingTitleMax) + "\n\n")
	for _, line := range meta {
		b.WriteString(truncateRunes(line, summaryLineMax) + "\n")
	}
	head := b.String()
	if n.Description == "" {
		return head
	}
	// The description is preceded by a blank line and followed by its newline
	// and the blank line that opens the first section.
	avail := summaryBudget - runeLen(head) - 3
	if avail < 1 {
		return head
	}
	return head + "\n" + truncateRunes(n.Description, avail) + "\n"
}

func formatOwns(owns []string) string {
	quoted := make([]string, 0, min(len(owns), ownsCap))
	for _, glob := range owns[:min(len(owns), ownsCap)] {
		quoted = append(quoted, "`"+glob+"`")
	}
	return strings.Join(quoted, ", ")
}

func unresolvedOf(g *Graph, id NodeID) string {
	var parts []string
	for _, u := range g.dangling {
		if u.From == id {
			parts = append(parts, string(u.Type)+" "+u.Target)
		}
	}
	return strings.Join(parts, ", ")
}

// sectionMembers keeps the neighbors whose hop-1 ancestor was reached in dir,
// preserving their (hops, score, ID) order.
func sectionMembers(ns []Neighbor, dir Direction) []Neighbor {
	hopOneDir := map[NodeID]Direction{}
	var members []Neighbor
	for _, n := range ns {
		if n.Hops == 1 {
			hopOneDir[n.Node.ID] = n.Direction
		}
		if hopOneDir[n.Path[1]] == dir {
			members = append(members, n)
		}
	}
	return members
}

type sectionLine struct {
	n    Neighbor
	text string
}

// writeSection selects lines in rank order until the line cap or the rune
// budget is reached, then nests the selected hop-2 lines under their parents.
func writeSection(b *strings.Builder, g *Graph, title string, members []Neighbor, budget int) {
	fmt.Fprintf(b, sectionHeadingFormat, title)
	if len(members) == 0 {
		b.WriteString("_None._\n")
		return
	}
	selected := selectLines(g, members, budget-omittedLineRunes)
	children := map[NodeID][]string{}
	for _, l := range selected {
		if l.n.Hops > 1 {
			children[l.n.Path[1]] = append(children[l.n.Path[1]], l.text)
		}
	}
	for _, l := range selected {
		if l.n.Hops != 1 {
			continue
		}
		b.WriteString(l.text + "\n")
		for _, child := range children[l.n.Node.ID] {
			b.WriteString(child + "\n")
		}
	}
	if omitted := len(members) - len(selected); omitted > 0 {
		fmt.Fprintf(b, "… %d more omitted\n", omitted)
	}
}

func selectLines(g *Graph, members []Neighbor, budget int) []sectionLine {
	var selected []sectionLine
	unfit := map[NodeID]bool{}
	used := 0
	for _, m := range members {
		if len(selected) == directionLineCap {
			break
		}
		if m.Hops > 1 && unfit[m.Path[1]] {
			continue
		}
		text, ok := subgraphLine(g, m)
		if !ok {
			unfit[m.Node.ID] = true
			continue
		}
		cost := runeLen(text) + 1
		if used+cost > budget {
			break
		}
		used += cost
		selected = append(selected, sectionLine{n: m, text: text})
	}
	return selected
}

func subgraphLine(g *Graph, n Neighbor) (string, bool) {
	indent := ""
	if n.Hops > 1 {
		indent = "  "
	}
	suffix := " (" + string(n.Node.Type) + ")"
	if n.Node.UtilityHub {
		suffix += " [utility hub]"
	}
	suffix += fmt.Sprintf(" score %.2f", n.Score)
	return boundedCitation(indent+relationPrefix(n), n.Node, suffix, lineBudget)
}

func relationPrefix(n Neighbor) string {
	arrow := "→"
	if n.Direction == Incoming {
		arrow = "←"
	}
	return "- " + string(n.Via.Type) + " " + arrow + " "
}

// RenderBlastRadius renders BlastRadius(id, maxDepth) grouped by depth, at
// most 50 impacted entities. A module that implements contracts gets a
// trailing line naming them. An unknown id yields "".
func RenderBlastRadius(g *Graph, id NodeID, maxDepth int) string {
	n, ok := g.Node(id)
	if !ok {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Blast radius of %s\n\n- URI: %s\n- Max depth: %d\n",
		truncateRunes(titleOf(n), headingTitleMax), n.ID, maxDepth)
	impacts := g.BlastRadius(id, maxDepth)
	if len(impacts) == 0 {
		fmt.Fprintf(&b, "\nNo entities depend on or implement %s.\n", g.Label(id))
	}
	writeImpacts(&b, g, impacts)
	if contracts := g.implementedContracts(n); len(contracts) > 0 {
		fmt.Fprintf(&b, "\nImplements: %s; run get_blast_radius on a contract to see its consumers.\n",
			strings.Join(contracts, ", "))
	}
	return b.String()
}

func writeImpacts(b *strings.Builder, g *Graph, impacts []Impact) {
	depth := 0
	for i, im := range impacts {
		if i == blastCap {
			fmt.Fprintf(b, "… %d more\n", len(impacts)-blastCap)
			return
		}
		if im.Depth != depth {
			depth = im.Depth
			fmt.Fprintf(b, "\n## Depth %d\n\n", depth)
		}
		b.WriteString(citation("- ", im.Node, " ("+string(im.Node.Type)+") via "+g.impactTrail(im)) + "\n")
	}
}

func (g *Graph) impactTrail(im Impact) string {
	labels := make([]string, 0, len(im.Path)+1)
	for i, e := range im.Path {
		if i == 0 {
			labels = append(labels, g.Label(e.To))
		}
		labels = append(labels, g.Label(e.From))
	}
	return strings.Join(labels, " ← ")
}

// implementedContracts lists the labels of the contracts a module implements;
// implements edges to non-contracts are ignored.
func (g *Graph) implementedContracts(n *Node) []string {
	if n.Type != domain.EntityModule {
		return nil
	}
	var labels []string
	for _, e := range g.out[n.ID] {
		if e.Type == domain.RelationImplements && g.nodes[e.To].Type == domain.EntityContract {
			labels = append(labels, g.Label(e.To))
		}
	}
	return labels
}

// RenderRelatedContext renders the "Related Ontology Context" section for the
// first three distinct known entities in ids (search result order), the
// first five neighbors that render for each, with utility hubs skipped, within
// a 1,500-rune budget.
// It yields "" when no listed entity has neighbors.
func RenderRelatedContext(g *Graph, ids []NodeID, depth int) string {
	const heading = "## Related Ontology Context\n"
	var b strings.Builder
	b.WriteString(heading)
	used := runeLen(heading)
	for _, id := range firstKnown(g, ids, relatedEntities) {
		ns := g.Neighborhood(id, ExpandOptions{Depth: depth, SkipUtilityHub: true})
		if len(ns) == 0 {
			continue
		}
		block := relatedBlock(g, g.nodes[id], ns, relatedBudget-used)
		if block == "" {
			continue
		}
		b.WriteString(block)
		used += runeLen(block)
	}
	if used == runeLen(heading) {
		return ""
	}
	return b.String()
}

func firstKnown(g *Graph, ids []NodeID, limit int) []NodeID {
	seen := map[NodeID]bool{}
	var known []NodeID
	for _, id := range ids {
		if len(known) == limit {
			break
		}
		if _, ok := g.nodes[id]; ok && !seen[id] {
			seen[id] = true
			known = append(known, id)
		}
	}
	return known
}

// relatedBlock renders one entity block within budget, or "" when not even
// its heading and first neighbor fit.
func relatedBlock(g *Graph, root *Node, ns []Neighbor, budget int) string {
	heading, ok := boundedCitation("### ", root, " ("+string(root.Type)+")", lineBudget)
	if !ok {
		return ""
	}
	block := "\n" + heading + "\n\n"
	lines := 0
	for _, n := range ns {
		line, ok := relatedLine(g, n)
		if !ok {
			continue
		}
		line += "\n"
		if runeLen(block)+runeLen(line) > budget {
			break
		}
		block += line
		lines++
		if lines == relatedNeighbors {
			break
		}
	}
	if lines == 0 {
		return ""
	}
	return block
}

func relatedLine(g *Graph, n Neighbor) (string, bool) {
	suffix := " (" + string(n.Node.Type) + ")"
	if n.Hops > 1 {
		suffix += " via " + g.Label(n.Path[len(n.Path)-2])
	}
	return boundedCitation(relationPrefix(n), n.Node, suffix, lineBudget)
}

// citation renders prefix + "[Title](uri)" + suffix with the title shortened
// to headingTitleMax runes.
func citation(prefix string, n *Node, suffix string) string {
	return prefix + "[" + truncateRunes(titleOf(n), headingTitleMax) + "](" + string(n.ID) + ")" + suffix
}

// boundedCitation renders citation shortened to fit maxRunes. It reports false
// when even a one-rune title does not fit, since cutting the URI would break
// the link.
func boundedCitation(prefix string, n *Node, suffix string, maxRunes int) (string, bool) {
	fixed := runeLen(prefix) + runeLen("[](") + runeLen(string(n.ID)) + runeLen(")") + runeLen(suffix)
	limit := min(headingTitleMax, maxRunes-fixed)
	if limit < 1 {
		return "", false
	}
	return prefix + "[" + truncateRunes(titleOf(n), limit) + "](" + string(n.ID) + ")" + suffix, true
}

func titleOf(n *Node) string {
	if n.Title == "" {
		return string(n.ID)
	}
	return n.Title
}

func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}

// truncateRunes shortens s to at most maxRunes runes, ending with "…" when cut.
func truncateRunes(s string, maxRunes int) string {
	if runeLen(s) <= maxRunes {
		return s
	}
	if maxRunes < 1 {
		return ""
	}
	r := []rune(s)
	return string(r[:maxRunes-1]) + "…"
}
