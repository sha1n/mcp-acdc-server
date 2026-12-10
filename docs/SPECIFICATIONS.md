# ACDC MCP Server Specifications

## Functional Specifications

The ACDC (Agent Content Discovery Companion) MCP Server is designed to serve organization-wide Markdown documents to AI agents via the Model Context Protocol (MCP). It acts as a bridge between static content directories and AI agents, providing discovery, search, and retrieval capabilities.

### Core Principles
1.  **Centralized Content**: Operates on a local directory (typically a mounted volume) containing static Markdown documents.
2.  **No Host-Side Configuration**: An MCP host needs no server-specific configuration; it discovers the tools, resources and prompts through the MCP protocol.
3.  **Optional Manifest**: Server info, tool descriptions and the selection use built-in defaults, optionally overridden by a `.acdc/config.yaml` manifest in the content directory.
4.  **Transport Agnostic**: Supports both `stdio` (local process) and `sse` (HTTP) transports.

---

## Configuration

The server is configured via environment variables, command-line flags, or a `.env` file in the current working directory. CLI flags take precedence over environment variables, which take precedence over `.env` file values.

| Environment Variable | CLI Flag | Description | Default |
| :--- | :--- | :--- | :--- |
| `ACDC_MCP_CONTENT_DIR` | `--content-dir`, `-c` | Content directory; a `.acdc/config.yaml` there is optional (see Content Directory Structure). | current working directory |
| `ACDC_MCP_TRANSPORT` | `--transport`, `-t` | Communication transport: `stdio` or `sse`. | `stdio` |
| `ACDC_MCP_HOST` | `--host`, `-H` | Host interface to bind for SSE transport. | `0.0.0.0` |
| `ACDC_MCP_PORT` | `--port`, `-p` | Port to listen on for SSE transport. | `8080` |
| `ACDC_MCP_SEARCH_MAX_RESULTS` | `--search-max-results`, `-m` | Max results returned by the search tool. | `10` |
| `ACDC_MCP_SEARCH_KEYWORDS_BOOST` | `--search-keywords-boost` | Boost factor for keyword matches. | `3.0` |
| `ACDC_MCP_SEARCH_HEADING_BOOST` | `--search-heading-boost` | Boost factor for heading path (`heading_path`) matches. | `2.5` |
| `ACDC_MCP_SEARCH_TITLE_BOOST` | `--search-title-boost` | Boost factor for document title (`source_title`) matches. | `2.0` |
| `ACDC_MCP_SEARCH_PATH_BOOST` | `--search-path-boost` | Boost factor for path label (`path_labels`) matches. | `1.25` |
| `ACDC_MCP_SEARCH_CONTENT_BOOST` | `--search-content-boost` | Boost factor for content matches. | `1.0` |
| `ACDC_MCP_SEARCH_RESULT_MODE` | `--search-result-mode` | Search output detail: `references` or `content`. | `references` |
| `ACDC_MCP_SEARCH_IN_MEMORY` | `--search-in-memory` | Hold the search index in memory instead of on disk. | `true` |
| `ACDC_MCP_AUTH_TYPE` | `--auth-type`, `-a` | Authentication mode for SSE: `none`, `basic`, `apikey`. | `none` |
| `ACDC_MCP_AUTH_BASIC_USERNAME` | `--auth-basic-username`, `-u` | Username for Basic Auth. | - |
| `ACDC_MCP_AUTH_BASIC_PASSWORD` | `--auth-basic-password`, `-P` | Password for Basic Auth. | - |
| `ACDC_MCP_URI_SCHEME` | `--uri-scheme`, `-s` | URI scheme for document URIs (RFC 3986 compliant). | `acdc` |
| `ACDC_MCP_AUTH_API_KEYS` | `--auth-api-keys`, `-k` | Comma-separated list of valid API keys for `apikey` auth. | - |
| `ACDC_MCP_UI_ENABLED` | `--ui-enabled` | Serve the read-only Web UI (`/ui/`) and its JSON API (`/api/v1/`) on the SSE server. Ignored with a warning under `stdio`. | `false` |
| `ACDC_MCP_UI_MAX_RESULTS` | `--ui-max-results` | Default number of Web UI search results; must be `1`–`100`, validated only when the UI is enabled and on every `acdc-mcp browse`. | `20` |

