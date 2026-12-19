# Authoring Content

This guide explains how to create and structure Markdown documents for the ACDC MCP server.

## Zero-Config Defaults (No Manifest)

`.acdc/config.yaml` is optional. Point `--content-dir` at any repository that has no manifest and the server starts anyway, indexing `README.md` and `docs/**/*.md` with a built-in server name, version, and instructions naming the repository. Because the manifest is missing (not merely lacking an `index` block), this reuses the same discovery mechanism as a [selection](#selection-index) — frontmatter is optional — but tolerates an empty selection, which would otherwise fail startup: it is logged as a warning and the server starts with an empty catalog. A file that cannot be read or parsed is skipped with a warning, as under any selection.

Add a `.acdc/config.yaml` file to override any of this: give the server a custom name, version, and instructions, restrict or expand which files are indexed, or opt into the resources directory described below. The rest of this guide assumes a manifest is present.

## File Location

By default (when `.acdc/config.yaml` has no `index` block — see [Selection](#selection-index)), place all documents inside the resources directory, the `.acdc/resources/` subdirectory of your content directory:

```
content/
└── .acdc/
    ├── config.yaml
    └── resources/
        ├── getting-started.md
        ├── api/
        │   └── endpoints.md
        └── guides/
            └── deployment.md
```

## Manifest (`.acdc/config.yaml`)

The `.acdc/config.yaml` file in the root of your content directory overrides the [built-in zero-config defaults](#zero-config-defaults-no-manifest): it defines server info and instructions explicitly, and controls tool descriptions, the selection and the ontology. The file is optional — omit it to run with defaults — but once present, the fields below are required within it, and an invalid or unreadable manifest fails startup.

### Structure

```yaml
server:
  name: "My Knowledge Base"
  version: "1.0.0"
  instructions: |
    You are an assistant with access to documentation.
    Use the search tool to find relevant information before answering.
    Always cite documents by their URI when referencing them.

# Optional: enable the ontology (default: disabled)
ontology:
  enabled: true
```

### `server` block

| Field          | Required | Description                                                |
| -------------- | -------- | ---------------------------------------------------------- |
| `name`         | Yes      | Display name for the MCP server                            |
| `version`      | Yes      | Server version string                                      |
| `instructions` | Yes      | System prompt instructions for AI agents                   |

#### The `instructions` Field

The `instructions` field is particularly important—it is delivered to the MCP host verbatim as the MCP server's `instructions`, giving AI agents **system-level guidance** on how to use this server effectively. Well-crafted instructions significantly improve agent behavior.

**What to include:**

- **Context**: Describe what kind of information the server provides
- **Usage guidance**: When and how agents should use the available tools
- **Citation expectations**: How agents should reference documents in responses
- **Constraints**: Any limitations or considerations agents should be aware of

**Example instructions:**

```yaml
instructions: |
  You have access to a technical documentation knowledge base.
  
  SEARCH FIRST: Before answering technical questions, use the search tool
  to find relevant documentation. Search with specific terms.
  
  CITE SOURCES: When referencing information from documents, include
  the document URI so users can verify the information.
  
  COVERAGE: This knowledge base covers API documentation, deployment
  guides, and troubleshooting. It does not cover billing or account
  management topics.
```

### `tools` block

The `tools` block allows overriding descriptions for the server's available tools (`search` and `read`, plus `get_entity_subgraph`, `get_blast_radius` and `check_boundary` when the [ontology is enabled](#ontology-block)). An override for an ontology tool while the ontology is disabled is ignored. If this block is omitted, the server provides high-quality default descriptions for these tools.

You might want to override these defaults to provide more specific instructions for your AI agents, such as adding examples tailored to your content or adjusting the tool's perceived scope to better fit your domain.

If you provide a tool in this section, it requires:

| Field         | Required | Description                              |
| ------------- | -------- | ---------------------------------------- |
| `name`        | Yes      | Tool identifier (must be unique)         |
| `description` | Yes      | Human-readable description of the tool   |

### `ontology` block

The `ontology` block turns on the [ontology](#ontology-frontmatter). It is optional and off by default.

| Field     | Required | Default | Description |
| --------- | -------- | ------- | ----------- |
| `enabled` | No       | `false` | Parse `ontology:` frontmatter blocks into a graph and register the ontology tools |

Without a manifest, without the block, or with `enabled: false`, the server registers only `search` and `read`, and `search` has no `graph_depth` argument. With `enabled: true` it also registers `get_entity_subgraph`, `get_blast_radius` and `check_boundary`. The switch is read once at startup, like the rest of the manifest; see [Manifest and prompt edits](configuration.md#manifest-and-prompt-edits) for when an edit takes effect. It has no command-line flag or environment variable.

### Validation

The server validates `.acdc/config.yaml` at startup and will fail to start if:
- `server.name` is missing or empty
- `server.version` is missing or empty
- `server.instructions` is missing or empty
- Any tool defined in the `tools` section is missing a `name` or `description`
- Duplicate tool names exist
- `ontology.enabled` is not a boolean (for example `enabled: "maybe"` or `enabled: [true]`)

## Chunking and Chunk URIs

Every discovered document — whether found in the resources directory or by a selection (see below) — is split into chunks before indexing, and the `search` tool always returns chunk URIs (`<document-uri>#<fragment>`), never bare document URIs. This section applies to both discovery modes.

### How Documents Are Split

A new section starts at every Markdown heading at the document's outer block level, regardless of level — a section's content never includes its subsections' content. Headings nested in lists or block quotes are not section boundaries: they stay part of the enclosing section's content. A heading with no visible text starts no section either; the content under it stays in the section before it. For example:

```markdown
# Configuration
Parent text.

## Authentication
API keys.
```

produces **two** chunks: one for `# Configuration` containing only "Parent text.", and a separate one for `## Authentication` containing "API keys." The `## Authentication` chunk's heading path is still `["Configuration", "Authentication"]`, so it reflects the nesting even though its content does not include the parent section's body.

The preamble, the content before the first section (if any), is addressed with the reserved fragment `document`. A section claims its fragment even when it yields no chunk because it has no content before the next section. A heading whose text has no letters or digits (e.g. `# !!!`) falls back to the slug `section`, de-duplicated like any other slug (`section-1`, ...).

A nonempty preamble or section yields one or more chunks. A new part starts at a block boundary when adding the next block would take the current part past a soft limit of **4,000 Unicode code points**; every part is still tagged with the section's full heading path. A single block longer than the limit is not split, and when it is the first block under a heading it stays in the same part as the heading.

### Chunk and Section URIs

- An unsplit section is addressable as `<document-uri>#<heading-slug>` (e.g. `acdc://docs/guide#rotating-keys`, or `acdc://docs/guide#document` for the preamble).
- A section split into multiple parts addresses each part as `<document-uri>#<heading-slug>~1`, `#<heading-slug>~2`, and so on — the suffix applies to every part, including the first. A split preamble's parts are `#document~1`, `#document~2`, and so on.
- Reading the bare section URI `<document-uri>#<heading-slug>` (or `#document`) of a *split* section or preamble returns all of it, joining its parts.
- Duplicate heading text within the same document produces de-duplicated fragments (e.g. a second "Overview" heading becomes `#overview-1`).

### Per-Document Cap

To keep results varied across documents, the `search` tool over-fetches candidate chunks internally and then applies a per-document cap before returning up to the configured limit: `references` mode keeps at most one chunk per document; `content` mode keeps at most two.

The cap discards candidates, so the over-fetch adapts rather than being fixed. The candidate window starts at 5x the result limit and widens 4x for up to two further retrievals (20x, then 80x) while the result list is still short and candidates remain. A document with many matching sections therefore costs the result list nothing: its extra chunks are replaced by other documents rather than leaving gaps. A result list can still come back short — when the catalog genuinely holds fewer matching documents than the limit, or when one document's matching sections outnumber the widest candidate window.

### Reading by URI

The `read` tool resolves any URI returned by `search` or `resources/list`:

- A document URI (e.g. `acdc://docs/guide`) returns the full document (frontmatter stripped).
- A chunk URI (e.g. `acdc://docs/guide#rotating-keys~2`) returns only that chunk's content.
- A section URI for a split section or preamble (e.g. `acdc://docs/guide#rotating-keys`) returns all of its parts joined together.

Only documents (not individual chunks) appear in `resources/list`; chunk and section URIs are reachable once you have one, typically from a `search` result.

### Path Labels

Each chunk's search ranking also considers **path labels**, derived from the document path: the path (extension stripped) is split on `/`, `-`, `_`, whitespace, and camelCase boundaries, lowercased, and deduplicated. For example, `docs/apiReference/authGuide.md` produces labels `["docs", "api", "reference", "auth", "guide"]`. Path labels are indexed with a 1.25x boost, so file and directory names that match query terms help a document rank higher — see [Keywords and Search Boosting](#keywords-and-search-boosting).

### Duplicate Document URIs

Regardless of discovery mode, when two discovered documents resolve to the same document URI — for example, `guide.md` and `guide.markdown` sitting side by side and both being selected produce `acdc://guide` — the first one the walk reaches is indexed and the later one is skipped with a warning naming both paths; startup does not fail. Files are walked in sorted path order, so the same document wins on every run.

## Selection (`index`)

By default the server discovers documents in the resources directory, `.acdc/resources/`, each requiring frontmatter (see [Frontmatter in the Resources Directory](#frontmatter-in-the-resources-directory) below). Adding an `index` block to `.acdc/config.yaml` switches **discovery** to a selection instead: any Markdown matched by glob patterns is discovered directly, without requiring the `.acdc/resources/` layout or frontmatter. When `index` is present, it replaces resources-directory discovery entirely — the two modes are not combined. Discovered documents are chunked and searched identically either way — see [Chunking and Chunk URIs](#chunking-and-chunk-uris) above.

### Schema

```yaml
index:
  include:
    - docs/**/*.md
  exclude:
    - docs/generated/**
```

| Field     | Required | Description                                              |
| --------- | -------- | ---------------------------------------------------------- |
| `include` | Yes      | List of glob patterns selecting Markdown files. At least one pattern is required. |
| `exclude` | No       | List of glob patterns to skip, evaluated after `include`.  |

### Pattern Semantics

- Patterns are relative to `--content-dir`. Absolute patterns or patterns that escape the content directory (e.g. `../x.md`) fail at startup.
- Patterns use [doublestar](https://github.com/bmatcuk/doublestar) glob syntax, where `**` matches zero or more path segments. `docs/**/*.md` therefore matches files directly under `docs/` (e.g. `docs/guide.md`) as well as nested files (e.g. `docs/api/auth.md`) — a "zero-depth" match.
- `exclude` always wins: a file matched by `include` is dropped if it also matches any `exclude` pattern.
- Every selected file must have a `.md` or `.markdown` extension; a pattern that selects any other file type fails startup.
- Symlinked files and directories are skipped during discovery.

### Title, Description and Keywords

Frontmatter is **optional** for documents chosen by a selection. When present, it is still parsed as YAML and must be valid. Title, description, and keywords are derived as follows:

| Field         | Source                                                                 |
| ------------- | ----------------------------------------------------------------------- |
| `name`        | Frontmatter `name`, trimmed, if it is nonempty; otherwise the document's first `#` (H1) heading anywhere in the document, even when deeper headings precede it; otherwise empty. |
| `description` | Frontmatter `description`, or the document's first paragraph if absent. Always truncated to 200 Unicode characters, whether it came from frontmatter or the fallback. |
| `keywords`    | Frontmatter `keywords` list. Empty if absent — no fallback derivation.  |

### Selection Errors

A selection fails the server at startup if any of the following occur:

- `index.include` is missing or empty.
- Any `include`/`exclude` pattern is absolute, escapes the content directory, or is not a valid glob.
- No files match a selection declared in the manifest. The built-in selection used under zero-config logs a warning instead and starts with an empty catalog.
- A matched file is not `.md`/`.markdown`.
- The content directory itself cannot be resolved (e.g. a broken symlink at `--content-dir`).

A matched file that cannot be read, fails to parse (including invalid frontmatter YAML, when frontmatter is present), or has a document path that cannot form a valid document URI is skipped with a warning, as in resources-directory discovery; its siblings are still indexed. A document whose URI is already claimed is skipped too — see [Duplicate Document URIs](#duplicate-document-uris) above.

### Resources Directory Discovery

When `index` is absent from `.acdc/config.yaml`, discovery reads the resources directory, `.acdc/resources/`, for `.md` and `.markdown` files: frontmatter with `name` and `description` remains required per file, and files that are missing, invalid, or incomplete are skipped with a warning log rather than failing startup. A missing `.acdc/resources/` directory yields zero documents, not an error.

### Not Yet Supported

Persistence across restarts is not part of this release: the catalog and search index are rebuilt fully at startup, in memory or a temporary directory, with no watcher process behind it. Content changes are still picked up without a restart, though — a `search` call, a `read` call, or a resource read re-checks the content directory (debounced to at most once every 2 seconds) and, only when something actually changed, builds a replacement catalog and index off to the side, without blocking other sessions, and swaps them in. The call that triggered the refresh waits for it and sees the edit; other calls are answered from the previously published content until the new content is published, and only the short publication step briefly excludes searches. See [Also on a per-session server](configuration.md#also-on-a-per-session-server) for what a failed refresh does.

See [Configuration Reference](configuration.md) for the `--search-result-mode` flag that controls how much chunk detail the `search` tool returns, and the [Repository Docs example](../examples/repository-docs/) for a runnable selection setup.

## Frontmatter in the Resources Directory

Resources-directory discovery (used when `index` is absent from `.acdc/config.yaml`) requires each document to start with YAML frontmatter containing required metadata:

```yaml
---
name: "Document Title"
description: "A brief description of what this document contains"
keywords:
  - keyword1
  - keyword2
  - keyword3
---

# Your Markdown Content

The actual content of your document goes here...
```

### Required Fields

| Field         | Type   | Description                                      |
| ------------- | ------ | ------------------------------------------------ |
| `name`        | string | The document's title                             |
| `description` | string | Brief description shown in resource listings     |

### Optional Fields

| Field      | Type     | Description                             |
| ---------- | -------- | --------------------------------------- |
| `keywords` | string[] | List of keywords for search boosting    |

## Keywords and Search Boosting

Keywords provide a way to improve search relevance. When a search query matches a keyword, that document receives a **boost of 3.0** (configurable) compared to matches in regular content — see [What the search boosts actually do](configuration.md#what-the-search-boosts-actually-do).

### How It Works

The search service uses a disjunction query across five fields:

| Field         | Boost | Description                                              |
| ------------- | ----- | --------------------------------------------------------- |
| `source_title`| 2.0x  | Title (configurable)                                      |
| `heading_path`| 2.5x  | The chunk's Markdown heading path (configurable)           |
| `path_labels` | 1.25x | Labels derived from the document path (configurable) — see [Path Labels](#path-labels) |
| `content`     | 1.0x  | Markdown chunk content (configurable)                      |
| `keywords`    | 3.0x  | Frontmatter keywords (configurable)                        |

### Advanced Search Features

ACDC implements several features to improve search accuracy for both humans and AI agents:

- **Stemming**: Powered by the English analyzer, it matches different word forms (e.g., "searching" matches "search").
- **No Typo Tolerance**: Query terms match only after stemming, in every field including path labels, so a misspelling such as "resouce" does not match "resource". A label filter, by contrast, matches whole normalized label values.
- **Exact Phrases**: Words between double quotes (e.g., `"double quotes"`) must appear in every result, in order and next to each other, ignoring case, without stemming. The last word matches any word that starts with it, so `"environment variable"` also matches "environment variables". Every character that is not a letter or digit separates words, so `"node.js"` matches "node js". Unquoted words in the same query only affect ranking. See [How much of a query has to match](configuration.md#how-much-of-a-query-has-to-match).
- **Snippets**: For agents, we provide contextual snippets around the match to help them reason about relevance without reading the whole document.

### Example

Given two documents with identical content:

**Document A** (no keywords):
```yaml
---
name: "Programming Guide"
description: "General programming documentation"
---
Content about software development...
```

**Document B** (with keywords):
```yaml
---
name: "Programming Guide" 
description: "General programming documentation"
keywords:
  - golang
  - go
  - development
---
Content about software development...
```

Searching for `"golang"` will rank **Document B** higher because:
1. Document B matches "golang" in its keywords field (boosted 3x)
2. Document A has no keyword match

### Best Practices for Keywords

1. **Be specific**: Choose keywords that accurately represent the document content
2. **Include synonyms**: Add alternative terms users might search for
3. **Keep it focused**: 3-7 keywords is typically sufficient
4. **Use lowercase**: Keywords are analyzed with standard tokenization

```yaml
keywords:
  - api
  - rest
  - http
  - authentication
  - oauth
```

## URI Generation

Document URIs are automatically generated from the document path (relative to `.acdc/resources/`) using the configured URI scheme (default: `acdc`):

| Document Path               | Generated URI              |
| --------------------------- | -------------------------- |
| `guide.md`                  | `acdc://guide`             |
| `api/endpoints.md`          | `acdc://api/endpoints`     |
| `docs/setup/intro.md`       | `acdc://docs/setup/intro`  |

The URI scheme can be customized via the `--uri-scheme` flag or `ACDC_MCP_URI_SCHEME` environment variable. For example, with `--uri-scheme myorg`:

| Document Path               | Generated URI              |
| --------------------------- | -------------------------- |
| `guide.md`                  | `myorg://guide`            |
| `api/endpoints.md`          | `myorg://api/endpoints`    |

See [Configuration Reference](configuration.md) for details.

The same scheme applies to a [selection](#selection-index), except the document path is relative to `--content-dir` instead of `.acdc/resources/` (e.g. `docs/setup/intro.md` → `acdc://docs/setup/intro`). Chunks within a document are addressed with a `#fragment` suffix on the document URI — see [Reading by URI](#reading-by-uri).

## Ontology Frontmatter

These blocks are read only when the manifest [enables the ontology](#ontology-block); otherwise they are ignored, and if any indexed document has a top-level `ontology` key the server logs once at startup, at INFO level: `Ontology blocks found but the ontology is disabled` with the `documents` count and the hint `set ontology.enabled: true in .acdc/config.yaml`.

A document becomes an **ontology entity** when its frontmatter has an `ontology:` block. Entities and their relations form a graph that the `get_entity_subgraph` and `get_blast_radius` tools and the `graph_depth` argument of `search` read. All ontology keys live inside the block; top-level keys such as `type:` or `status:` are not read, so existing frontmatter is unaffected. The block works in both a [selection](#selection-index) and the [resources directory](#frontmatter-in-the-resources-directory), and adds no required fields to either.

### Example

**File:** `services/checkout/README.md` (URI `acdc://services/checkout/README`)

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

**File:** `libs/logger/README.md`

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

[`examples/monorepo-ontology`](../examples/monorepo-ontology/) is a complete content directory of modules, contracts, an invariant and ADRs. [Setting Up an Ontology for a Repository](ontology-setup.md) walks through modeling, verifying and connecting agents to your own repository.

### Fields

| Field | Required | Description |
| ----- | -------- | ----------- |
| `type` | Yes | `module`, `contract`, `invariant` or `adr`. |
| `id` | No | An alias for the entity. Must not contain `://`. |
| `owns` | No | A list of path globs the entity is responsible for. Only `module` and `contract` entities may own paths. |
| `utility_hub` | No | `true` marks an entity that many others depend on. Default `false`. |
| `relations` | No | A mapping from relation type to a list of target entity references. |

### Entity IDs and Aliases

An entity's ID is its document URI (see [URI Generation](#uri-generation)). A relation target, and the `entity` argument of the tools, may be the URI, the URI with a chunk `#fragment` (which refers to the whole document), or the alias from `id`. Aliases keep references readable and keep working under a custom `--uri-scheme`, where URIs written with `acdc://` would not resolve. When two entities declare the same alias, the one whose URI sorts first keeps it and a warning is logged.

### Relation Types

| Relation | Meaning |
| -------- | ------- |
| `depends_on` | The entity uses the target. |
| `implements` | The entity (usually a module) implements the target (usually a contract). |
| `governs` | The entity (usually an ADR) governs the target. |
| `constrains` | The entity (usually an invariant) constrains the target. |
| `supersedes` | The entity replaces the target (usually an earlier ADR). |

Targets are deduplicated and sorted. A relation from an entity to itself is dropped. Cycles are allowed.

Relations are followed in both directions when listing related entities. Neighbors are ordered by hop count, then by score, then by ID. The score is the product of the relation weights along the path (`depends_on` and `implements` 1.0, `governs` and `constrains` 0.8, `supersedes` 0.5) divided by the square root of the greater of one and the incoming `depends_on` plus `implements` edge count of the neighbor, so widely used entities rank lower (**hub dampening**). `governs`, `constrains` and `supersedes` relations do not count, so attaching ADRs to an entity does not lower its rank.

`get_blast_radius` follows only incoming `depends_on` and `implements` relations: it lists the entities that depend on or implement the given one, transitively. It does not continue from a module to the consumers of the contracts it implements; for a module that implements contracts, its output ends with a line naming them, so you can run `get_blast_radius` on each contract.

### Owns Globs

`owns` globs use the same syntax as [selection patterns](#pattern-semantics): they are matched, case-sensitively, against slash-separated paths relative to `--content-dir`, and `**` matches zero or more path segments. A glob must be relative and must not contain `..`, `.` or empty path segments (such as `./private/**`, `a//b` or a trailing `/`); write the canonical form instead. A glob does not have to match a document: it can claim source files that are not indexed.

When several globs match a path, the most specific one wins. A glob is more specific when its literal prefix (the part before the first wildcard) has more path segments, then when it has fewer wildcards, then when it is longer; the remaining ties go to the entity ID that sorts first. In the example monorepo, `services/promotions/api/**` (contract `promotions-api`) wins over `services/promotions/**` (module `promotions`) for `services/promotions/api/v1.yaml`. Globs of different entities with the same literal directory base and the same wildcard count are logged as a potential conflict: one warning per base and wildcard count, naming the entity and glob with the highest priority and up to five other entities in ID order, followed by `(+N more)` when there are more: `owns conflict on base "<base>" with N wildcard(s): <winner> (<glob>) has the highest priority over K node(s): <others>; all globs stay active`. All globs stay active; the first matching rule in specificity order wins for each path, so globs such as `svc/*.go` and `svc/*.ts` share a warning but never compete for a file.

### Utility Hubs

Mark broadly shared entities, such as a logging library, with `utility_hub: true`:

- `search` with `graph_depth` never lists them as related context.
- `get_entity_subgraph` lists them as direct neighbors but does not expand through them at depth 2.
- `get_blast_radius` treats them like any other entity.

### Invalid Blocks and Dangling Targets

An ontology problem never drops a document: it is still indexed, searchable and readable like any other.

- **Block ignored, with a warning naming the file:** the block is not a mapping; `type` is missing or unknown; `id` is not a string or contains `://`; `utility_hub` is not a boolean; `owns` is not a list of strings, or a glob is empty, absolute, contains `..`, `.` or empty path segments, or is not a valid pattern; `relations` is not a mapping, or a target list is not a list of non-empty strings. The document is not an entity.
- **Part ignored, with a warning:** an unknown key inside the block, an unknown relation type, or `owns` on an `invariant` or `adr` entity. The rest of the block is used.
- **Dangling target:** a relation target that is not a known entity, including a document without an `ontology:` block. The relation is dropped from the graph, a warning is logged when the catalog is built, and `get_entity_subgraph` lists it under `Unresolved` in the entity summary. It resolves on the next content refresh after the target is added.

Warnings go to stderr; a content refresh picks up an edited block like any other edit.

## Complete Example

**File:** `content/.acdc/resources/api/authentication.md`

```yaml
---
name: "Authentication Guide"
description: "How to authenticate API requests using tokens and API keys"
keywords:
  - auth
  - authentication
  - api-key
  - bearer
  - token
  - security
---

# Authentication Guide

This document explains the available authentication methods...

## Bearer Tokens

To authenticate using bearer tokens...

## API Keys

API keys can be passed via the `X-API-Key` header...
```

**Result:**
- **URI**: `acdc://api/authentication`
- **Search boost**: Queries matching "auth", "token", "security", etc. will rank this document higher

## Authoring Prompts

Prompts provide a way to define reusable templates that AI agents can use to perform common tasks. They allow you to capture complex workflows and reasoning patterns as structured templates, ensuring consistency across your team and reducing the cognitive load on agents.

### Why use Prompts?

- **Consistency**: Ensure all team members and agents use the same standard instructions for tasks like code reviews, security audits, or documentation generation.
- **Precision**: Use required arguments to force agents to gather necessary context before execution.
- **Efficiency**: Trigger complex multi-step reasoning with simple shortcuts in compatible MCP hosts.
- **Maintainability**: Centralize your team's "prompt engineering" in version-controlled markdown files.

### File Location

Place prompt files inside the `.acdc/prompts/` subdirectory of your content directory. Discovery is recursive, so prompts can be grouped in subdirectories, and it loads only files with the `.md` extension (not `.markdown`):

```
content/
└── .acdc/
    ├── config.yaml
    ├── resources/
    └── prompts/
        ├── code-review.md
        └── explain-code.md
```

### Prompt Frontmatter Format

Each prompt file must start with YAML frontmatter defining its metadata and arguments:

```yaml
---
name: "Prompt Name"
description: "A description of what this prompt does"
arguments:
  - name: "arg1"
    description: "Description of the first argument"
    required: true
  - name: "arg2"
    description: "Description of the second argument"
    required: false
---
```

#### Fields

| Field         | Type     | Required | Description                                           |
| ------------- | -------- | -------- | ----------------------------------------------------- |
| `name`        | string   | Yes      | Internal identifier and display name for the prompt   |
| `description` | string   | Yes      | Human-readable description shown in prompt listings   |
| `arguments`   | object[] | No       | List of dynamic arguments this prompt accepts        |

#### Argument Fields

| Field         | Type    | Required | Description                                      |
| ------------- | ------- | -------- | ------------------------------------------------ |
| `name`        | string  | Yes      | Argument name used in the template (e.g., `{{.arg1}}`) |
| `description` | string  | No       | Description of the argument                      |
| `required`    | boolean | No       | Whether the argument is required (default: `true`) |

### Template Content

The body of the markdown file is the prompt body. You can use standard Go template syntax to inject arguments.

#### Value Injecting
Use `{{.ArgumentName}}` to inject a value:
```markdown
Hello {{.name}}!
```

#### Conditional Logic
Use `if/else` for conditional content:
```markdown
{{if .commit}}
Focus on commit {{.commit}}.
{{else}}
Focus on all local changes.
{{end}}
```

### How MCP Hosts Show Prompts

Many MCP hosts (like Claude or Gemini) surface prompts as slash commands. This provides a powerful way to trigger complex reasoning tasks with simple shortcuts.

For example, a prompt named `code-review` can be triggered by typing `/code-review` in the agent's chat interface. If the prompt defines arguments, the agent will prompt you for them or you can provide them directly.

### Complete Example

**File:** `content/.acdc/prompts/code-review.md`

```yaml
---
name: code-review
description: Performs a detailed code review.
arguments:
  - name: commit
    description: The git commit hash to review.
    required: false
  - name: instructions
    description: Additional instructions for the review.
    required: false
---
Please perform a detailed code review with the following context:

{{if .commit}}
1. Focus on the changes introduced in commit `{{.commit}}`.
{{else}}
1. Focus on all currently modified files in the repository.
{{end}}

{{if .instructions}}
**Additional Instructions:**
{{.instructions}}
{{end}}

Please provide feedback on architecture, bugs, and security.
```

**Usage:**
- **Slash command** (in MCP hosts that show prompts this way): `/code-review`
- **With Arguments**: `/code-review commit: "abc123" instructions: "Focus on performance"`

### Best Practices for Prompts

1. **Clear Descriptions**: Write descriptions that explain *what* the prompt expects and *why* it's useful. This helps agents decide when to use it.
2. **Explicit Arguments**: Use specific names for arguments (e.g., `commit_hash` instead of `val`).
3. **Template Safety**: `mcp-acdc-server` renders templates with the `missingkey=zero` option, so a key with no value — a missing optional argument or a key not defined in `arguments` — renders as empty text rather than failing. Guard optional arguments with conditional logic so their surrounding text is omitted too.
4. **Markdown Formatting**: Since the output of a prompt is often markdown, use proper formatting in the template to help the agent structure its follow-up response.
5. **Atomic Prompts**: Break complex tasks into smaller, focused prompts (e.g., instead of one "Refactor" prompt, have "Refactor for Performance" and "Refactor for Readability").

## Migrating

Releases before 0.8.0 used three separate `mcp-*` names at the content directory.
They are replaced by a single `.acdc/` directory:

| Before              | After               |
| ------------------- | ------------------- |
| `mcp-metadata.yaml` | `.acdc/config.yaml` |
| `mcp-prompts/`      | `.acdc/prompts/`    |
| `mcp-resources/`    | `.acdc/resources/`  |

Refusal fires on any subset of these names, so a repository need not have had
all three — run only the lines that apply. In a git repository:

```bash
mkdir -p .acdc
git mv mcp-metadata.yaml .acdc/config.yaml
git mv mcp-prompts .acdc/prompts
git mv mcp-resources .acdc/resources
```

The content directory need not be under git — a Docker-mounted volume or a
plain directory built by a content pipeline, for instance. Outside a git
repository, use `mv` instead:

```bash
mkdir -p .acdc
mv mcp-metadata.yaml .acdc/config.yaml
mv mcp-prompts .acdc/prompts
mv mcp-resources .acdc/resources
```

The file format is unchanged — this is a move, not a rewrite.

**Selection patterns do not change.** `include` and `exclude` patterns have always
resolved against the content directory, not against the directory holding the
manifest. `docs/**/*.md` still means `<content-dir>/docs/**/*.md` now that the
manifest lives in a subdirectory; do not add a `../` prefix. Patterns that try to
escape the content directory are rejected at startup, as before.

The server refuses to start while any of `mcp-metadata.yaml` or `mcp-prompts/`
remains at the content directory, naming each one and its replacement. There is no
fallback: a server that started on a stale layout would silently serve
different content. `mcp-resources/` triggers the same refusal only when a
manifest is also present, at `mcp-metadata.yaml` or `.acdc/config.yaml` —
without one, zero-config discovery never scans `mcp-resources/` anyway, so a
bare leftover directory changes nothing silently and does not block startup.

**`.acdc/` is a dot-directory.** A deployment pipeline that copies content with
a shell glob (`cp -r src/*`, `rsync src/*`) or a Docker `COPY ./content/*`
silently drops it, because POSIX globs never match leading dots — copy the
directory itself (`cp -a src/. dst/`, `COPY ./content /content`) instead of a
glob within it. Similarly, a global gitignore may already list `.acdc/`; if
it's ignored, `git add` silently skips a newly created `.acdc/` and the
migration looks committed when it isn't — check with `git status`, and if
needed, `git add -f .acdc` or add `!.acdc/` to the repository's own
`.gitignore` (repo-level rules take precedence over the global excludes file).
