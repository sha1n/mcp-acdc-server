# Setting Up an Ontology for a Repository

This guide adds an ontology to your own repository: you declare its modules, contracts, invariants and ADRs in the frontmatter of the Markdown next to the code, start the server on the repository, check what it built, and tell your coding agents to use it. The field reference lives in [Ontology Frontmatter](authoring-resources.md#ontology-frontmatter); this guide links to it instead of repeating it. [`examples/monorepo-ontology`](../examples/monorepo-ontology/) is a complete worked example, and the outputs below come from it.

## 1. What You Get

Once the manifest enables the ontology (step 2) and documents declare entities, four capabilities read the graph:

| Capability | Answers |
| ---------- | ------- |
| `get_entity_subgraph` | What is this module, contract, invariant or ADR, what does it own, and what is it related to? |
| `get_blast_radius` | Which entities depend on or implement this one, directly or transitively? |
| `search` with `graph_depth` | Search results, followed by the neighbors of the ontology entities among them. |
| `check_boundary` | May an agent working on module X edit this path? |

See [What it does](../README.md#what-it-does) for each tool's arguments and limits.

An ontology is worth the upkeep when the repository has boundaries that an agent cannot infer from the file tree: several modules with public contracts between them, decisions (ADRs) and rules (invariants) that apply to specific modules, or shared code that many modules depend on. A single-module repository gets little from it; plain `search` and `read` serve it.

## 2. Choose the Content Directory and Write the Manifest

Use the repository root as the content directory. `owns` globs and the `path` argument of `check_boundary` are both relative to `--content-dir`, so with the root as the content directory they are the repository-relative paths your agents already use.

Create `.acdc/config.yaml` at the root with an `ontology` block that enables the ontology, which is off by default, and an `index` block whose `include` globs cover the Markdown that sits next to the code:

```yaml
server:
  name: My Monorepo
  version: 1.0.0
  instructions: |
    Documentation for this monorepo. Modules, contracts, invariants and ADRs carry an
    `ontology:` frontmatter block; use get_entity_subgraph, get_blast_radius and
    check_boundary to see how they relate.

ontology:
  enabled: true

index:
  include:
    - docs/**/*.md
    - services/**/*.md
    - libs/**/*.md
```

Only an indexed document can be an entity: a module whose `README.md` falls outside `include` is not in the graph, and relations that name it are dangling. See [Selection (`index`)](authoring-resources.md#selection-index) for the pattern syntax and `exclude`, and [`server` block](authoring-resources.md#server-block) for the required server fields, and [`ontology` block](authoring-resources.md#ontology-block) for the switch.

Without a manifest the server indexes only `README.md` and `docs/**/*.md` ([Zero-Config Defaults](authoring-resources.md#zero-config-defaults-no-manifest)), which usually misses module READMEs.

### Check That Git Tracks `.acdc/`

Some users list `.acdc/` in a global gitignore. Then the manifest exists on your machine but is never committed, and teammates and CI run without it. Check tracking with `git ls-files -- .acdc/config.yaml`; it prints the path when the file is tracked. For an untracked file, check ignore rules:

```bash
git check-ignore -v .acdc/config.yaml
```

A matching exclusion rule without a leading `!` means Git ignores the file. In that case either remove `.acdc/` from that ignore file or force-add the manifest; once tracked, Git keeps tracking later edits to it:

```bash
git add -f .acdc/config.yaml
```

## 3. Model the Repository

### Pick Modules and Contracts

- A **module** is a unit that one team or agent works on as a whole, usually a service or library directory. Give it one document, typically the directory's `README.md`, and `owns` its directory.
- A **contract** is a module's public surface that other modules use: an API, a schema, an event format. Give it its own document, `owns` the files that define it, and let its module `implements` it. Other modules `depends_on` the contract, not on the module's internals.
- An **invariant** is a rule that must hold across modules; it `constrains` them.
- An **ADR** records a decision; it `governs` the modules it affects and `supersedes` the ADR it replaces.

Start with the modules and contracts. Invariants and ADRs can be added as you write them.

### One Block per Entity Type

Each entity is one document with an `ontology:` block in its frontmatter. Give every entity an `id` alias, and reference entities by alias in relations.

A module, `services/checkout/README.md`:

```yaml
---
name: Checkout Service
description: Turns a cart into a placed order.
ontology:
  id: checkout
  type: module
  owns:
    - services/checkout/**
  relations:
    depends_on: [pricing, promotions-api, logger]
    implements: [checkout-api]
---
```

A contract, `services/checkout/api/CONTRACT.md`:

```yaml
---
name: Checkout API
description: Public HTTP contract for placing orders.
ontology:
  id: checkout-api
  type: contract
  owns:
    - services/checkout/api/**
  relations:
    depends_on: [logger]
---
```

An invariant, `docs/invariants/price-is-integer-cents.md`:

```yaml
---
name: Prices Are Integer Cents
description: Every monetary amount is an integer number of cents.
ontology:
  id: price-is-integer-cents
  type: invariant
  relations:
    constrains: [pricing, checkout]
---
```

An ADR, `docs/adr/0002-price-rounding-at-checkout.md`:

```yaml
---
name: "ADR 0002: Price Rounding at Checkout"
description: Round the order total once, at checkout.
ontology:
  id: adr-0002
  type: adr
  relations:
    governs: [checkout, pricing]
    supersedes: [adr-0001]
---
```

A shared library that most modules depend on, `libs/logger/README.md`, marked as a [utility hub](authoring-resources.md#utility-hubs) so it does not crowd out more relevant neighbors:

```yaml
---
name: Logger Library
description: Structured logging shared by every service.
ontology:
  id: logger
  type: module
  utility_hub: true
  owns:
    - libs/logger/**
---
```

### Ownership

- `owns` globs are relative to the content directory, must not be absolute and must not contain `..`. They may claim files that are not indexed, such as source code.
- When globs of several entities match a path, the most specific one wins. A contract nested inside its module's directory therefore owns its own files: `services/promotions/api/**` (contract `promotions-api`) wins over `services/promotions/**` (module `promotions`). See [Owns Globs](authoring-resources.md#owns-globs) for the exact ordering.
- Globs of different owners with the same literal directory base and the same number of wildcards trigger one potential-conflict `owns_conflict` warning. All globs remain active: the first matching rule in specificity order wins for each path. Give each entity its own directory.

### Pitfalls

- **Dangling targets.** A relation target that is not an entity, such as a typo or a document without an `ontology:` block, is logged. An unresolved target is omitted from traversal and retained in the entity summary. Fix the alias or add the target's block.
- **Duplicate aliases.** When two entities declare the same `id`, the one whose URI sorts first keeps it, the other can be reached only by its URI, and a `duplicate_alias` warning is logged.
- **`owns` on an invariant or ADR**: a valid `owns` list is ignored with a warning. Only modules and contracts own paths.
- **Only keys inside `ontology` define graph metadata.** `type: module` at the top of the frontmatter does nothing; every ontology key goes inside the `ontology:` block. The ordinary top-level `name` and `description` are still read.
- **An invalid block** (for example an unknown `type` or an invalid glob) is ignored as a whole and the document is not an entity. See [Invalid Blocks and Dangling Targets](authoring-resources.md#invalid-blocks-and-dangling-targets) for the full list.

## 4. Run and Verify

Run this foreground stdio command to inspect startup warnings. `--server-mode session` keeps it separate from any shared server your agents use. Stop it and configure your MCP client or inspector to launch the same command for tool calls; a separate client does not attach to this process:

```bash
acdc-mcp --server-mode session --content-dir /path/to/repository
```

Logs go to stderr. Read the warnings logged at startup; a clean ontology, such as the example, logs none. The warnings below are examples of invalid input, produced by deliberately altered documents. Problems in a single block name the file (timestamps omitted):

```text
level=WARN msg="Ontology block warning" file=docs/adr/0002-price-rounding-at-checkout.md warning="ontology owns is only allowed on module and contract entities, ignored on adr"
level=WARN msg="Ignoring invalid ontology block" file=docs/invariants/price-is-integer-cents.md error="unknown ontology type \"rule\""
```

Problems in the graph as a whole are summarized once, then listed one per line, at most 20:

```text
level=WARN msg="ontology graph has diagnostics" dangling=1 duplicate_alias=1 owns_conflicts=0 omitted=0
level=WARN msg="ontology diagnostic" kind=dangling detail="acdc://services/pricing/README depends_on \"inventory\": unknown target"
level=WARN msg="ontology diagnostic" kind=duplicate_alias detail="pricing: kept acdc://libs/logger/README, ignored acdc://services/pricing/README"
```

Then call the tools on your own entities from an MCP client (see [Connect Coding Agents](#5-connect-coding-agents)), or with any MCP inspector that launches the command. Against the example:

`get_entity_subgraph {"entity": "pricing"}` shows the entity, what it owns, and its relations. An `Unresolved` line lists its dangling targets:

```text
# Pricing Service

- URI: acdc://services/pricing/README
- Type: module
- Alias: pricing
- Owns: `services/pricing/**`

Computes list prices for catalog items.

## Outgoing

- implements → [Pricing API](acdc://services/pricing/api/CONTRACT) (contract) score 0.71
- depends_on → [Logger Library](acdc://libs/logger/README) (module) [utility hub] score 0.41

## Incoming

- depends_on ← [Checkout Service](acdc://services/checkout/README) (module) score 1.00
...
```

`get_blast_radius {"entity": "pricing-api"}` lists the consumers of a contract, grouped by depth:

```text
# Blast radius of Pricing API

- URI: acdc://services/pricing/api/CONTRACT
- Max depth: 3

## Depth 1

- [Pricing Service](acdc://services/pricing/README) (module) via pricing-api ← pricing
- [Promotions Service](acdc://services/promotions/README) (module) via pricing-api ← promotions

## Depth 2

- [Checkout Service](acdc://services/checkout/README) (module) via pricing-api ← pricing ← checkout
```

A module with resolved implemented contracts ends with an `Implements` hint (`Implements: pricing-api; run get_blast_radius on a contract to see its consumers.`). Traversal follows incoming edges only, so a consumer of the contract is listed only if it also depends on the module.

`search {"query": "price rounding", "graph_depth": 1}` returns the usual results and appends a `## Related Ontology Context` section when at least one eligible neighbor of the entities among them fits.

`check_boundary {"active_module": "promotions", "path": "services/pricing/x.go"}` answers with `allow` or `deny` on the first line and a message on the next, also returned as `{allowed, message}` in `structuredContent`:

```text
deny
services/pricing/x.go is owned by module pricing. Do not edit it from promotions; use its public contracts: pricing-api.
```

A path the active module owns, a path in a contract it implements, and a path no entity owns are allowed. A path owned by another module, or by a contract the active module does not implement (depending on it is not enough), is denied. A deny is a normal result, not a tool error. These are tool errors:

- Unknown or empty modules produce `active module "<ref>" is not a known entity`.
- Non-modules produce `active module "<ref>" resolves to <uri>, which is a <type>, not a module`.
- Absolute paths, drive-qualified paths (`C:/repo/x.go`, `C:x.go`) and paths escaping the repository root fail with `path "<path>" must be relative to the repository root` or `path "<path>" escapes the repository root`, on every host OS. `\` is treated as a path separator on every host, so `services\pricing\x.go` is checked as `services/pricing/x.go`. An empty path, or one that resolves to the root (`.`), fails with `path "<path>" must name a file below the repository root`. Interior `..` segments that stay inside are normalized.
- With no indexed entities, the tool fails with `No ontology entities are indexed.` and returns no verdict.

If `get_entity_subgraph` and `get_blast_radius` report `No ontology entities are indexed.`, no indexed document has a valid `ontology:` block: check `index.include` and the startup warnings.

## 5. Connect Coding Agents

Register the server once, with no content directory, as in [Client registration](../README.md#client-registration):

```bash
claude mcp add --scope user --transport stdio acdc -- acdc-mcp
codex mcp add acdc -- acdc-mcp
```

The content directory defaults to the server process's working directory. Claude Code launches the server from the repository root. Codex launches it from its own working directory unless `cwd` is set on the `[mcp_servers.acdc]` table in `~/.codex/config.toml`. Pin `--content-dir` to guarantee the repository root, so that `owns` globs and `check_boundary` paths are relative to it.

On macOS and Linux, default shared stdio launches with matching server identity (including binary version and startup configuration) normally share one server and one index ([Server mode](../README.md#server-mode)). Session mode and fallback launches run separately. You do not need to restart anything after editing an `ontology:` block: `search`, `read` and every ontology tool, `check_boundary` included, re-check the content directory at most once every 2 seconds and pick up the edit. A refresh logs the ontology warnings again, in the shared server's log (see [Server Mode](configuration.md#server-mode)).

Suggested instructions for the repository's `AGENTS.md` or `CLAUDE.md`:

```markdown
## Module boundaries

This repository's modules, contracts, invariants and ADRs are indexed by the `acdc` MCP server.

- Before working on a module, call `get_entity_subgraph` on it to see what it owns, its contracts, and the ADRs and invariants that apply.
- Before editing a file outside the module you are working on, call `check_boundary` with that module as `active_module` and the repository-relative path. On `deny`, use the owner's existing public contract from your module. If the contract itself needs to change, stop and coordinate with its implementers.
- Before changing a contract, call `get_blast_radius` on it and account for every consumer it lists.
- Use `search` with `graph_depth: 1` when a question spans modules.
```

`check_boundary` is advisory: it answers a question and does not block any edit. The instructions above are what make agents ask it. To change what agents read in the tool list itself, override the tool descriptions in the manifest ([Tool Descriptions](configuration.md#tool-descriptions)).

## 6. Troubleshooting

| Symptom | Cause | Fix |
| ------- | ----- | --- |
| `get_entity_subgraph`, `get_blast_radius` and `check_boundary` are not listed, `search` has no `graph_depth`, and the log shows `Ontology blocks found but the ontology is disabled`. | The manifest does not enable the ontology. | Add `ontology: {enabled: true}` to `.acdc/config.yaml` and start a new session. |
| `get_entity_subgraph` and `get_blast_radius` report `No ontology entities are indexed.`; `check_boundary` fails with it. | No indexed document has a valid `ontology:` block. | Widen `index.include`; fix the blocks named by `Ignoring invalid ontology block` warnings. |
| A teammate or CI has no ontology, but you do. | `.acdc/config.yaml` is git-ignored, so the selection falls back to the zero-config defaults. | `git ls-files -- .acdc/config.yaml`; if untracked, `git check-ignore -v .acdc/config.yaml`, then `git add -f .acdc/config.yaml`. |
| `unknown entity "<ref>"` | The reference is neither an entity URI nor an alias. | Use the alias from `id`, or the document URI shown by `search`. |
| A relation is missing; the entity summary lists it under `Unresolved`. | Dangling target: a typo, or the target has no `ontology:` block or is not indexed. | Fix the alias or add the target's block; read `kind=dangling` warnings. |
| An alias resolves to the wrong entity. | Two entities declare the same `id`. | Rename one; read the `kind=duplicate_alias` warning. |
| `check_boundary` allows a path you expected it to deny. | No entity owns the path, or the active module implements the contract that owns it. | Add an `owns` glob; check `Owns` in `get_entity_subgraph`. |
| `check_boundary` denies a path in the active module's own directory. | A more specific glob of another entity, such as a nested contract the module does not implement, owns it. | Add the contract to the module's `implements`, or narrow the other glob. |
| `check_boundary` fails with `active module "<ref>" is not a known entity` or `... not a module`. | `active_module` is empty, unknown, or a contract, invariant or ADR. | Pass a module's alias or URI. |
| `check_boundary` fails saying the path must be relative, escapes the repository root, or must name a file below the repository root. | The path is absolute, leaves the content directory, is empty, or resolves to the root (`.`). | Pass a file path relative to the content directory. |
| `kind=owns_conflict` warning | Two owners have globs with the same literal directory base and wildcard count. All globs stay active; the first matching rule in specificity order wins for each path. | Check whether the globs actually overlap; if they do, give each entity its own directory or a more specific glob. |
| `owns` on an ADR or invariant has no effect. | Only modules and contracts own paths. | Move the glob to the module or contract. |
| An edit to a block is not visible. | Fewer than 2 seconds since the last content check, or the refresh failed. | Call the tool again; read the server's log. |