---

## Content Directory Structure

`.acdc/config.yaml` at the root of `ACDC_MCP_CONTENT_DIR` is optional. If it is absent, the server falls back to built-in zero-config defaults (see 0 below) rather than failing startup. If it is present, documents are discovered in one of two mutually exclusive modes, selected by the presence of an `index` block in `.acdc/config.yaml`:

```text
/ (content directory)
└── .acdc/
    ├── config.yaml         # Server info, tool, and index configuration (Optional — see 0. Zero-Config Defaults)
    └── resources/          # Resources directory: used when `index` is absent
        ├── guide.md
        └── subfolder/
            └── details.md
```

### 0. Zero-Config Defaults (`.acdc/config.yaml` absent)

-   **Activation**: Triggered only when `.acdc/config.yaml` does not exist at the content directory. A manifest that exists but cannot be read, fails to parse as YAML, or fails `Validate()` is still a fatal startup error — only a *missing* file falls back to defaults.
-   **Built-in selection**: Equivalent to a manifest with `index.include: ["README.md", "docs/**/*.md"]` (no `exclude`), which uses the same discovery by selection described in 2b, with the same optional-frontmatter title and description derivation.
-   **Error handling (lenient)**: Unlike an explicit `index` block, the built-in selection tolerates matching zero files: it is logged as a warning and the server starts with an empty catalog instead of failing. Per-file read, parse, and URI-construction failures are skipped with a warning in both modes, as described in 2b. Configuration-shape errors — an invalid, absolute, or root-escaping glob pattern, a selected non-Markdown file, or a content directory that cannot be resolved — remain fatal, exactly as in 2b.
-   **Directory pruning**: `.git` is always skipped during traversal, under both zero-config and 2b. Under zero-config only, `node_modules`, `vendor`, `dist`, `build`, `target`, and `.venv` are also skipped, so a repository's dependency and build-output directories are never searched during discovery. The content directory itself is never pruned, even if its name matches one of these.
-   **Derived server info**: The server name is `"<base> Documentation"`, where `<base>` is the base name of the resolved `--content-dir` path (falling back to `"Repository"` if no meaningful base name can be derived, e.g. the root directory). The version is the build-injected binary version, or `0.0.0` when it is empty. Instructions are generated from a built-in template naming the repository:
    ```text
    Documentation for the <base> repository: guides, references, design documents, specs and plans kept under docs/, plus the top-level README.

    Search here before answering questions about this repository's conventions, architecture, decisions, or planned work. Prefer these documents over assumptions drawn from source code alone.
    ```
-   **Startup log**: When defaults are used, the server logs `.acdc/config.yaml not found, using built-in defaults` at info level, with the derived server name and the built-in selection's `include` patterns.

### 1. Manifest (`.acdc/config.yaml`)

Defines the server info, optional tool overrides, and the optional selection.

**Schema:**
```yaml
server:
  name: <string>        # Display name of the MCP server
  version: <string>     # Semantic version string
  instructions: <string> # Delivered to MCP hosts as the MCP server's `instructions` field

tools:                  # Optional: Override default tool descriptions
  - name: search
    description: <string> 
  - name: read
    description: <string> 

index:                  # Optional: switches discovery to configured chunk indexing
  include:               # Required if `index` is present: glob patterns, relative to the content directory
    - docs/**/*.md
  exclude:               # Optional: glob patterns; always wins over `include`
    - docs/generated/**
```
*Note: If the `tools` section is omitted or a specific tool is not listed, the server provides high-quality default descriptions for the `search` and `read` tools.*

### 2a. Discovery from the Resources Directory (`.acdc/resources/`, `index` absent)

