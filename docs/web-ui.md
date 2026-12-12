# Web UI

The SSE server, and a stdio [shared server](configuration.md#server-mode) through [`acdc-mcp browse`](#acdc-mcp-browse), can serve a read-only browser interface over the same search index that MCP hosts search. People can search the content, filter by label, preview matching chunks, and read whole documents rendered from Markdown, without an MCP host.

On the SSE server the Web UI is **disabled by default**. A deployment that does not enable it behaves exactly as before: `/ui` and `/api/v1/` are not registered and return `404`. With [authentication](#authentication) enabled, authentication runs before routing, so an unauthenticated request to `/ui` or `/api/v1/` gets `401` first, and only an authenticated one gets `404`.

## Enabling it

| CLI Flag | Environment Variable | `.env` key | Description | Default |
|----------|---------------------|------------|-------------|---------|
| `--ui-enabled` | `ACDC_MCP_UI_ENABLED` | `ui.enabled` | Serve the Web UI and its JSON API on the SSE server | `false` |
| `--ui-max-results` | `ACDC_MCP_UI_MAX_RESULTS` | `ui.max_results` | Number of search results the page requests when no limit is chosen. Must be between `1` and `100` | `20` |

`--ui-max-results` is validated only when the UI is enabled: an out-of-range value fails startup with `ui.max_results must be between 1 and 100`, but the same value is ignored while the UI is off. [`acdc-mcp browse`](#acdc-mcp-browse) validates it on every call, whether or not the UI is enabled. It is independent of `--search-max-results`, which limits the MCP `search` tool only.

```bash
acdc-mcp --transport sse --ui-enabled --content-dir ./content
```

```bash
docker run -p 8080:8080 \
  -e ACDC_MCP_TRANSPORT=sse \
  -e ACDC_MCP_UI_ENABLED=true \
  -v $(pwd)/content:/app/content \
  sha1n/mcp-acdc-server:latest
```

Then open `http://<host>:<port>/ui/`.

### SSE transport only

The UI is served by the SSE server, on the same host, port, and listener as `/sse`. There is no separate port. Under `--transport stdio` there is no HTTP server, so `--ui-enabled` has no effect; the server starts normally and logs one warning:

```
level=WARN msg="Web UI requires the sse transport; ui.enabled is ignored"
```

To get the UI for stdio launches, use [`acdc-mcp browse`](#acdc-mcp-browse).

## `acdc-mcp browse`

`acdc-mcp browse` prints the URL of a Web UI over the content that stdio launches with the same settings are served from. It takes the same settings as an MCP launch (flags, `.env`, `ACDC_MCP_*`) and computes the [server identity](configuration.md#server-identity) from them, so the same settings reach the same [shared server](configuration.md#server-mode). It finds that shared server, or starts one, with the same connect wait as a session proxy, and waits for its index build with no time limit. The shared server starts its UI on the first `browse` request and keeps it for the rest of its life; every later `browse` gets the same URL. `browse` prints the URL on stdout, then opens the system browser on it (`open` on macOS, `xdg-open` on Linux and the BSDs) and logs to stderr; with a shared server it then exits `0` right away (for the foreground path, see [Without a shared server](#without-a-shared-server)). `--no-open` only prints the URL, for scripts and SSH sessions. When the browser cannot be opened (no opener on the `PATH`, a headless machine, or an opener error), `browse` logs a warning on stderr and carries on as if it had opened; open the printed URL yourself. On Windows, `browse` has no opener: it prints the URL, logs a `Failed to open the browser` warning on stderr unless `--no-open` is set, and does not open a browser.

```bash
acdc-mcp browse --content-dir ./content
# http://127.0.0.1:54321/ui/, opened in the browser
acdc-mcp browse --content-dir ./content --no-open
# http://127.0.0.1:54321/ui/
```

- **Listener.** The UI listens on `127.0.0.1` on an ephemeral port, separate from any MCP traffic, and serves only `/ui/` and `/api/v1/`: there is no `/sse` and no `/health`. It applies no authentication.
- **`ui.max_results`.** The value sent by the `browse` that started the UI applies for the life of that shared server; values sent by later requests are ignored. It is validated on every `browse`, whether or not `ui.enabled` is set.
- **Lifetime.** A `browse` connection is not an attached session, but while it waits for its reply it holds off the [linger](configuration.md#detached-shared-server-process) like one, and once the URL is returned it is closed and, if the shared server is otherwise idle (no attached session and no live viewer), the linger restarts, as when the last session detaches. So even a cold start whose build outlasts the linger leaves the page it opened a whole linger to send its first heartbeat. Every open page is a [viewer](../GLOSSARY.md): it sends a [heartbeat](#post-apiv1viewersheartbeat) when it loads and about every 30 seconds after, and stays live for 2 minutes after its last one. The linger counts down only while the shared server has no attached session and no live viewer, and restarts from when the last of them goes away, so a page that `browse` opened keeps working for as long as it stays open, even with no session attached. The UI ends with its shared server, so once every page is closed (and has stopped being live) and no session is attached, the shared server exits when the linger runs out, and the URL changes whenever the shared server is replaced. The shared server's log records `Web UI started` with the URL.
- **Ignored settings.** `--ui-enabled`, `--host`, `--port` and the authentication settings (`auth.*`) are accepted and ignored, are not listed in `acdc-mcp browse --help`, and are not passed to a shared server that `browse` starts. `--transport` accepts only `stdio`; set it to use `browse` where `ACDC_MCP_TRANSPORT` or the config file selects `sse`.

### By process ID

`acdc-mcp browse --pid <PID>` opens the Web UI of a shared server that is already running, chosen by its process ID as [`acdc-mcp list`](configuration.md#listing-shared-servers) prints it in the `PID` column. You do not need to repeat the settings that server was launched with.

```bash
acdc-mcp list --servers
acdc-mcp browse --pid 82843
acdc-mcp browse --pid 82843 --no-open
```

- **It never starts anything.** It does not start a shared server and never serves the UI in the foreground, under any server mode. A PID that is not a running shared server of yours fails with `no running shared server of this user has PID <PID>` and exit code `1`. On Windows it fails with `shared server is not supported on windows`.
- **Flags.** Only `--no-open` and `--ui-max-results` may accompany `--pid`. Any other flag fails with an error naming it, for example `--pid cannot be combined with --content-dir`. Settings from the environment and the config file are ignored, except `ui.max_results`; the content directory is not read.
- **`ui.max_results`.** Resolved as usual (flag, environment, config file, default `20`) and validated on every call. It applies only when this request starts the server's Web UI; a UI that already runs keeps its value.
- **Waiting.** A shared server that is still building its index answers when the build is done; there is no time limit, and Ctrl+C ends the wait.
- **How the server is found.** `browse` connects to each socket in the endpoint directory and asks the operating system for the process ID on the other end, then sends its request on that same connection. So it also works for a shared server that `list` shows as `no-status` because an older version started it, as long as that version has `browse`. Each such older server that is checked on the way logs one `Refused shared server connection without a valid hello line` warning.
- The URL, the lifetime of the UI and the absence of authentication are as described above.

### Without a shared server

When the effective server mode is `session` (`--server-mode session`, or any launch on Windows), there is no shared server to serve the UI, so `browse` serves it itself in the foreground. It builds the index, serves the UI on `127.0.0.1` on an ephemeral port, prints the URL on stdout and opens the browser on it unless `--no-open` is set, as above (on Windows it only prints the URL). It then runs until it gets `SIGINT` (Ctrl+C) or `SIGTERM`, and exits `0`; a second `SIGINT` or `SIGTERM` during that exit ends it at once with exit code `130` or `143` respectively (see [Lifecycle](configuration.md#lifecycle)). The URL stops working when it exits. The listener, `ui.max_results` and ignored settings are as above. It starts no shared server and writes no endpoint files, and pages open on it are not tied to any MCP session.

```bash
acdc-mcp browse --content-dir ./content --server-mode session
# http://127.0.0.1:54321/ui/, opened in the browser; Ctrl+C to stop
```

A requested UI is a required UI. `browse` prints `Error: ...` and exits `1`, and a `browse` that uses a shared server never falls back to serving the UI itself, when:

- the UI cannot bind; on a shared server, other attached sessions are unaffected, and the next `browse` tries again;
- no shared server can be reached or started within the connect wait (shared server mode only);
- the index build fails; if a newly started shared server exits before it is ready, the error includes the path to its log when available;
- `--transport sse` is set;
- `--pid` names no running shared server of yours, or is combined with a flag other than `--no-open` and `--ui-max-results`.

> [!CAUTION]
> The UI started by `browse` binds loopback and rejects non-loopback `Host` authorities ([Host check](#host-check)). It is not authenticated; other users on the same machine can read the content through it while it runs.

## Authentication

`/ui` and `/api/v1/` sit behind the same authentication middleware as `/sse`. `/health` stays public and unchanged in every mode.

| `--auth-type` | Effect on the Web UI |
|---------------|----------------------|
| `none` | Open to anyone who can reach the port. |
| `basic` | Unauthenticated requests get `401` with `WWW-Authenticate: Basic realm="Restricted"`, so the browser shows its native login prompt. The page then reuses the credentials for its API calls. |
| `apikey` | A browser cannot attach the `X-API-Key` header, so direct visits get `401`. Put the server behind a reverse proxy that authenticates users and injects `X-API-Key` on requests to `/ui` and `/api/v1/`. |

There is no login page and no session; the UI relies entirely on what the browser or a proxy sends.

## Using the page

**Search page — `/ui/`.** Type a query to search: results update once typing pauses for a quarter of a second, and `Enter` searches immediately. Plain words rank results by how well they match; a double-quoted phrase, such as `"release notes"`, matches only those words together, in that order, and its last word also matches longer words that start with it, so `"release not"` finds "release notes". As you type, labels that start with the current word are suggested alongside. Suggestions are optional and never hold back the text search; pick one with the arrow keys and `Enter`, or with `Tab`, to add it as a label filter chip, and press `Backspace` in an empty box to remove the last one. While no search is active (the box is empty and no label filter is set), **Filter by label** under the search box lists up to 16 labels, the most used first, with their counts; clicking one adds it as a label filter. Each result is one chunk — a preamble, a section, or one part of a long one — with its title, path, heading path, labels, and a snippet. Clicking a result's title expands the result, and the chevron turns, to preview the chunk's rendered Markdown and the line range it covers; clicking the title again collapses it; **Open document** on every result opens the full document at that chunk's section. A result-count selector offers 5, 10, 20, 50, and 100, plus the configured default if it is not one of those.

The result count reads `Showing 20 of 143 results for …` when more chunks match than the selected limit shows, and `7 results for …` when every match is shown. A search that returns nothing suggests how to broaden it, such as removing label filters or quotes. A failed search shows `Search failed` with the time it failed and the reason, for example `Authentication required (401)` or `Access denied (403)`, and offers to try again.

**Help.** The **Help** button in the top bar of the search and document pages, or the `?` key when focus is not in a text field, opens a help panel that explains queries, label filters, results, and the keyboard shortcuts. `Esc`, the close button, or a click outside the panel closes it.

**Keyboard.** On the search page:

| Key | Action |
|-----|--------|
| `/` | Focus the search box |
| `↑` `↓` | Highlight a suggested label |
| `Enter` | Add the highlighted label, otherwise search now |
| `Tab` | Add the highlighted label or the first suggestion |
| `Backspace` | In an empty box, remove the last label filter |
| `Esc` | Close suggestions or a preview |

On every page:

| Key | Action |
|-----|--------|
| `?` | Open the help panel |
| `Esc` | Close the help panel |

Unlike the MCP `search` tool, the Web UI does not cap results per document: several chunks of the same document can appear in one result list.

The search state lives in the URL, so a search can be bookmarked or shared:

```
/ui/?q=deployment&label=guides&label=docker&limit=50
```

**Document page — `/ui/doc?uri=<document URI>`.** Renders a whole document. Headings carry ids, so `/ui/doc?uri=acdc%3A%2F%2Fguides%2Fsetup#installation` opens at that heading, and search results link straight to the section they matched. The content is exactly what the MCP `read` tool returns for the same URI, so `--cross-ref` applies here too. Each heading has a `#` anchor that copies a link to its section and confirms with `Section link copied`; where the clipboard is unavailable, the section link is in the address bar. Clicking a label on this page starts a label-only search; **Back to search** returns to the search page. A `uri` that is not in the catalog shows `Document not found`, with a link that searches for a term taken from the URI; a page without a `uri` shows `No document specified`.

**Theme.** A toggle switches between the system theme, light, and dark. The choice is stored in the browser's local storage.

## Labels

A chunk's labels are the union of its document's [path labels](authoring-resources.md#path-labels) and its frontmatter `keywords`: each whole value is trimmed and lower-cased, empty values are dropped, and duplicates are removed. A document at `guides/docker-setup.md` with `keywords: [Containers]` carries `guides`, `docker`, `setup`, and `containers`. Each keyword is one label, taken whole: `keywords: ["on call"]` gives the single label `on call`, not `on` and `call`.

- Label filters are exact, case-insensitive matches. They are not stemmed.
- Several label filters are combined with **AND**: a result must carry every selected label.
- A label filter narrows a text search without changing its scores or its order.
- Labels without a text query list every chunk carrying all selected labels, in document order (by document URI, then line), with a score of `0`.
- Label counts are numbers of chunks, not documents.

## What is rendered, and what is not

Content is rendered on the server with GitHub-flavored Markdown (tables, task lists, strikethrough, autolinks). The rules below are deliberate and hold for both the document page and result previews, except where noted.

**Raw HTML is never rendered.** Each HTML block and each inline HTML tag in Markdown is replaced by the comment `<!-- raw HTML omitted -->`, so a `<script>` or `<img onerror=…>` in a document never reaches the page as markup. Text between inline tags is ordinary Markdown text and is still shown, escaped: `Inline <script>alert(1)</script> end.` renders as `<p>Inline <!-- raw HTML omitted -->alert(1)<!-- raw HTML omitted --> end.</p>`, which displays `Inline alert(1) end.`

**Snippets are escaped plain text.** A snippet is cut from the chunk's text with Markdown syntax removed from prose (heading markers, emphasis, link destinations, table pipes). Code spans and code blocks lose only their backtick and fence delimiters; the code text keeps its syntax as written. Separators keep the structure readable: ` — ` between blocks (a heading and the paragraph after it, consecutive paragraphs, list items), ` · ` between table cells, and ` / ` between table rows; lines within a block are joined by single spaces. The only markup it contains is `<mark>` around matched terms. Raw HTML in the source stays visible as escaped text: a document that literally contains `<mark>x</mark>` shows those characters, and they are not highlighted.

**Links** are rewritten by target:

| Link target | Rendered as |
|-------------|-------------|
| `#fragment` | On the document page, an in-page link, unchanged. In a result preview (and the search API's `content_html`), a link to that section of the document: `/ui/doc?uri=<document URI>#fragment`. |
| `http://…`, `https://…`, `www.…` | A link that opens in a new tab with `rel="noopener noreferrer"`. |
| A relative path or a document URI that resolves to a document in the catalog | A link to that document's page, keeping any `#fragment`. A relative path with percent-encoded characters is still a relative path: `notes%3Av2.md` resolves to the catalog document `notes:v2.md`, not to a URI with scheme `notes`. |
| `mailto:…` and bare e-mail addresses | Plain text — valid, but not navigable from a read-only page. |
| Anything else: a missing document, an absolute path (`/…`), a path containing `?`, a path that climbs out of the content directory, or another scheme (`javascript:`, `data:`, `ftp:`, …) | The link text, marked as a broken link, with the target in its tooltip. |

**Images are never loaded.** Every Markdown image is shown as a placeholder with its alt text (or `image` when there is none) and the image path in its tooltip. This keeps the page from making requests outside the server, and the server does not serve files from the content directory, so relative image paths would not resolve anyway.

## Network and browser security

- The page, its scripts, styles, and icon are embedded in the binary. The browser loads nothing from any other origin, and the page's only requests are to `/api/v1/` on the same server, including the [viewer heartbeat](#post-apiv1viewersheartbeat) every 30 seconds. A heartbeat that fails is ignored silently. External links are followed only when clicked.
- Every page response, including scripts, styles, and the icon, carries:
  - `Content-Security-Policy: default-src 'self'; img-src 'self'; style-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`
  - `X-Content-Type-Options: nosniff`
  - `Referrer-Policy: no-referrer`
  - `Cache-Control: no-cache`, so the browser revalidates pages and assets after the server is upgraded
- The UI is read-only. Nothing in it can change content, the index, or configuration.

> [!CAUTION]
> With `--auth-type none`, the Web UI and its JSON API are readable by anyone who can reach the listener; the default `--host 0.0.0.0` binds every interface. Binding a loopback address such as `127.0.0.1` enables the [Host check](#host-check), which blocks DNS rebinding from a web page open in a local browser, but not other local users. Use `basic` or `apikey` authentication whenever the UI is enabled anywhere other than a trusted, single-user machine, and always when the listener binds a non-loopback address.

### Host check

A listener bound to a loopback address rejects every request whose `Host` header names neither `localhost` nor a loopback IP address, with or without a port, except `/health` on the SSE listener. This covers the SSE listener when `--host` is a loopback address and every UI that `browse` starts.

- Every other route on the SSE listener, including `/sse`, is checked. The UI that `browse` starts has no exemption.
- The check runs before authentication and before any route handler.
- A rejected request gets a plain-text `403 Forbidden` response, not the JSON [error shape](#http-api) of the HTTP API.

A listener bound to any other address, including the default `0.0.0.0` or `::`, does not run this check. Only `/sse` is checked there, by the MCP SDK's own DNS-rebinding guard:

- `GET /sse` and the `POST` message endpoint reject a request that arrives on a loopback address (`127.0.0.1` or `::1`) with a `Host` that names neither `localhost` nor a loopback IP address. The response is `403` with the plain-text body `Forbidden: invalid Host header "<host>"`.
- A request that arrives on a non-loopback address, such as the machine's LAN address or a Docker port mapping, is not checked.
- `/ui/`, `/api/v1/`, and `/health` are not checked.
- The guard runs after [authentication](#authentication): with `basic` or `apikey`, an unauthenticated request gets `401` first.

A reverse proxy or tunnel on the same machine that forwards to `127.0.0.1` must send a loopback `Host` (for example, `proxy_set_header Host localhost;` in nginx), or forward to the machine's non-loopback address instead; otherwise `/sse` answers `403` while the UI works. The SDK guard does not stop DNS rebinding to the machine's LAN address or to a Docker port mapping, so on a non-loopback bind, authentication (`--auth-type basic` or `apikey`) is the control that protects the server.

## Routes

| Route | Methods | Response |
|-------|---------|----------|
| `/ui` | `GET`, `HEAD` | `301` to `/ui/`, keeping the query string |
| `/ui/`, `/ui/index.html` | `GET`, `HEAD` | Search page |
| `/ui/doc`, `/ui/doc.html` | `GET`, `HEAD` | Document page. Always `200`; the page itself reports a missing or unknown `uri`. |
| `/ui/<asset>` | `GET`, `HEAD` | Embedded script, stylesheet, or icon. Unknown names return `404`; directories are never listed. |
| `/api/v1` | Any | `307` to `/api/v1/`, keeping the query string |
| `/api/v1/config` | `GET` | UI limits |
| `/api/v1/labels` | `GET` | Label suggestions with counts |
| `/api/v1/search` | `GET` | Search results |
| `/api/v1/document` | `GET` | One document |
| `/api/v1/viewers/heartbeat` | `POST` | `204`; marks the page as a live viewer |

Any other method on a `/ui` route returns `405` with `Allow: GET, HEAD`.

## HTTP API

The page is built on a small JSON API under `/api/v1/`. It is the Web UI's backend: it is served only when the UI is enabled, under the same authentication.

Every response, success or error, has `Content-Type: application/json; charset=utf-8`, `Cache-Control: no-store`, and `X-Content-Type-Options: nosniff`, except the heartbeat's bodiless `204`, which carries only `Cache-Control: no-store`, and the `401` and `403` described below the error table. Array fields are always arrays, never `null`.

**Errors** have one shape:

```json
{"error": "limit must be an integer between 1 and 100"}
```

| Status | `error` | When |
|--------|---------|------|
| `400` | `limit must be an integer between 1 and 100` | `limit` is not an integer, or is outside `1`–`100`. An empty `limit=` is the same as no `limit` and gets the default. |
| `400` | `query exceeds the 16384-byte limit` | The untrimmed `q` value on `/api/v1/search` exceeds 16 KiB |
| `400` | `uri is required` | `/api/v1/document` without a non-blank `uri` |
| `400` | `viewer_id must be 1 to 64 letters, digits, '-' or '_'` | Heartbeat body is not exactly one JSON object, or its `viewer_id` is invalid |
| `401` | None; plain text, see below | Authentication is enabled and the request does not carry valid credentials (checked before the path) |
| `404` | `not found` | Unknown path under `/api/v1/` (checked before the method) |
| `404` | `document not found` | `uri` is not a document in the catalog |
| `405` | `method not allowed` | Any method other than `GET` (`POST` for the heartbeat); the response carries `Allow: GET` (`Allow: POST`) |
| `413` | `request body too large` | Heartbeat body over 1 KiB |
| `415` | `content type must be application/json` | Heartbeat without `Content-Type: application/json` |
| `500` | `internal server error` | Any other failure. The cause is logged on the server and never returned. |

A `401` from [authentication](#authentication) and a `403` from the [Host check](#host-check) are plain text and do not use this shape. The `401` has `Content-Type: text/plain; charset=utf-8`, `X-Content-Type-Options: nosniff`, and the body `Unauthorized`; with `basic` authentication it also carries `WWW-Authenticate: Basic realm="Restricted"`. It has no `Cache-Control: no-store`.

### `GET /api/v1/config`

```json
{"default_limit": 20, "max_limit": 100}
```

`default_limit` is `--ui-max-results`; `max_limit` is the fixed upper bound for any `limit` parameter.

### `GET /api/v1/labels`

| Parameter | Description |
|-----------|-------------|
| `q` | Optional label prefix, trimmed and matched case-insensitively. Empty lists all labels. |
| `limit` | `1`–`100`. Default `10`, also when empty. |

```json
{"labels": [{"name": "reference", "count": 15}, {"name": "guides", "count": 13}]}
```

Ordered by `count` descending, then `name` ascending. `count` is the number of chunks that carry the label.

### `GET /api/v1/search`

| Parameter | Description |
|-----------|-------------|
| `q` | Text query. The decoded value must be at most 16,384 bytes before trimming. Non-blank queries are matched the same way as in the MCP `search` tool. |
| `label` | Label filter. Repeatable; values are trimmed and lower-cased, empty values are dropped, duplicates removed. All given labels must match. |
| `limit` | `1`–`100`. Default `--ui-max-results`, also when empty. |

With neither `q` nor a `label`, the response is `200` with an empty `results` array. With a query, results are ordered by score; with labels only, by document URI and line.

```json
{
  "query": "configuration",
  "labels": [],
  "limit": 2,
  "total": 5,
  "results": [
    {
      "chunk_id": "acdc://reference/configuration#configuration-reference",
      "source_uri": "acdc://reference/configuration",
      "chunk_uri": "acdc://reference/configuration#configuration-reference",
      "title": "Configuration Reference",
      "path": "reference/configuration.md",
      "heading_path": ["Configuration Reference"],
      "labels": ["reference", "configuration", "config", "environment", "flags", "transport", "authentication", "uri-scheme"],
      "start_line": 7,
      "end_line": 9,
      "score": 1.0332335050964987,
      "document_url": "/ui/doc?uri=acdc%3A%2F%2Freference%2Fconfiguration#configuration-reference",
      "snippet": "<mark>Configuration</mark> Reference — The ACDC server can be <mark>configured</mark> through CLI flags, environment variables, or a .env file.",
      "content": "# Configuration Reference\n\nThe ACDC server can be configured…",
      "content_html": "<h1>Configuration Reference</h1>\n<p>The ACDC server can be configured…</p>\n"
    },
    {
      "chunk_id": "acdc://reference/configuration#cli-flags",
      "source_uri": "acdc://reference/configuration",
      "chunk_uri": "acdc://reference/configuration#cli-flags",
      "title": "Configuration Reference",
      "path": "reference/configuration.md",
      "heading_path": ["Configuration Reference", "CLI Flags"],
      "labels": ["reference", "configuration", "config", "environment", "flags", "transport", "authentication", "uri-scheme"],
      "start_line": 11,
      "end_line": 22,
      "score": 0.6020221575542051,
      "document_url": "/ui/doc?uri=acdc%3A%2F%2Freference%2Fconfiguration#cli-flags",
      "snippet": "CLI Flags — Flag · Env Variable · Default · Description / --content-dir · ACDC_MCP_CONTENT_DIR · . · Path to the content directory / --transport · ACDC_MCP_TRANSPORT · stdio · Transport protocol:…",
      "content": "## CLI Flags\n\n| Flag | Env Variable | Default | Description |\n…",
      "content_html": "<h2>CLI Flags</h2>\n<table>\n<thead>\n…"
    }
  ]
}
```

| Field | Description |
|-------|-------------|
| `query`, `labels`, `limit` | The request as the server applied it, after trimming, normalization, and defaults |
| `total` | Number of chunks in the index that match the query and label filters, independent of `limit`; `0` when neither `q` nor a `label` is given |
| `chunk_id`, `chunk_uri` | The chunk URI, readable with the MCP `read` tool |
| `source_uri`, `title`, `path` | The document the chunk belongs to; `source_uri` is its document URI |
| `heading_path` | Headings enclosing the chunk, outermost first |
| `labels` | The chunk's labels |
| `start_line`, `end_line` | Line range of the chunk in the document |
| `score` | Relevance score; `0` for a label-only search |
| `document_url` | Document page URL, anchored at the chunk's section heading. No anchor for text that precedes the first heading. |
| `snippet` | Up to 200 characters of the chunk's plain text around its densest run of matches, HTML-escaped, with matches wrapped in `<mark>`. The window prefers runs holding more exact-phrase occurrences, and an exact phrase is always shown whole: an occurrence longer than 200 characters extends the snippet to hold it. An ordinary match longer than the window is not shown. Cuts fall between words, and `…` marks text omitted before or after. Without a text match (a label-only search), the start of the chunk's text, or the document title when the chunk has no text. |
| `content` | The chunk's Markdown |
| `content_html` | `content` rendered under the rules in [What is rendered](#what-is-rendered-and-what-is-not), without heading ids |

### `GET /api/v1/document`

| Parameter | Description |
|-----------|-------------|
| `uri` | Required. A document URI, e.g. `acdc://guides/setup`. Chunk URIs (with a `#fragment`) are not documents and return `404`. |

```json
{
  "uri": "acdc://guides/setup",
  "title": "Setup",
  "path": "guides/setup.md",
  "labels": ["guides", "setup"],
  "content": "# Setup\n\n…",
  "content_html": "<h1 id=\"setup\">Setup</h1>\n…"
}
```

`content` is what the MCP `read` tool returns for the URI. `content_html` renders it with an `id` on every heading; the `document_url` of each search result points at one of these ids.

### `POST /api/v1/viewers/heartbeat`

Sent by every page when it loads and about every 30 seconds while it stays open. The body must be JSON with `Content-Type: application/json`:

```json
{"viewer_id": "3f2b8c1e-7a4d-4f0e-9b6a-2c5d8e1f0a7b"}
```

`viewer_id` is 1 to 64 letters, digits, `-` or `_`, chosen once per page load. The body is at most 1 KiB and holds that one object, with nothing but whitespace after it. Fields other than `viewer_id` are ignored. The response is `204 No Content` with `Cache-Control: no-store`. On a shared server the heartbeat makes that page a live viewer for 2 minutes, which holds off the [linger](#acdc-mcp-browse); on the SSE server it is accepted and has no effect. Requiring a JSON content type means a page on another origin cannot send it without a CORS preflight, which the API never grants.
