package ontology

import (
	"fmt"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

type ownerRule struct {
	Pattern     string
	Node        NodeID
	literalSegs int
	wildcards   int
	base        string
}

// OwnerOf returns the entity whose most specific `owns` glob matches the
// slash-separated, repo-relative path.
func (g *Graph) OwnerOf(path string) (NodeID, bool) {
	for _, r := range g.owners {
		if ok, _ := doublestar.Match(r.Pattern, path); ok {
			return r.Node, true
		}
	}
	return "", false
}

// buildOwners collects owns rules ordered by specificity (D10) and returns
// the owns conflicts between different nodes.
func (g *Graph) buildOwners() []string {
	for _, id := range g.order {
		for _, p := range g.nodes[id].Owns {
			if doublestar.ValidatePattern(p) {
				g.owners = append(g.owners, newOwnerRule(id, p))
			}
		}
	}
	sort.SliceStable(g.owners, func(i, j int) bool { return ruleLess(g.owners[i], g.owners[j]) })
	return ownsConflicts(g.owners)
}

func newOwnerRule(id NodeID, pattern string) ownerRule {
	base, rest := doublestar.SplitPattern(pattern)
	r := ownerRule{Pattern: pattern, Node: id, wildcards: countWildcards(rest)}
	if base != "." && base != "" {
		r.base = base
		r.literalSegs = strings.Count(base, "/") + 1
	}
	return r
}

// countWildcards counts glob operators, not characters: "**" and a
// character class each count once, and a backslash-escaped character counts
// zero.
func countWildcards(pattern string) int {
	n := 0
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '*':
			n++
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
			}
		case '[':
			n++
			i = classEnd(pattern, i)
		case '?', '{':
			n++
		}
	}
	return n
}

// classEnd returns the index of the "]" closing the character class opened at
// start, treating a leading "!" or "^" and a "]" first in the class as class
// content. An unterminated class extends to the end of the pattern.
func classEnd(pattern string, start int) int {
	i := start + 1
	if i < len(pattern) && (pattern[i] == '!' || pattern[i] == '^') {
		i++
	}
	if i < len(pattern) && pattern[i] == ']' {
		i++
	}
	for ; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case ']':
			return i
		}
	}
	return len(pattern) - 1
}

func ruleLess(a, b ownerRule) bool {
	switch {
	case a.literalSegs != b.literalSegs:
		return a.literalSegs > b.literalSegs
	case a.wildcards != b.wildcards:
		return a.wildcards < b.wildcards
	case len(a.Pattern) != len(b.Pattern):
		return len(a.Pattern) > len(b.Pattern)
	case a.Node != b.Node:
		return a.Node < b.Node
	}
	return a.Pattern < b.Pattern
}

// maxConflictLosers caps the losing nodes listed in one conflict entry.
const maxConflictLosers = 5

type ownsBucket struct {
	base      string
	wildcards int
}

// ownsConflicts groups rules, already in precedence order, by bucket and
// reports each bucket that holds rules of more than one node.
func ownsConflicts(rules []ownerRule) []string {
	buckets := map[ownsBucket][]ownerRule{}
	for _, r := range rules {
		k := ownsBucket{base: r.base, wildcards: r.wildcards}
		buckets[k] = append(buckets[k], r)
	}
	keys := make([]ownsBucket, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].base != keys[j].base {
			return keys[i].base < keys[j].base
		}
		return keys[i].wildcards < keys[j].wildcards
	})
	var conflicts []string
	for _, k := range keys {
		if c, ok := bucketConflict(k, buckets[k]); ok {
			conflicts = append(conflicts, c)
		}
	}
	return conflicts
}

func bucketConflict(k ownsBucket, rules []ownerRule) (string, bool) {
	winner := rules[0]
	seen := map[NodeID]bool{winner.Node: true}
	var losers []string
	for _, r := range rules[1:] {
		if !seen[r.Node] {
			seen[r.Node] = true
			losers = append(losers, string(r.Node))
		}
	}
	if len(losers) == 0 {
		return "", false
	}
	sort.Strings(losers)
	listed := losers[:min(len(losers), maxConflictLosers)]
	msg := fmt.Sprintf("owns conflict on base %q with %d wildcard(s): %s (%s) has the highest priority over %d node(s): %s",
		k.base, k.wildcards, winner.Node, winner.Pattern, len(losers), strings.Join(listed, ", "))
	if extra := len(losers) - len(listed); extra > 0 {
		msg += fmt.Sprintf(" (+%d more)", extra)
	}
	return msg + "; all globs stay active", true
}
