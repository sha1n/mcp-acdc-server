---
status: accepted
---

# The ontology graph is part of the catalog snapshot

Documents declare **ontology entities** in a single `ontology:` frontmatter block, and the server builds one immutable graph from them each time it builds a catalog. The graph is a field of the catalog snapshot (`resources.ResourceProvider`), so it is published by the same atomic swap that publishes the catalog and the search index together. Every ontology tool call loads the snapshot once and answers from that graph only. The search index is read under its own lock, so `search` with `graph_depth` pins the snapshot by compare-and-retry: it reads the current snapshot, runs the query and renders from that snapshot's graph only if it is still current, repeating the query up to 3 attempts and then returning an error. The graph has no lock and is never mutated after it is built.

The requirement asked for a `sync.RWMutex`-protected graph. A mutable graph behind its own lock would be swapped separately from the catalog and the index, so a tool call could see a relation to a document that the catalog it reads from does not hold yet, or no longer holds. Publishing the graph with the snapshot keeps the graph, the catalog and the index consistent, and readers never wait for a content refresh. The mutable state of the layer, the **injection ledger**, has its own mutex.

## Considered options

- **Top-level frontmatter keys (`type:`, `owns:`, `relations:`).** Existing corpora already use a top-level `type:` (for example `type: decision` in `examples/global-corpus`) and `status:`. Reading top-level `type` would turn those documents into broken entities. Every ontology key therefore lives under `ontology:`, and documents without the block are unaffected.
- **A `sync.RWMutex` around a mutable graph.** Rejected for the consistency reason above.
- **Blast radius that continues from a module to the consumers of the contracts it implements.** The traversal follows only incoming `depends_on` and `implements` edges. A module's consumers depend on its contracts, not on the module, so they are not listed; instead the output of a module that implements contracts ends with a line naming those contracts and pointing to `get_blast_radius` on each. Following implemented contracts would report every consumer of an interface as broken by any change to one implementation.
- **Ranking neighbors by score across hops.** Neighbors are ordered by hops ascending, then score descending, then entity ID. A score-first order could list a hop-2 entity before a hop-1 entity, and the per-direction line cap could then drop a direct neighbor in favor of an indirect one. The cap is applied in this order before hop-2 lines are nested under their parents.

## Consequences

- Graph build problems (dangling targets, duplicate aliases, potential `owns` conflicts, where all globs stay active) never fail a build or a content refresh; they are logged as warnings and the graph is published without the affected edges.
- The graph changes only when the catalog is rebuilt, so an edited relation becomes visible after the next successful content refresh, like any other document edit.
- The injection ledger tracks at most a fixed number of sessions, set when it is constructed, and evicts the least recently used one beyond that cap. Each previously seen entity can be returned again on its first encounter after eviction. Deduplication holds while the session remains resident and has not been reset.
