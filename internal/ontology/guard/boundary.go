// Package guard enforces module boundaries and tracks which ontology entities
// have already been injected into an agent session.
package guard

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/sha1n/mcp-acdc-server/internal/domain"
	"github.com/sha1n/mcp-acdc-server/internal/ontology"
)

// Decision is the outcome of a boundary check.
//
// Owner is the entity whose `owns` glob claims the path: a module or a
// contract; "" when the path is unowned. OwnerModules are the modules that own
// the path: [Owner] when Owner is a module, or every module implementing the
// contract Owner (sorted by ID, possibly empty) when Owner is a contract.
// Contracts are the public contracts of OwnerModules: the union of their
// outgoing `implements` targets, sorted by ID and deduplicated. Owner,
// OwnerModules and Contracts are filled the same way whether the path is
// allowed or denied. Message explains an allow or carries the steering text
// of a deny; it names the normalized path and entities by Graph.Label.
type Decision struct {
	Allowed      bool
	Owner        ontology.NodeID
	OwnerModules []ontology.NodeID
	Contracts    []ontology.NodeID
	Message      string
}

// Checker decides whether an agent working in one module may edit a path.
type Checker struct {
	graph *ontology.Graph
}

// NewChecker returns a Checker over an immutable graph.
func NewChecker(g *ontology.Graph) Checker {
	return Checker{graph: g}
}

// Check decides whether activeModule may edit targetPath.
//
// activeModule is any reference Graph.Resolve accepts and must resolve to a
// module. targetPath is repo-relative; every `\` is replaced with `/` and the
// result is cleaned with path.Clean, so the answer is the same on every host
// OS. It is rejected when drive-qualified (e.g. "C:"), absolute, escaping the
// root with "..", empty, or cleaning to the root ("."). The path is allowed
// when unowned, owned by activeModule, or owned by a contract activeModule
// implements; otherwise it is denied, utility hubs included; implements edges
// to non-contracts grant nothing. Messages name entities by Graph.Label and
// carry the normalized path unquoted.
func (c Checker) Check(activeModule, targetPath string) (Decision, error) {
	active, err := c.resolveModule(activeModule)
	if err != nil {
		return Decision{}, err
	}
	p, err := normalizePath(targetPath)
	if err != nil {
		return Decision{}, err
	}
	owner, ok := c.graph.OwnerOf(p)
	if !ok {
		return Decision{Allowed: true, Message: fmt.Sprintf("%s is not owned by any module or contract.", p)}, nil
	}
	d := Decision{Owner: owner, OwnerModules: c.ownerModules(owner)}
	d.Contracts = c.contractsOf(d.OwnerModules)
	switch {
	case owner == active:
		d.Allowed = true
		d.Message = fmt.Sprintf("%s is owned by module %s.", p, c.graph.Label(active))
	case c.implements(active, owner):
		d.Allowed = true
		d.Message = fmt.Sprintf("%s is part of contract %s, which %s implements.",
			p, c.graph.Label(owner), c.graph.Label(active))
	default:
		d.Message = c.denyMessage(p, active, d)
	}
	return d, nil
}

func (c Checker) resolveModule(ref string) (ontology.NodeID, error) {
	id, ok := c.graph.Resolve(ref)
	if !ok {
		return "", fmt.Errorf("active module %q is not a known entity", ref)
	}
	if n, _ := c.graph.Node(id); n.Type != domain.EntityModule {
		return "", fmt.Errorf("active module %q resolves to %s, which is a %s, not a module", ref, id, n.Type)
	}
	return id, nil
}

func normalizePath(p string) (string, error) {
	slashed := strings.ReplaceAll(p, `\`, "/")
	if path.IsAbs(slashed) || hasDrivePrefix(p) {
		return "", fmt.Errorf("path %q must be relative to the repository root", p)
	}
	cleaned := path.Clean(slashed)
	if p == "" || cleaned == "." {
		return "", fmt.Errorf("path %q must name a file below the repository root", p)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("path %q escapes the repository root", p)
	}
	return cleaned, nil
}

func hasDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// ownerModules returns [owner] for a module owner, or the modules implementing
// a contract owner, sorted by ID.
func (c Checker) ownerModules(owner ontology.NodeID) []ontology.NodeID {
	if n, _ := c.graph.Node(owner); n.Type == domain.EntityModule {
		return []ontology.NodeID{owner}
	}
	var mods []ontology.NodeID
	for _, e := range c.graph.In(owner) {
		if e.Type != domain.RelationImplements {
			continue
		}
		if n, ok := c.graph.Node(e.From); ok && n.Type == domain.EntityModule {
			mods = append(mods, e.From)
		}
	}
	slices.Sort(mods)
	return slices.Compact(mods)
}

// contractsOf returns the sorted, deduplicated contracts modules implement;
// implements edges to non-contracts are ignored.
func (c Checker) contractsOf(modules []ontology.NodeID) []ontology.NodeID {
	var contracts []ontology.NodeID
	for _, m := range modules {
		for _, e := range c.graph.Out(m) {
			if e.Type == domain.RelationImplements && c.isContract(e.To) {
				contracts = append(contracts, e.To)
			}
		}
	}
	slices.Sort(contracts)
	return slices.Compact(contracts)
}

// implements reports whether module implements contract; implementing a
// non-contract grants nothing.
func (c Checker) implements(module, contract ontology.NodeID) bool {
	if !c.isContract(contract) {
		return false
	}
	for _, e := range c.graph.Out(module) {
		if e.Type == domain.RelationImplements && e.To == contract {
			return true
		}
	}
	return false
}

func (c Checker) isContract(id ontology.NodeID) bool {
	n, ok := c.graph.Node(id)
	return ok && n.Type == domain.EntityContract
}

func (c Checker) denyMessage(p string, active ontology.NodeID, d Decision) string {
	owner := c.graph.Label(d.Owner)
	from := c.graph.Label(active)
	if n, _ := c.graph.Node(d.Owner); n.Type == domain.EntityModule {
		if len(d.Contracts) == 0 {
			return fmt.Sprintf("%s is owned by module %s. Do not edit it from %s; "+
				"it exposes no public contracts, coordinate with its owners.", p, owner, from)
		}
		return fmt.Sprintf("%s is owned by module %s. Do not edit it from %s; use its public contracts: %s.",
			p, owner, from, c.names(d.Contracts))
	}
	implementers := "no module"
	if len(d.OwnerModules) > 0 {
		implementers = c.names(d.OwnerModules)
	}
	return fmt.Sprintf("%s is part of contract %s, implemented by %s. Do not edit it from %s; depend on %s instead.",
		p, owner, implementers, from, owner)
}

func (c Checker) names(ids []ontology.NodeID) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = c.graph.Label(id)
	}
	return strings.Join(out, ", ")
}