-   **Discovery**: The server recursively scans `.acdc/resources/` for `.md` and `.markdown` files. A missing directory yields zero resources (not an error).
-   **URI Scheme**: `<scheme>://<relative_path_without_extension>` (default scheme: `acdc`)
    -   Example: `.acdc/resources/docs/guide.md` -> `acdc://docs/guide`
    -   With `--uri-scheme myorg`: `.acdc/resources/docs/guide.md` -> `myorg://docs/guide`
    -   The scheme must be RFC 3986 compliant (starts with a letter, followed by letters/digits/`+`/`-`/`.`).
    -   Windows backslashes are normalized to forward slashes.
-   **File Format**: Must be Markdown with YAML Frontmatter.
-   **Error handling**: A file with invalid YAML, missing frontmatter, missing `name`/`description`, or a document path that cannot be constructed into a valid document URI (e.g. containing an ASCII control character) is skipped with a warning log; it does not fail startup.

**Frontmatter Requirements:**
```markdown
---
name: <string>          # Required: Human-readable title
description: <string>   # Required: Brief summary for listing
keywords:               # Optional: List of keywords for search boosting
  - keyword1
  - keyword2
---
Markdown content follows...
```

### 2b. Discovery by Selection (`index` present)

-   **Discovery**: Files under the content directory matching `index.include` (and not matching `index.exclude`) are indexed, using [doublestar](https://github.com/bmatcuk/doublestar) glob syntax where `**` matches zero or more path segments (`docs/**/*.md` matches both `docs/guide.md` and `docs/api/guide.md`). Patterns must be relative to the content directory; absolute or root-escaping patterns fail startup. `exclude` always wins over `include`. `.git` is always skipped during traversal (see also the zero-config-only pruning in 0 above).
-   **URI Scheme**: Same construction as resources-directory discovery, relative to `--content-dir` instead of `.acdc/resources/`.
-   **File Format**: Must be `.md` or `.markdown`. YAML frontmatter is **optional**; when present it must still be valid.
-   **Title and description derivation**: `name` falls back to the first `#` (H1) heading, `description` to the first paragraph, when frontmatter omits them. `description` is always truncated to 200 Unicode characters, whether it came from frontmatter or the fallback paragraph. `keywords` has no fallback.
-   **Error handling**: Discovery separates how the index was *configured* from what it *found*. Configuration-level failures fail server startup: `index.include` missing/empty, an invalid/absolute/root-escaping glob pattern, zero files matched, a matched file that is not Markdown, or a content directory that cannot be resolved (e.g. a broken symlink). Content-level failures never fail startup, in either discovery mode: a matched file that cannot be read, cannot be parsed (e.g. invalid YAML frontmatter), whose URI cannot be constructed as a valid document URI (e.g. a document path containing an ASCII control character), or whose URI is already claimed by an earlier document (see [Duplicate document URI](#3-chunking-and-chunk-uris-both-modes)) is logged at `WARN` with its document path and the underlying reason, then skipped, while its siblings are still indexed. One malformed document therefore costs one missing resource — never a server that refuses to start, and never a catalog that silently stops updating on the mid-session refresh described in [Content Refresh](#content-refresh), which abandons a whole refresh cycle on any error discovery does report.
-   **Not part of this release**: persistence across restarts. The catalog and search index are rebuilt fully at startup, and rebuilt again mid-session whenever a refresh detects a content change — see [Content Refresh](#content-refresh).

### 3. Chunking and Chunk URIs (Both Modes)

Chunking is not specific to a selection: regardless of which discovery mode selected a document, every discovered document — from the resources directory or a selection — is split into chunks before indexing, and `search` always returns chunk URIs, never bare document URIs.

-   **Chunk boundaries**: A new section starts at every heading at the document's outer block level, of any level — a section never includes its subsections' content, though its `heading_path` still records the full ancestry (e.g. `["Configuration", "Authentication"]`). Headings nested in lists or block quotes are not section boundaries. A heading with no visible text starts no section; the content under it stays in the section before it. Every other such heading starts a section and claims its fragment, even when the section yields no chunk because it has no content before the next such heading. The preamble, the content before the first section, is addressed with the reserved fragment `document`. A heading whose text has no letters or digits (e.g. `# !!!`) falls back to the slug `section`, de-duplicated like any other slug (`section-1`, ...).
-   **Soft splitting**: A nonempty preamble or section yields one or more chunks. A new part starts at a block boundary when adding the next block would take the current part past a soft limit of **4,000 Unicode code points**; every part is still tagged with the section's full heading path. A single block longer than the limit is not split, and when it is the first block under a heading it stays in the same part as the heading.
-   **Chunk and section URIs**: An unsplit section is `<document-uri>#<heading-slug>` (or `<document-uri>#document` for the preamble). A split section's parts are `<document-uri>#<heading-slug>~1`, `~2`, ... — every part, including the first, carries the suffix; a split preamble's parts are `#document~1`, `#document~2`, .... Reading the bare `#<heading-slug>` (or `#document`) of a split section or preamble returns the whole of it by joining its parts. Duplicate heading text produces de-duplicated fragments (`#overview-1`, `#overview-2`, ...).
-   **Per-document cap**: `search` caps results per document before returning up to `ACDC_MCP_SEARCH_MAX_RESULTS`: 1 chunk per document in `references` mode, 2 in `content` mode. Because the cap discards candidates, the internal candidate window adapts — it starts at `ACDC_MCP_SEARCH_MAX_RESULTS` × 5 and widens ×4 for up to two further retrievals (×20, ×80) while the result list is short and candidates remain, so a document with many matching sections does not shorten the result list.
-   **Path labels**: Each chunk is also ranked on path labels derived from the document path (split on `/`, `-`, `_`, whitespace, and camelCase boundaries; lowercased; deduplicated), indexed with a 1.25x boost — see `path_labels` below.
-   **Duplicate document URI**: If two discovered documents resolve to the same URI — for example, `guide.md` and `guide.markdown` selected side by side both produce `<scheme>://guide` — the first one the walk reaches is indexed and the second is skipped with a `WARN` naming both paths. Both discovery modes present files in sorted canonical-path order, so which document wins is stable across restarts.

See the [Authoring Resources Guide](authoring-resources.md#chunking-and-chunk-uris) for full details and the [Repository Docs example](../examples/repository-docs/).

---

## Tools

The server always implements and registers the following MCP tools. Their descriptions can be customized via `.acdc/config.yaml`, but sensible defaults are provided.

### `search`
Performs a full-text search over indexed chunks and returns search results, optionally with the full chunk body.

*   **Input Schema:**
    ```json
    {
      "query": "string (Required) - Natural language or keyword query"
    }
    ```
*   **Behavior:**
    *   Rejects an empty or whitespace-only `query` with a tool error (`isError: true`) whose text is `query must not be empty`; no search runs.
    *   Searches against `source_title`, `path_labels`, `heading_path`, `content`, and `keywords` fields, with stemming throughout; fuzzy matching (distance 1) applies to all but `path_labels`, which is matched exactly.
    *   Applies boosting, each boost configurable: `keywords` (3.0), `heading_path` (2.5), `source_title` (2.0), `path_labels` (1.25), `content` (1.0).
    *   Applies the per-document cap — see [Chunking and Chunk URIs](#3-chunking-and-chunk-uris-both-modes).
*   **Output:**
    Text summary of results in the format:
    ```text
    Search results for '<query>':

    - **<Title>** · [<Chunk URI>](<Chunk URI>)
      - <Path> > <Heading Path> · lines <Start>-<End> · score <Score>
      - <Snippet>

    <Full chunk body — only when ACDC_MCP_SEARCH_RESULT_MODE=content>
    ...
    ```
    `<Snippet>` is one line of plain text from the chunk (Markdown syntax removed from prose, line breaks replaced by spaces, at most 200 characters of text plus the `…` markers for omitted text) whose only markup is `<mark>` around matches; text is not escaped.
    Code span and code block text is not parsed as Markdown: its syntax is kept. In an inline code span, the backtick delimiters are dropped, each line ending (LF, CRLF or CR) becomes a space, and then, unless the content is all spaces, one space is trimmed from each side when it both begins and ends with a space, per the CommonMark code span rules. In a code block, the fence delimiters are dropped and the lines are joined with spaces, without their line endings and trailing whitespace. Either way the snippet stays on one line. That text is indexed and searchable, and its matches are marked, so Markdown syntax or URLs inside a code example can appear, and be marked, in a snippet.
    *If no results found, returns a descriptive message.*

    The text above is the only content item. The tool also declares an `outputSchema` and returns the same results as `structuredContent`:
    ```json
    {
      "query": "<query>",
      "results": [
        {
          "uri": "<Chunk URI>",
          "sourceUri": "<Document URI>",
          "sourceTitle": "<Title>",
          "sourcePath": "<Path>",
          "headingPath": ["<Heading>", "..."],
          "startLine": 1,
          "endLine": 9,
          "score": 1.25,
          "snippet": "<Snippet>",
          "content": "<Full chunk body>"
        }
      ]
    }
    ```
    *   `results` holds the same entries, in the same order, as the text output; it is `[]` when nothing matched.
    *   `headingPath` is always an array, `[]` for a chunk with no enclosing heading.
    *   `snippet` is exactly the snippet line of the text output.
    *   `content` is present only with `ACDC_MCP_SEARCH_RESULT_MODE=content`; in `references` mode the field is omitted.

### `read`
Retrieves the raw content addressed by a URI: a whole document, a single chunk, or a whole (possibly multi-part) section — see [Chunking and Chunk URIs](#3-chunking-and-chunk-uris-both-modes).

*   **Input Schema:**
    ```json
    {
      "uri": "string (Required) - A document, chunk or section URI (e.g. acdc://path or acdc://path#fragment)"
    }
    ```
*   **Behavior:**
    *   A document URI (`<scheme>://path`) returns the full document with frontmatter stripped; the output starts at the first content line: empty and whitespace-only (space/tab) lines between the closing `---` and the content are dropped, and the first content line keeps its indentation. A document without frontmatter keeps its leading blank lines. In both cases CRLF line endings are normalized to LF.
    *   A chunk URI (`<scheme>://path#fragment`) returns that chunk's content only.
    *   A section URI for a split section returns all of its parts joined together.
*   **Output:**
    Raw markdown content of the resolved document, chunk, or section.

---

## MCP Resources

In addition to tools, the server exposes documents (not individual chunks) directly via the MCP `resources/list` capability.

*   **URI**: Same as the `<scheme>://` document URI used in tools (default scheme: `acdc`).
*   **Name**: From frontmatter `name`, or the first `#` heading when a selection chose the document and it has no `name` field.
*   **Description**: From frontmatter `description`, or the first paragraph when a selection chose the document and it has no `description` field. Always truncated to 200 Unicode characters, whether it came from frontmatter or the fallback paragraph.
*   **MIME Type**: `text/markdown`.
*   Chunk and section URIs (`<scheme>://path#fragment`) are not listed; they are reachable via `read` once obtained from a `search` result.

---

## Content Refresh

The content directory is re-checked for changes at the start of every `search` call, every `read` call, and every resource read. `resources/list` does not trigger a check: the underlying SDK serves it directly, with no handler to route through revalidation, so its listing can lag behind the other three surfaces until one of them runs.

A check is debounced to at most once every 2 seconds — a burst of requests inside that window is served from the previous result rather than re-walking the content directory. The check itself is layered to keep the common case cheap: it first compares a digest of file paths, sizes, and modification times (no file contents are read) against the last check, and only when that digest changed does it re-discover and diff a content digest, and only when *that* digest also changed does it re-assemble the catalog, rebuild the Bleve search index, publish the new catalog, and reconcile registered resources — sending `notifications/resources/list_changed` to connected sessions when the resource set actually changed. An untouched content directory costs one cheap filesystem walk per debounce interval; the full rebuild only runs on an actual change.

This applies identically to both discovery modes (the resources directory and a selection) and to both transports — there is no way to scope refresh to one or disable it. A walk, discovery, catalog assembly or reindex failure leaves the published catalog and index in place until a later check succeeds; individual invalid documents are skipped. Every such failure is logged and swallowed, and the next debounce interval retries from scratch. This is deliberately different from the fatal startup errors listed elsewhere on this page — a malformed document must never take down a server that has already been serving successfully.

A content-change rebuild holds the search index's write lock for its duration, so a concurrent `search` call briefly blocks until the rebuild finishes. For the zero-config, locally-indexed case this is on the order of milliseconds; for a large curated catalog served over SSE to many concurrent sessions, it is a real (if brief) pause on every edit, with no configuration to opt out of it. Because the replacement index is built before the previous one is released, a rebuild also holds two complete indexes at once — under the default in-memory mode, that is twice the index's memory for its duration.

Persistence across restarts is still not part of this release: the catalog and index are rebuilt from scratch every time a server starts, a per-session server or a shared server, independent of the mid-session refresh described here; a session proxy builds no index (see [Server Mode](configuration.md#server-mode)). The index is held in memory by default; under `--search-in-memory=false` (or `ACDC_MCP_SEARCH_IN_MEMORY=false`) it is written to a temporary directory that is discarded on a clean shutdown, so neither mode survives a restart. A shared server that crashes or is ended by a signal leaves that directory behind (see [Known Limitations](configuration.md#logging-files-and-credentials)).

---

## Transports

The server supports two transport modes, which are **mutually exclusive**. Only one transport can be active at a time.

### Stdio (Default)
*   **Standard Input**: Receives JSON-RPC messages.
*   **Standard Output**: Sends JSON-RPC responses.
*   **Standard Error**: Structured logs (JSON or text).

### SSE (Server-Sent Events)
Used for remote connections.

*   **GET /sse**: Establishes the event stream.
*   **POST /messages**: Endpoint for client JSON-RPC requests.
*   **GET /health**: Health check (200 OK). Always public.

**Authentication (SSE Only):**
*   **Basic**: Standard `Authorization: Basic <base64>` header.
*   **API Key**: `X-API-Key: <key>` header.
*   *Note: Only `/health` is always public.*

### Web UI (Optional)
On the SSE transport, enabled by `ui.enabled`; when disabled, none of these routes is registered, and a request to one that passes the Host check and authentication gets `404`. There they share the SSE listener and sit behind the same authentication middleware as `/sse`. For stdio launches, `acdc-mcp browse` serves the same routes on its own loopback listener. Full reference: [Web UI](web-ui.md).

*   **GET /ui**: `301` to `/ui/`, query string kept.
*   **GET /ui/**: Search page. URL state: `?q=<text>&label=<label>&limit=<n>` (`label` repeatable).
*   **GET /ui/doc?uri=<document URI>**: Document page, always `200`; the page reports missing or unknown URIs.
*   **GET /api/v1/config**: `{"default_limit", "max_limit"}`.
*   **GET /api/v1/labels?q=<prefix>&limit=<1-100, default 10>**: `{"labels": [{"name", "count"}]}`, count descending then name.
*   **GET /api/v1/search?q=<text>&label=<label>&limit=<1-100, default ui.max_results>**: `{"query", "labels", "limit", "total", "results"}`. Labels combine with AND; with neither `q` nor `label`, `results` is empty. Each result's `snippet` is the `search` tool's snippet text, HTML-escaped (Markdown syntax removed from prose, code syntax kept, at most 200 characters, `…` marking omitted text), whose only markup is `<mark>` around matches.
*   **GET /api/v1/document?uri=<document URI>**: `{"uri", "title", "path", "labels", "content", "content_html"}`.
*   **POST /api/v1/viewers/heartbeat**: body `{"viewer_id": "<1-64 of [A-Za-z0-9_-]>"}` with `Content-Type: application/json`; `204` with `Cache-Control: no-store`, `400` (bad `viewer_id`, or trailing non-whitespace after the object), `413` (body over 1 KiB), `415` (other content type), `405` (non-`POST`, `Allow: POST`). Each page sends one on load and about every 30 s. On a shared server the page is a live viewer for 2 minutes after its last heartbeat, and the linger counts down only with no attached session and no live viewer; on the SSE server it has no effect.

Page and asset responses carry `Content-Security-Policy: default-src 'self'; img-src 'self'; style-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-cache`; `/ui` routes accept `GET` and `HEAD` only (`405` otherwise). API responses are JSON with `Cache-Control: no-store`; errors are `{"error": "<message>"}` with `400` (bad `limit`, missing `uri`), `404` (unknown path or document), `405` (non-`GET`; non-`POST` for the heartbeat), or `500` (cause logged, never returned).

A chunk's labels are its path labels plus frontmatter `keywords`, lower-cased and de-duplicated; label filters are exact matches. Rendered Markdown never includes raw HTML or images (images become placeholders, so the page makes no external requests); catalog links point to document pages, `http(s)` links open in a new tab, `mailto:` renders as text, and any other target is marked as a broken link.

---

## Search Implementation Details

*   **Engine**: Bleve (Go) full-text search engine.
*   **Indexing**: Indexes document chunks (not whole documents), in-memory or in a temporary directory — no persistence across restarts. Built in full at startup, and rebuilt in full again mid-session whenever a debounced refresh detects a content change; see [Content Refresh](#content-refresh) for the trigger, debounce interval, and concurrency cost.
*   **Features**:
    *   **Fuzzy Search**: Matches terms with an edit distance of 1 on four of the five indexed fields; `path_labels` is matched exactly.
    *   **Stemming**: Uses the standard English analyzer for language-aware matching.
    *   **Snippets**: Generates dynamic snippets with search term context, marking matches in the indexed plain text of the chunk body. A match inside a URI written in prose — an autolink, a bare URL, or any other `scheme://` URI such as `http://localhost:8080/…` or `acdc://…` — is shown but not marked; a URI in code is code text and is marked as written. Code text is not parsed as Markdown, so a Markdown link inside a code example keeps its syntax in the snippet.
    *   **Per-document cap**: Caps results per document (1 in `references` mode, 2 in `content` mode) so results aren't dominated by a single document, over-fetching candidates — and widening that window when the cap discards them — so the cap does not shorten the result list instead.
*   **Indexed Fields (Default Boosts)**: the `source_` prefix means "of the chunk's document".
    *   `chunk_id`, `source_id`, `source_uri`, `chunk_uri`, `source_path` (Stored, Identifier)
    *   `labels` (Stored, Identifier, no boost): each label as one whole normalized value, matched exactly by label filters and never by the query.
    *   `source_title` (Stored, Indexed, Boost x2.0)
    *   `path_labels` (Stored, Indexed, Boost x1.25)
    *   `heading_path` (Stored, Indexed, Boost x2.5)
    *   `content` (Indexed, Boost x1.0): the chunk body's plain text — the same projection snippets are cut from, with Markdown syntax removed from prose. In prose, link and image text is indexed; link and image destinations (URLs and paths) are not, so a word that appears only in a prose destination does not match. Code span and code block text keeps its syntax (it is not parsed as Markdown), including any link destinations it contains, with code block lines joined by spaces.
    *   `content_markdown` (Stored, not indexed): the chunk body's raw Markdown, returned as-is by `content` result mode and the Web UI.
    *   `keywords` (Stored, Indexed, Boost x3.0, Optional)
    *   `start_line`, `end_line` (Stored, Numeric)
