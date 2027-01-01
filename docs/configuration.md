# Configuration Reference

The server can be configured using **CLI flags**, **environment variables**, or a **`.env` file**.

## Configuration Priority

When the same setting is specified in multiple places, the following priority applies (highest to lowest):

1. **CLI flags** — Explicit command-line arguments
2. **Environment variables** — Shell environment or exported vars
3. **`.env` file** — Key-value pairs in a `.env` file in the working directory
4. **Defaults** — Built-in fallback values

## General Settings

| CLI Flag | Short | Environment Variable | Description | Default |
|----------|-------|---------------------|-------------|---------|
| `--content-dir` | `-c` | `ACDC_MCP_CONTENT_DIR` | Path to content directory. May point at a repository root with no `.acdc/config.yaml` — see [Authoring Resources Guide](authoring-resources.md#zero-config-defaults-no-manifest). | current working directory |
| `--transport` | `-t` | `ACDC_MCP_TRANSPORT` | Transport type: `stdio` or `sse` | `stdio` |
| `--host` | `-H` | `ACDC_MCP_HOST` | Host for SSE server (SSE mode only). An IPv6 address may be given bare or in brackets: `::1` and `[::1]` are equivalent. An IPv6 zone such as `fe80::1%en0` goes with the address, bare or inside the brackets (`[fe80::1%en0]`). See [Host check](web-ui.md#host-check) for which requests are rejected on the default bind | `0.0.0.0` |
| `--port` | `-p` | `ACDC_MCP_PORT` | Port for SSE server (SSE mode only) | `8080` |
| `--uri-scheme` | `-s` | `ACDC_MCP_URI_SCHEME` | URI scheme of document URIs (e.g. `acdc`, `myorg`) | `acdc` |
| `--cross-ref` | — | `ACDC_MCP_CROSS_REF` | Transform relative markdown links between documents into document URIs. Links inside code blocks and code spans are left verbatim | `false` |
| `--search-max-results` | `-m` | `ACDC_MCP_SEARCH_MAX_RESULTS` | Maximum search results | `10` |
| `--search-keywords-boost` | — | `ACDC_MCP_SEARCH_KEYWORDS_BOOST` | Boost for keywords matches | `3.0` |
| `--search-heading-boost` | — | `ACDC_MCP_SEARCH_HEADING_BOOST` | Boost for heading path (`heading_path`) matches | `2.5` |
| `--search-title-boost` | — | `ACDC_MCP_SEARCH_TITLE_BOOST` | Boost for document title (`source_title`) matches | `2.0` |
| `--search-path-boost` | — | `ACDC_MCP_SEARCH_PATH_BOOST` | Boost for path label (`path_labels`) matches | `1.25` |
| `--search-content-boost` | — | `ACDC_MCP_SEARCH_CONTENT_BOOST` | Boost for content matches | `1.0` |
| `--search-result-mode` | — | `ACDC_MCP_SEARCH_RESULT_MODE` | Search output detail: `references` (search results only) or `content` (search results plus the full matched chunk body) | `references` |
| `--search-in-memory` | — | `ACDC_MCP_SEARCH_IN_MEMORY` | Hold the search index in memory instead of on disk | `true` |

### What the search boosts actually do

A boost is a relative weight within a single normalized query, not a ranking override. What
raising one buys depends on whether that field is already winning. Raising the boost of a
field that is losing narrows its gap to the others and then converges — the scores approach
each other without ever crossing, so no value makes it overtake. Raising the boost of a field
that already leads widens its score margin without changing its position, because there is no
position above first. Field length normalization compounds this: a short `heading_path` match
stays ahead of a long body match largely independently of the weights. Expect to need a change
of roughly an order of magnitude before any ranking moves, and expect some orderings not to be
reachable through boosts at all.

Setting a boost to `0` is different in kind: it removes that field from the query entirely
rather than just weighting it down. Whether that makes a document unreachable depends on
whether the same words also live in another indexed field:

- `--search-path-boost 0` genuinely removes a retrieval route. Path labels come from the file
  path and are not duplicated anywhere else, so documents matched only by their path stop
  being returned.
- `--search-heading-boost 0` demotes rather than hides. A chunk's body text begins at its own
  heading line, so heading words are also indexed as content and the document is still
  retrieved — lower down. That holds only for a section's first chunk: when a long section is
  split into multiple chunks, the later ones carry the section's `heading_path` but not its
  heading line in their content, so for those chunks `--search-heading-boost 0` does hide
  rather than demote.

Two of the five fields carry no signal on plain repository Markdown. `keywords` comes only
from YAML frontmatter, and without frontmatter a document's `source_title` is its first `#`
heading — which is already the head of every chunk's `heading_path`. So in the default
zero-config mode, `--search-heading-boost`, `--search-path-boost`, and `--search-content-boost`
are the three boosts that discriminate between documents; `--search-keywords-boost` and
`--search-title-boost` have nothing to act on until a document supplies frontmatter.

Negative, `NaN`, infinite and unparseable boost values are rejected at startup, as are values
above roughly `1.34e154`. That cap is a conservative sanity check, not a guarantee that scoring
stays sound below it: Bleve squares boost × idf, not the boost alone, so on a real corpus a
boost far below the cap can already collapse every score to zero. The cap only rejects
magnitudes no meaningful ranking could use; the boundary itself is accepted, and only values
strictly above it are rejected. Setting *all five* boosts to `0` is also rejected: the query
would carry no clauses at all, so every search would return nothing while reporting success.
Zeroing any subset of the five remains supported.

### How closely a query has to match

An unquoted query term matches an indexed term when both reduce to the same stem under the English
analyzer, in any of the five indexed fields. Plural and tense differences are therefore handled:
`configure` matches `configured` and `configuring`, and `running` matches `run`. Nothing else is
bridged: a misspelling such as `authentcation` does not find `authentication`, there is no prefix
matching outside the last word of an exact phrase (`config` does not match `configuration`), and spelling variants such as `authorisation`
and `authorization` do not match each other.

There is no typo tolerance. The server's clients are AI agents, which rarely mistype, and matching
within an edit distance dominated the cost of a query: on 2,870 chunks it made a seven-word query
about five times slower, and a long query about twenty-five times slower and heavier. It also
retrieved documents on words they do not contain. A long query is searched like any other, up
to the size limit in [How much of a query has to match](#how-much-of-a-query-has-to-match).

Exact phrases are stricter still — words between double quotes, such as `"double quotes"`.
A phrase is matched word for word, without stemming, so `"double quotes"` does
not match "double quote"; stop words are kept, so `"cats and dogs"` does not match "cats or
dogs". The last word of a phrase is the one exception to word for word: it matches any word
that starts with it, so `"environment variable"` matches both "environment variable" and
"environment variables", and a single quoted word such as `"var"` matches "variable" and
"variance". Every earlier word must match whole, so `"environment variable"` does not match
"environments variable". A last word matches at most the first 50 words of a field that start
with it, in byte order of their case-folded form; the word itself always comes first, so it
always matches when it is indexed, and a longer word past the first 50 is not matched. A query
with more than 8 phrases (repetitions included, up to 8 per identical phrase) shares 400 such
words per field among them, so each last word matches fewer, at least one: with 41 phrases,
each last word matches the first 9. Case is ignored, and every character that is not a letter or digit separates words, so
`"node.js"`, `"node js"` and `"node-js"` match each other. The words must appear in the same
order, next to each other, inside one field of one chunk. In Markdown content, a phrase never crosses a block, table cell or
table row boundary. The path labels field reads the whole source path
without its extension, so a phrase may span path segments: `"docs rate limiting"` matches
`docs/rate-limiting.md`. Phrases are scored with the same per-field boosts as other terms, and a field
whose boost is `0` is skipped for phrases too. Straight (`"`) and curly (`“` `”`) double quotes
are both recognised; apart from a query consisting only of `*`, which matches every chunk, no
other character has a special meaning in a query.

### How much of a query has to match

A document is retrieved when it matches **any one** term of the query. Ordering the rest is left to
scoring: matching more terms of the query generally ranks a document higher, though a single rare
term can still outscore several common ones. A search for `helm chart readiness` finds the Helm
section on two of its terms and the readiness section on one, and ranks them in that order.

Requiring *every* term was measured and rejected. Bleve applies that requirement within a single
field rather than across the document, and two of the three fields that discriminate between
documents without frontmatter — the heading path and the path labels — are a handful of words each.
They can almost never hold a whole query, so requiring every term silently removes those two from
the ranking and leaves the document body as the only field that can still match. Measured across
21 queries on two corpora, that changed the leading result on eight and improved none; on a small
documentation set it made ordinary multi-word queries return nothing at all.

Exact phrases are the exception: each one is required. In `look for "double quotes" and only
them`, only chunks containing "double quotes" are retrieved, and the unquoted words only rank
them. Several phrases in one query must all match. A single quoted word is a one-word phrase.
Malformed quotes are never an error: an unterminated quote is ignored and the rest of the query
is treated as unquoted words, and empty quotes are dropped. A query left with nothing to search
is treated as a blank query. The MCP `search` tool reports `query must not be empty`.
The Web UI search API returns an empty result for a blank query without label filters.

Repeating a word or a phrase in a query raises its weight, up to a point: a search builds at most
8 clauses per distinct analysed term and 8 per identical exact phrase. Occurrences are counted
after analysis, so `token`, `Tokens` and `TOKEN` are one term, and `"Token Rotation"` and
`“token rotation”` are one phrase. Repeating a word or a phrase beyond that neither changes the
results nor adds search work, and the query is never rejected for it. Every distinct term still
adds work, so a query's size is bounded instead: a raw query longer than 16,384 bytes (16 KiB) is
rejected before trimming or parsing. Queries are not truncated, since that could split a quoted
phrase. The limit applies to the MCP `search` tool, which returns an error naming it, and to the
Web UI search API, which responds with HTTP 400. It is fixed and cannot be configured. 16 KiB holds
about 2,500 English words or 5,400 Chinese or Japanese characters.

### Where the index lives

The search index is held in memory by default. It is rebuilt from the content
directory at startup and on every refresh, and it is never reopened, so
persisting it to disk buys nothing back.

Pass `--search-in-memory=false`, or set `ACDC_MCP_SEARCH_IN_MEMORY=false`, to
build it on disk instead, under a temporary directory.

The figures below were measured at 20,678 chunks — a 10,339-chunk corpus
duplicated, which doubles posting-list length but leaves the term dictionary at
its original size.

A segment is an independent sub-index that every query must search in turn, so
query latency grows with how many an index holds. An in-memory index
accumulates one per indexing batch and never merges them, which is why the
batch size is tuned to keep that count small: it settles at 21 segments and a
4.87 ms query, against 207 segments and 9.21 ms had batches been ten times
smaller.

At that size in-memory builds about 1.3× faster than on disk (1.90 s against
2.42 s) and answers queries only about 10% slower (4.87 ms against 4.41 ms).
On-disk's remaining edge is its merger, which leaves it with fewer segments
still (10 against 21); at equal segment counts the two kinds measure
indistinguishably.

These figures time the search engine answering one query, below the MCP tool
clients call. That tool retries — up to twice, with a wider candidate window —
only if the result list is still short and the candidate set was truncated;
treat these figures as a floor, not an end-to-end number.

`--search-in-memory=false` also pays off when Go heap matters more than
query speed: the on-disk index holds its data in memory-mapped segments the
operating system can reclaim under pressure, where in-memory's Go heap runs
roughly 100 MiB at that size against single-digit MiB on disk.

Size a deployment for twice the index's own memory footprint — twice that
roughly 100 MiB at the scale above, for an in-memory index. A refresh builds the
replacement index in full before releasing the previous one, so a content
change briefly holds two complete indexes at once.

## Authentication Settings

| CLI Flag | Short | Environment Variable | Description | Default |
|----------|-------|---------------------|-------------|---------|
| `--auth-type` | `-a` | `ACDC_MCP_AUTH_TYPE` | Auth type: `none`, `basic`, or `apikey` | `none` |
| `--auth-basic-username` | `-u` | `ACDC_MCP_AUTH_BASIC_USERNAME` | Basic auth username | — |
| `--auth-basic-password` | `-P` | `ACDC_MCP_AUTH_BASIC_PASSWORD` | Basic auth password | — |
| `--auth-api-keys` | `-k` | `ACDC_MCP_AUTH_API_KEYS` | Comma-separated API keys | — |

## Web UI Settings

| CLI Flag | Short | Environment Variable | Description | Default |
|----------|-------|---------------------|-------------|---------|
| `--ui-enabled` | — | `ACDC_MCP_UI_ENABLED` | Serve the read-only [Web UI](web-ui.md) at `/ui/` and its JSON API at `/api/v1/` (SSE mode only) | `false` |
| `--ui-max-results` | — | `ACDC_MCP_UI_MAX_RESULTS` | Default number of Web UI search results, `1`–`100`. Independent of `--search-max-results` | `20` |

The `.env` keys are `ui.enabled` and `ui.max_results`. The UI shares the SSE server's host, port, and authentication. Under `--transport stdio`, `--ui-enabled` is ignored and the server logs a warning instead of failing. See [Web UI](web-ui.md) for routes, the API, and authentication behaviour.

`acdc-mcp browse` takes the same settings as an MCP launch and prints the URL of a Web UI served by the [shared server](#server-mode) for their [server identity](#server-identity), starting the shared server and its UI on demand, and opens the browser on that URL; `--no-open` only prints it. A browser that cannot be opened is a warning on stderr, not a failure. An open page is a viewer that keeps the shared server alive: with no session attached, no page open and no `browse` pending, the shared server exits once its [linger](#detached-shared-server-process) runs out. That UI listens on `127.0.0.1` on an ephemeral port with no authentication; `--ui-enabled`, `--host`, `--port` and `auth.*` are ignored, and the `ui.max_results` of the `browse` that started the UI applies for the life of its shared server. Under the `session` server mode, and on Windows, `browse` instead builds the index itself, serves the UI on `127.0.0.1` on an ephemeral port, prints the URL, opens the browser unless `--no-open` is set (on Windows it only prints the URL and logs a warning that the browser was not opened), and runs until `SIGINT` or `SIGTERM`, then exits `0` (a later signal during that exit ends it at once, see [Lifecycle](#lifecycle)); it starts no shared server and writes no endpoint files, and exits `1` when the UI cannot bind or the index build fails. `browse` exits `1` under `--transport sse`. `browse --pid <PID>` instead opens the Web UI of the running shared server with that process ID and never starts one; see [By process ID](web-ui.md#by-process-id). See [`acdc-mcp browse`](web-ui.md#acdc-mcp-browse).

## Server Mode

The server mode decides whether a stdio launch joins a **shared server** or runs as a **per-session server**. On macOS and Linux a stdio launch is, by default, a **session proxy**: it relays its session to the one shared server that serves every launch with the same [server identity](#server-identity), so those sessions share one catalog and one search index. The first session proxy that finds no running shared server starts one; see [Detached shared server process](#detached-shared-server-process). `--transport sse` is not affected. On Windows there is no shared server: every stdio launch is a per-session server, nothing is discovered, no file or directory is created and no fallback warning is written.

To return to one self-contained process per launch, see [Opting out](#opting-out).

### Server Mode Settings

| CLI Flag | Environment Variable | `.env` Key | Default | Validation |
|----------|---------------------|------------|---------|------------|
| `--server-mode` | `ACDC_MCP_SERVER_MODE` | `server_mode` | `shared`; on Windows every launch behaves as `session` | `shared` or `session`; an unknown value fails |
| `--shared-server-connect-wait` | `ACDC_MCP_SHARED_SERVER_CONNECT_WAIT` | `shared_server.connect_wait` | `5s` | Go duration, greater than `0`, no maximum; a bare number is rejected |
| `--shared-server-linger` | `ACDC_MCP_SHARED_SERVER_LINGER` | `shared_server.linger` | `30s` | Go duration, at least `1s`; a bare number is rejected |

- **Server mode**: `shared` makes a stdio launch a session proxy; `session` makes it a per-session server.
- **Connect wait**: how long a session proxy keeps trying to reach a shared server, by connecting to its socket or starting one, before it gives up. It bounds only that phase. Once the socket accepts, the wait for the shared server's ready line (which a shared server still building its index sends late) and, during a [recovery](#recovery), the wait for the responses to the replayed requests have no timer: they end only when the session ends or the connection fails. The connect wait is always the launching session's own value.
- **Linger**: when a shared server with no attached session, no live viewer and no pending `browse` exits is described in [Detached shared server process](#detached-shared-server-process), and which session's value applies in [The linger depends on launch order](#the-linger-depends-on-launch-order). There is no value that disables the linger or makes it unlimited.
- Durations are Go duration strings such as `500ms`, `5s` or `1m`. A bare number such as `30` fails with an error naming the expected format.
- None of the three has a short flag.
- All three are validated on every launch, including `--transport sse`, `--server-mode session` and Windows, where they have no effect. `--server-mode shared` with `--transport sse` is accepted and ignored.

### How Sessions Share a Shared Server

#### Server identity

Two launches share a shared server only when their server identities are equal. The identity is derived from:

- the binary version: a different binary version never joins a running shared server, it gets its own;
- the content fixed at startup, the manifest (`.acdc/config.yaml`) and the prompts, which every launch reads before it looks for a shared server; what an edit to them does is described in [Manifest and prompt edits](#manifest-and-prompt-edits);
- the content directory, resolved to an absolute path with symbolic links followed;
- every other setting, including one added in a later release, except the settings that never distinguish shared servers: `transport`, `host`, `port`, all [authentication settings](#authentication-settings) (`auth.*`), all [Web UI settings](#web-ui-settings) (`ui.*`) and the three [server mode settings](#server-mode-settings). Launches that differ only in these settings share a shared server.

The operating system user is not part of the identity; users are kept apart by the per-user endpoint directory.

#### Files and directories

The [socket and lock file](#socket-and-lock-file) are in the endpoint directory and the [log file](#log-directory) is in the log directory:

| | Linux | macOS | Windows |
|---|---|---|---|
| Endpoint directory | `$XDG_RUNTIME_DIR/acdc-mcp/`; if `XDG_RUNTIME_DIR` is unset, `$TMPDIR/acdc-mcp-<uid>/` (`/tmp/acdc-mcp-<uid>/` when `TMPDIR` is unset) | `~/Library/Caches/acdc-mcp/` | none |
| Socket path limit | 107 bytes | 103 bytes | — |
| Log directory | `$XDG_STATE_HOME/acdc-mcp/`, default `~/.local/state/acdc-mcp/` | `~/Library/Logs/acdc-mcp/` | none |

- The endpoint directory must be owned by the current user with mode `0700`. That mode is the socket's only protection: a shared server never applies the authentication settings.
- The log directory is created with mode `0700` and the log file with mode `0600`. A shared server appends to its log, and a shared server started again for the same identity continues the same file. If the directory or file cannot be created or opened, or the log directory is the endpoint directory, the shared server keeps serving without a log.
- Log entries caused by a session carry `session=<id>`. Nothing from the shared server log is copied to a session proxy's stderr.

#### Lifecycle

A shared server exits on its own as described in [Detached shared server process](#detached-shared-server-process). A shared server ended by SIGTERM or SIGINT removes its socket and exits at once, and its session proxies treat that as a crash. A session proxy exits on stdin end of file and exits with status `0` on SIGINT or SIGTERM, well inside 500 ms and without waiting on the shared server; it issues the kill of a shared server it started that has not yet been granted before it exits. A host that closes stdin before attach ends the proxy successfully without requiring it to load or validate content. Keep stdin open for startup failures to be reported. `browse` in shared mode ends on the first SIGINT or SIGTERM by that same signal, after issuing the kill of such a shared server, waiting at most 500 ms for that; a second signal ends it at once. Started with SIGINT ignored it exits `130` instead, and as PID 1 it exits `130` or `143`. A SIGTERM ignore inherited from the parent process is not visible to it, so SIGTERM still ends it by that signal.

An SSE server (`--transport sse`) is neither; it shuts down gracefully on the first SIGINT or SIGTERM. It logs `Shutting down SSE server`, stops accepting connections, ends open `/sse` streams, waits up to 5 seconds for in-flight requests and then closes the connections that remain, removes its on-disk index under `search.in_memory=false`, logs `SSE server stopped`, and exits `0`. A first SIGINT is handled even when the process was started with SIGINT ignored, and a first SIGTERM is handled when the process is PID 1 in a container, so `docker stop` and Kubernetes end an SSE container promptly instead of waiting out their grace period and killing it.

A connection that has not started a request when shutdown begins gets a short window, under a second. Its first request is served only if the server has read the request's complete headers and the request has reached its handler within that window. Otherwise the connection is closed, even if it has already sent part of a request.

A SIGINT or SIGTERM received while the index is still being built at startup lets the build finish; the server then exits `0` without serving, after removing its on-disk index under `search.in_memory=false`. A signal that arrives just as the build finishes may instead let the server start and then shut down gracefully as above. If the build itself fails, the process exits with that error. Closing the remaining connections after the 5-second grace does not stop a request handler that ignores cancellation; such a handler can still be running while the index is removed.

The SSE server, `browse` under the `session` server mode or on Windows, and the shared server handle signals the same way. The first SIGINT or SIGTERM starts the shutdown or exit described for that process. A later SIGINT or SIGTERM received while it is under way ends the process at once with exit code `130` for SIGINT or `143` for SIGTERM, including during the SSE server's startup index build. Such an exit skips cleanup, so under `search.in_memory=false` the on-disk `acdc_search_*` index directory may remain. This holds when the process was started with SIGINT ignored and when it is PID 1 in a container.

#### Session proxy stderr

All startup settings dumps, including the shared server log, show `content_dir` as an absolute path with symbolic links resolved, matching the path shown by [`acdc-mcp list`](#listing-shared-servers) when the server reports its status. An empty or unresolvable value is shown as configured.

A session proxy writes the full settings dump of its own launch, as a per-session server does, and then:

| Line | When |
|------|------|
| `Attached to the shared server` (Info, with `session` and `log`) | on every attach, first connect and each recovery; `Attached to the shared server, which has no log file` (Warn) when the shared server has no log |
| `Shared server unavailable, continuing as a per-session server` (Warn, with `cause`) | see [Falling back to a per-session server](#falling-back-to-a-per-session-server) |
| `Shared server connection lost, recovering` (Warn) | a crash is detected |
| `Recovered the shared server connection` (Info) | a recovery completed |
| `Replayed initialize result differs from the one the host saw` (Warn) | after a recovery, the new shared server reports different capabilities, instructions or server information; the session continues with what the host first saw |

The wording of these lines is not part of the public contract.

#### Recovery

A connection lost after the session is attached is a crash. The session proxy computes the server identity again, joins or starts a shared server for the content as it is then, and resumes the session there:

- every ordinary request that was waiting for a response is answered with the JSON-RPC error `{"code":-32000,"message":"shared server connection lost before a response was received"}` and is not sent again; the code and message are public contract. Open `subscriptions/listen` requests are the exception: they get no error and are kept, to be re-issued as described below. A request the host cancelled with `notifications/cancelled` before the crash gets no error and is not re-issued, as the MCP specification has a cancelled request get no response;
- messages the host sends during the outage are held, in order and without a limit, and sent once recovery completes;
- for a host that opened the session with `initialize`, the handshake and the last `logging/setLevel` are replayed; the kept `subscriptions/listen` requests are re-issued with the same id;
- the session proxy then sends `notifications/resources/list_changed` and `notifications/prompts/list_changed`, whether or not anything changed: after an `initialize` handshake, each one whose `listChanged` capability the host saw advertised; otherwise, on each re-opened listen stream, those it subscribed to. The server's `initialize` result advertises `resources.listChanged` and `prompts.listChanged` as `true` when the content has at least one document or prompt respectively, and omits that capability otherwise; it advertises `tools` without `listChanged` (`"tools":{}`, that is, `false`), as the tool list is fixed for the server's lifetime by the binary and the startup manifest, and gets no announcement;
- because the identity is computed again, a recovered session moves to the current manifest and prompts; see [Content fixed at startup](#also-on-a-per-session-server).

There is no limit on successive recoveries. A connection lost while the session proxy writes the change announcements to the host is a new crash and starts another recovery. While the session proxy is reaching a shared server or replaying, stdin end of file ends it normally.

#### Failed recovery

A recovery fails when no shared server can be reached or started within the connect wait (or for any other reason that makes a first launch [fall back to a per-session server](#falling-back-to-a-per-session-server)), when the connection is lost again before the replay and the re-opened streams complete, or when the new shared server answers the replayed `initialize` with an error or with a different `protocolVersion` (both with the cause `protocol_version`). The session proxy then answers every held request with the `-32000` error, in the order received; an open listen stream gets no error, while a held listen request does. This answering has no time limit of its own, and stdin end of file does not cut it short: only a signal ending the session does. The session proxy writes no line of its own; the one error line on stderr is the command's `Error: failed to recover the shared server connection (<cause>): ...`, and the exit code is `1`. A session proxy never becomes a per-session server mid-session.

### Listing Shared Servers

`acdc-mcp list` shows the shared servers you are running and the clients on them. A **client** is one [attached session](../GLOSSARY.md): the session, the session proxy that carries it and the MCP host that launched that proxy.

```bash
acdc-mcp list [--servers] [--clients] [--settings] [--format table|json] [--no-trunc]
```

It reads the sockets in the per-user endpoint directory ([Files and directories](#files-and-directories)) and asks each one for its status. It loads no settings, reads no content directory, and changes nothing: it creates no file or directory, never opens a lock file, and deletes nothing, including sockets nobody answers. Asking a shared server for its status does not attach a session and does not hold off its linger, so listing never keeps a server alive, and a server that is still building its index answers at once.

**What is listed.** Only shared servers of the current user, found in the endpoint directory this command resolves (on Linux that depends on `XDG_RUNTIME_DIR`, so a launch made with a different value is not found). Per-session servers (`--server-mode session`, every launch on Windows, and launches that fell back) and SSE servers register nowhere and are not listed. On Windows, `list` fails with `shared server is not supported on windows`.

**Sections.** `--servers`, `--clients` and `--settings` each select a section. With none of them, servers and clients are listed; with any of them, exactly the selected ones. A fourth section, unavailable, names each server from which a selected clients or settings section could not be obtained, so an empty clients section means no client only when the server is not listed there. JSON and the full table always include it. The compact table leaves out its `stale` entries, which it only counts (a stale socket has no server behind it, so no client), and omits the section when nothing is left.

| Flag | Effect |
|------|--------|
| `--servers` | List the shared servers |
| `--clients` | List the clients (attached sessions) |
| `--settings` | List the settings each shared server runs with |
| `--format` | `table` (default, also when piped) or `json` |
| `--no-trunc` | Print the full table on a terminal, as a piped table always is, instead of the compact one |

The selection decides the result; the format only decides how that result is written. The full table and the JSON contain the same records, with the same fields, in the same order; the compact table a terminal gets leaves out some fields and the stale sockets (see **Table** below).

**Server states.**

| State | Meaning |
|-------|---------|
| `ready` | The shared server answered and serves sessions |
| `building` | The shared server answered and is still building its catalog and index |
| `no-status` | Something accepted the connection but gave no status in time: a shared server started by a version that predates `list`, or a process that is not responding. Its PID is known, and its start time and content directory are read from its process where possible; its version, settings and clients are not |
| `stale` | A socket file nobody listens on, left by a shared server that did not exit cleanly ([Logging, files and credentials](#logging-files-and-credentials)) |
| `unreachable` | The socket could not be dialed for another reason |

Newer versions may report other states.

**Fields.**

| Section | Table columns | JSON fields |
|---------|---------------|-------------|
| servers | `PID`, `STATE`, `CLIENTS`, `STARTED`, `VERSION`, `WEB UI`, `LIVE VIEWERS`, `LOG PATH`, `ID`, `CONTENT DIR` (full table) | `server_id`, `pid`, `state`, `version`, `started_at`, `client_count`, `viewers_live`, `ui_url`, `log_path`, `content_dir` |
| clients | `SESSION`, `PROXY PID`, `MCP HOST`, `ATTACHED`, `SERVER PID`, `ID` | `server_id`, `server_pid`, `session_id`, `proxy_pid`, `host_name`, `host_version`, `attached_at` |
| settings | `PID`, `ID`, `KEY`, `VALUE`, one row per setting | `server_id`, `pid`, `values` (an object keyed by setting) |
| unavailable | `PID`, `ID`, `SECTION`, `REASON` | `server_id`, `pid`, `section`, `reason` |

- `pid` and `server_pid` are the process ID of the shared server, the value [`browse --pid`](web-ui.md#by-process-id) takes. It is read from the socket by the operating system, not reported by the server, so it is also known for a `no-status` server. A `stale` or `unreachable` server has none.
- `server_id` is the [server identity](#server-identity), which also names the server's socket, lock and log files.
- `session_id` is the session ID in the shared server's log and in the [session proxy's stderr](#session-proxy-stderr). `proxy_pid` is the process ID of the session proxy. `host_name` and `host_version` are what the MCP host said about itself when it initialized the session, and are unknown before that. One client is one session, not one distinct MCP host: a host that opens two sessions is two clients.
- `ui_url` is set while the server's Web UI runs. `viewers_live` tells whether a [viewer](web-ui.md#acdc-mcp-browse) is holding off the linger.
- `started_at` and `content_dir` come from the server's status when it gave a valid one, and are unknown when that status leaves them out. A reported `content_dir` is the resolved absolute path, as the server identity uses it.
- When a live server gives no valid status, which `list` shows as `no-status`, `started_at` and `content_dir` are read from the operating system for the process behind its PID instead. `started_at` is that process's start time, on macOS and Linux. `content_dir` is the value of the last `--content-dir` argument the process was started with, as it was given and only when it is an absolute path, not resolved; a relative value, or a content directory set through `ACDC_MCP_CONTENT_DIR` or a configuration file, stays unknown. Either is unknown when the operating system does not tell.
- A `stale` or `unreachable` server has neither.
- `reason` is `no_status`, `stale` or `unreachable` for a server in that state, and `not_reported` for a server that answered without that section.

**Settings reported.** `content_dir`, `uri_scheme`, `cross_ref`, every `search.*` setting and `shared_server.linger`, with the values that server runs with, plus `ui.max_results` while its Web UI runs. Authentication settings are never sent by a shared server or printed, and `transport`, `host`, `port`, `ui.enabled`, `server_mode` and `shared_server.connect_wait` are not reported because a shared server does not act on them.

**Order.** Servers are ordered by content directory, then by identity, with servers whose content directory is unknown last. Clients follow the order of their servers, then attach time, then session ID. Settings and unavailable entries follow the order of their servers.

**Table.** Each section is a title line, a header row and one row per record, with an empty line between sections; an empty servers, clients or settings section still prints its title and header. An unknown value is `-`. Non-printable characters in values are escaped. The table has no colour. It has two forms.

When stdout is not a terminal, or with `--no-trunc`, the table is in full: every server is a row, `stale` ones included, with every column of the fields table above; unavailable is always printed; identities and paths are complete and times are UTC RFC 3339 timestamps.

When stdout is a terminal, the table is compact:

- `ID` is the first 12 characters of the identity (more when two listed identities share them), `STARTED` and `ATTACHED` are ages such as `3m ago`, and the home directory is written `~`.
- Servers are grouped by content directory. Each run of consecutive servers with the same content directory follows one heading line that names it, `(content dir unknown)` when it is unknown; the header and server rows are indented by two spaces. A heading wider than the terminal is shortened in the middle, marked with `…`, keeping its first named directory and as many of its last directories as fit; its last directory is never cut. Rows are never cut.
- The servers section has the columns `PID`, `STATE`, `CLIENTS`, `STARTED`, `VERSION`, `WEB UI` and `ID`. `WEB UI` is `live` while the Web UI runs and a viewer holds off the linger, `yes` while it runs otherwise, and `-` when it does not run. `LIVE VIEWERS`, `LOG PATH` and `CONTENT DIR` are not columns; the log path and live viewers are shown only in the full table and in JSON.
- A web UI section follows the servers section with the `PID`, `ID` and whole `URL` of each server whose Web UI runs, and is omitted when none does.
- `stale` sockets are not shown, neither as servers nor as unavailable entries. The table ends with one line that counts them, such as `1 stale socket is not shown; --no-trunc lists it.`
- The unavailable section is omitted when it has no entry.

```text
SERVERS
  PID    STATE  CLIENTS  STARTED  VERSION  WEB UI  ID
~/code/content
  82843  ready  1        2m ago   v0.11.0  live    5ce1e19aa479

WEB UI
PID    ID            URL
82843  5ce1e19aa479  http://127.0.0.1:53817/

CLIENTS
SESSION   PROXY PID  MCP HOST         ATTACHED  SERVER PID  ID
987bf31c  82840      claude-code 2.1  2m ago    82843       5ce1e19aa479
```

**JSON.** One object with the keys `servers`, `clients`, `settings` and `unavailable`, in that order. The key of a section that is not selected is absent; a selected section with no record is `[]`; `unavailable` is always present. An unknown value is `null`, identities are complete and times are UTC RFC 3339 timestamps. Setting values keep their types; durations are strings such as `30s`. Later versions may add fields, sections, states and reasons, and will not rename or remove the ones listed here.

```json
{
  "servers": [
    {
      "server_id": "5ce1e19aa4791575fb2e6082eb92f873",
      "pid": 82843,
      "state": "ready",
      "version": "v0.11.0",
      "started_at": "2026-12-12T08:41:12Z",
      "client_count": 1,
      "viewers_live": false,
      "ui_url": null,
      "log_path": "/Users/me/Library/Logs/acdc-mcp/5ce1e19aa4791575fb2e6082eb92f873.log",
      "content_dir": "/Users/me/code/content"
    }
  ],
  "clients": [
    {
      "server_id": "5ce1e19aa4791575fb2e6082eb92f873",
      "server_pid": 82843,
      "session_id": "987bf31c",
      "proxy_pid": 82840,
      "host_name": "claude-code",
      "host_version": "2.1",
      "attached_at": "2026-12-12T08:41:12Z"
    }
  ],
  "unavailable": []
}
```

**Exit status.** `0` whenever the scan completed, whatever it found: no endpoint directory, no server, and `stale`, `no-status` or `unreachable` servers are all results, not failures. `1` with `Error: ...` on stderr for an unknown `--format`, an endpoint directory that cannot be resolved, is not owned by you or does not have mode `0700`, a platform without shared servers, or a failed write. Stdout carries only the result.

**Shared servers started by an older version.** A shared server started by a version without `list` does not know the status request. It is listed as `no-status`, with its PID and, where its process tells, its start time and content directory. Each `list` adds one `Refused shared server connection without a valid hello line` warning to its log; so does each `browse --pid` to the log of every such server it checks. Those servers serve their sessions unaffected. Once they have exited and been restarted by the current version, the warnings stop.

### Disclosures

#### Detached shared server process

A shared server is a detached process that outlives the host session by the linger: it exits once it has had no attached session and no live viewer for the linger, counted from its startup and then from when the last session detached, the last viewer stopped being live or the last `browse` was answered, whichever is later. A viewer is a [Web UI](web-ui.md#acdc-mcp-browse) page open on the shared server: the page sends a heartbeat about every 30 seconds and counts as live for 2 minutes after its last one, so a closed page holds off the linger for up to 2 minutes more. It runs in its own session, outside the host's process group, and is started from the same binary with the hidden `--shared-server-identity` flag; that flag is internal and unsupported, with no compatibility promise, and must not be passed by hand. It is also started with the hidden `--shared-server-handoff` flag and a socket on file descriptor 3, through which its starter grants it the right to become the shared server; that flag is equally internal and unsupported, with no compatibility promise. A binary at the same path that is too old to know the flag exits at once, so that launch continues as a per-session server, a recovery fails, or `browse` fails; it is never started without the flag. Environments that can end it earlier are listed under [Process lifetime](#process-lifetime).

#### Socket and lock file

Each shared server has a socket `<id>.sock` and a lock file `<id>.lock`, where `<id>` is the server identity, in the per-user endpoint directory: a runtime directory on Linux, a cache directory on macOS (locations in [Files and directories](#files-and-directories)). The socket is removed when the shared server exits, including on a first SIGTERM or SIGINT; the lock file stays. A shared server that is killed with SIGKILL, crashes, or is ended at once by a second signal may leave its socket behind (see [Logging, files and credentials](#logging-files-and-credentials)).

#### Log directory

Each shared server logs to `<id>.log` in the log directory at the platform locations in [Files and directories](#files-and-directories). Log size and retention are fixed and not configurable, and nothing rotates while a shared server runs. At each shared server startup a `<id>.log` larger than 10 MiB (10,485,760 bytes) is renamed to `<id>.log.1`, replacing any previous one, and `*.log` and `*.log.1` files in the log directory not modified for 7 days are deleted.

#### The linger depends on launch order

> [!IMPORTANT]
> A running shared server keeps, for its whole lifetime, the linger of the session proxy that started it. A later session with a different `--shared-server-linger` joins that shared server and its own value is ignored. No other setting behaves this way.

#### Falling back to a per-session server

The launch never fails because of the server mode. If, before its session is attached, the session proxy cannot compute the server identity, cannot create or verify the endpoint directory, finds the socket path over the limit, cannot start a shared server, sees a shared server it started exit with an error before it is ready, runs out the connect wait, or loses the connection before the shared server is ready twice in a row, it writes the `Shared server unavailable, continuing as a per-session server` warning on stderr and serves the session itself as a per-session server. Nothing the host sent is lost or reordered. While the host keeps stdin open, content that fails to load, such as the superseded `mcp-*` layout, an invalid manifest or an index selection that matches no files, makes the shared server exit with an error and remove its socket, so the launch falls back at once instead of waiting out the connect wait, and fails with the same error a per-session launch reports. It starts no other shared server meanwhile, unless a connection to it was dropped first and the 2-second hold after its grant ends before its exit is seen, which can happen even for a build that fails at once but is reaped late; then the retry can start one more.

#### Content refresh

Documents refresh exactly as before: a shared server re-checks the content on `search`, `read` and resource reads, at most once every 2 seconds; when the content changed it builds a replacement catalog and index off to the side, without blocking other sessions, and swaps them in together; when the resource set changed it sends `notifications/resources/list_changed`. The call that triggers a refresh waits for it and reflects the edit; other calls made during the rebuild, from any session, are answered from the previously published catalog and index until the new content is published. Only the short publication step that swaps in the replacement briefly excludes searches.

#### Manifest and prompt edits

An edit to the manifest or a prompt takes effect for sessions launched after it, which get a new shared server; a second shared server may run alongside the first until the sessions attached to the first close. What a running session keeps is described in [Content fixed at startup](#also-on-a-per-session-server).

#### Effects across sessions

An attached session may receive `notifications/resources/list_changed` caused by another session's request, and a rebuild triggered by one session is built without blocking `search` for the others: they are answered from the previously published content until the new content is published, and only the short publication step briefly excludes searches.

#### Opting out

The one-line opt-out is `--server-mode session` (or `ACDC_MCP_SERVER_MODE=session`): every stdio launch then runs as a self-contained per-session server, as before.

#### Release

Server mode is introduced in the minor release `v0.9.0`. The version is resolved from pull request labels, and no pull request carries a major or breaking label. No existing flag, variable, config key, tool or protocol behaviour is removed or renamed. The default stdio behaviour on macOS and Linux changes to shared mode, so the commit that enables it carries a `BREAKING CHANGE:` footer. To keep the previous behaviour, see [Opting out](#opting-out).

### Known Limitations

Every limitation below comes from sharing or proxying and is avoided by [opting out](#opting-out), except those under [Also on a per-session server](#also-on-a-per-session-server), which hold in both modes and say what to do instead, and the contributor notes under [Test coverage (contributors)](#test-coverage-contributors).

#### Process lifetime

- Environments can end a detached shared server regardless of the detach: stopping a systemd unit or scope (`KillMode=control-group`; the new session does not leave the cgroup), logging out with logind `KillUserProcesses=yes`, and a container whose PID 1 exits. Without an init (`docker run --init`), an orphaned shared server lingers as a zombie. Sandboxed hosts are unverified.
- Hosts that end a whole parent-PID tree (VS Code does so after 10 seconds) also end the shared server if the session proxy is still alive at that point; the session proxy's prompt exit on stdin end of file and on signals is what avoids it. Claude Desktop and Cursor termination behaviour is unverified.
- A session proxy or `browse` starts a shared server without waiting for it to serve, and reaps every shared server it started that exits while it is still running, unless that reap fails. It has at most one shared server that it has not yet granted the right to serve. If that one has not claimed the grant within 2 seconds (doubling after each such expiry, and never past the connect wait), the session proxy or `browse` sends it a kill and keeps it in its single slot until it has been reaped; only then can another be started. A kill that fails, or a reap that fails or is delayed, keeps the slot held, so no other is started; if the slot is still held when the connect wait ends, the connect wait runs out. A shared server that exits on its own and is reaped before then frees the slot. With a connect wait under 2 seconds, a stuck first start is not retried. Once granted, a shared server it started holds off the next start for 2 seconds unless it exits sooner, as it is about to listen and another would only lose the lock to it; a granted one that exits with an error ends the search for a shared server, as described in [Falling back to a per-session server](#falling-back-to-a-per-session-server).
- A session proxy or `browse` that is killed with SIGKILL, or that exits while starting a shared server (including a `browse` that a signal forces to exit before the start returned), can leave one started process behind that never became the shared server, if that process was stuck before it could ask for the grant. A start that never completes stops that session proxy from starting another.
- **Docker.** The image's default transport is stdio, so `docker run -i` is a session proxy that starts a detached shared server inside the container (endpoint directory `/tmp/acdc-mcp-0/`, log directory `/root/.local/state/acdc-mcp/`). The shared server ends with the container, so it serves more than one session only through `docker exec` into that container. The session proxy is PID 1 and reaps the shared servers it starts, but not other processes orphaned in the container. [Opting out](#opting-out) with `-e ACDC_MCP_SERVER_MODE=session` restores one process per container.
- A hung but alive shared server is not detected.
- A session that connects while a shared server is shutting down can lose that one attempt: the shared server stops accepting first, then ends its sessions, and writes no ready line while stopping. A session admitted an instant before shutdown began is attached and then sees its connection end, which is a crash and is recovered; a connection that arrives while the shared server is stopping is dropped before the session is attached, and the session proxy's single retry applies.
- A peer that disconnects while the index is being built, or while the shared server re-checks the content for a new session, stays counted as an attached session until the next I/O on its connection, which delays the linger. A request handler or content re-check that does not stop on cancellation delays a signalled exit.

#### Identity and content edits

- Two spellings of one content directory on a case-insensitive filesystem get two shared servers.
- A whitespace-only edit to the manifest or a prompt file yields a separate shared server.
- An edit that lands between a session proxy computing the server identity and the shared server reading the content fails the shared server that launch started, so that one launch continues as a per-session server.

#### Relay and recovery

- An invalid (non-JSON) host line ends the launch of a per-session server. In shared mode the shared server ends that session instead, recording the decode error in its log, and the session proxy treats it as a lost connection: it writes the crash warning and recovers onto a shared server with a new session identifier. The invalid line is not sent again. With go-sdk v1.8.0 neither mode answers a malformed line with a parse-error response.
- When host stdin ends inside an incomplete line, the session proxy exits normally (code `0`), whereas a per-session server fails with `Error: unexpected EOF` (code `1`).
- If the shared server stops reading a session's connection, the session proxy stops reading host stdin, so a host that closes stdin in that state is not noticed until the write completes; SIGINT or SIGTERM ends the session proxy at once. At stdin end of file, lines already read are still delivered, with a short bound on a blocked write.
- The server issues no requests to the host today. If server-initiated requests are added, a host response to a request issued by a lost shared server would be forwarded to its successor; that must be revisited then.
- Re-opening `subscriptions/listen` streams after a recovery relies on go-sdk accepting a replayed listen request with the same id; a permanent test guards that behaviour across go-sdk upgrades.
- How real hosts react to unsolicited `list_changed` notifications and to latency during an outage is unverified, and no automated test covers it.

#### Logging, files and credentials

- A long-lived shared server can exceed 10 MiB of log before its next startup.
- A live shared server that wrote nothing for 7 days can have its still-open log file deleted by the startup of a shared server with another identity.
- A lost lock and lock I/O errors are not logged; the session proxy sees only a failed attempt to reach a shared server.
- An existing log directory is used with whatever mode it has, a FIFO at `<id>.log` blocks the log open while the shared server holds its lock, and symbolic links among the log directory's ancestors are followed. Likewise for the endpoint directory, the replacement of an ancestor directory and setuid, setgid and sticky bits are not checked.
- Under `search.in_memory=false`, a shared server that crashes or is ended by SIGTERM or SIGINT leaves its `acdc_search_*` directory in the system temp directory, one per occurrence; nothing cleans these up, and they are left to the operating system's temp cleaner.
- A shared server that is killed with SIGKILL, crashes, or is ended at once by a second SIGTERM or SIGINT may leave its `<id>.sock` in the endpoint directory. It is harmless: the next shared server with that identity replaces it, and a socket whose identity does not recur is dialed only by [`acdc-mcp list`](#listing-shared-servers) and `browse --pid`, which report it as `stale` or pass over it. Nothing removes it. Such a socket may be deleted while no `acdc-mcp` process runs.
- Credentials passed through the environment (for example `ACDC_MCP_AUTH_*`) remain in the shared server's environment until it exits, including the linger.

#### Web UI from `browse`

- The UI that [`acdc-mcp browse`](web-ui.md#acdc-mcp-browse) starts binds loopback and rejects non-loopback `Host` authorities. It is not authenticated; other local users can read the content through it while its shared server, or a foreground `browse`, runs.

#### Also on a per-session server

- `resources/list` triggers no refresh check, so its listing can lag until another call (`search`, `read`, a resource read) triggers a refresh; this is unchanged behaviour on every server. Those calls check the content at most once every 2 seconds: after that interval has elapsed since the previous check, one of them triggers a refresh, and a `resources/list` made after the refresh completes reflects the refreshed catalog. A failed refresh keeps the previous catalog, and a later call retries. On a shared server, attaching a session also checks the content, without waiting for the interval, so the session's first `resources/list` reflects the content at its attach unless that refresh fails.
- Content fixed at startup is never reloaded in place: a running session keeps the `instructions`, server name, tool descriptions, index include and exclude rules and prompts it started with; only a [recovery](#recovery) moves it to the current manifest and prompts. To pick up an edit to these, start a new session.

#### Test coverage (contributors)

- Code run in a subprocess contributes no coverage. The in-process tests do not prove that the operating system releases the lock when a process dies; one binary-tier test does.

## Tool Descriptions

By default the server registers two tools, `search` and `read`. When the manifest [enables the ontology](authoring-resources.md#ontology-block), it registers five: `get_entity_subgraph`, `get_blast_radius` and `check_boundary` as well, and `search` gains `graph_depth`. With the ontology enabled, the ontology tools are registered even when no document declares an [ontology entity](authoring-resources.md#ontology-frontmatter), because the tool list is fixed for the life of the process while a content refresh can add entities; until one exists `get_entity_subgraph` and `get_blast_radius` answer `No ontology entities are indexed.`, and `check_boundary` returns that text as a tool error with no verdict.

The switch is part of the manifest, so toggling it follows [Manifest and prompt edits](#manifest-and-prompt-edits): sessions launched after the edit get a new shared server with the new tool list, and running sessions keep theirs.

Each tool has a built-in description. The `tools` block of the manifest replaces the description of any tool by name; tools it does not name keep their defaults. Only the description changes: the argument names and their ranges (`depth` 1–2, `max_depth` 1–5, `graph_depth` 0–2) are fixed. An override for an ontology tool is ignored while the ontology is disabled.

```yaml
# .acdc/config.yaml (excerpt; the server block is still required)
tools:
  - name: get_entity_subgraph
    description: >-
      Show a service, contract, invariant or ADR of this monorepo and what it
      is related to. Pass the service alias, for example "checkout".
  - name: get_blast_radius
    description: >-
      List the services and contracts that may break when the given one
      changes. Run it before changing a public contract.
```

See [`tools` block](authoring-resources.md#tools-block) for the required fields and validation.

## Examples

**CLI flags (stdio mode - default):**
```bash
./bin/acdc-mcp -c /path/to/content
```

**CLI flags (SSE mode):**
```bash
./bin/acdc-mcp -t sse --port 9000
```

**CLI flags (SSE with basic auth):**
```bash
./bin/acdc-mcp -t sse --port 9000 --auth-type basic -u admin -P secret
```

**CLI flags (SSE with the Web UI):**
```bash
./bin/acdc-mcp -t sse --ui-enabled --ui-max-results 50
```

**CLI flags (custom URI scheme):**
```bash
./bin/acdc-mcp -c /path/to/content --uri-scheme myorg
```

This produces document URIs like `myorg://guides/getting-started` instead of the default `acdc://guides/getting-started`.

**CLI flags (content result mode):**
```bash
./bin/acdc-mcp -c /path/to/content --search-result-mode content
```

By default (`references`), the `search` tool returns search results — title, chunk URI, heading path, and a snippet — so agents follow up with a `read` call for the full chunk. Setting `--search-result-mode content` (or `ACDC_MCP_SEARCH_RESULT_MODE=content`) additionally inlines the full matched chunk body in the search response itself. See the [Authoring Resources Guide](authoring-resources.md#selection-index) for how content is split into chunks.

**CLI flags (per-session server under stdio, see [Opting out](#opting-out)):**
```bash
./bin/acdc-mcp -c /path/to/content --server-mode session
```

**Environment variables:**
```bash
ACDC_MCP_TRANSPORT=sse ACDC_MCP_CONTENT_DIR=/data ./bin/acdc-mcp
```

**Using a `.env` file:**
```env
transport=sse
port=9000
auth.type=basic
auth.basic.username=admin
auth.basic.password=secret
```

## Configuration Validation

The server validates configuration at startup and will fail with a clear error if:

- `--uri-scheme` is empty or doesn't match RFC 3986 (must start with a letter, then letters/digits/`+`/`-`/`.`)
- `--search-result-mode` is set to anything other than `references` or `content`
- every search boost is `0`, which would leave the query with no clauses and silently return no results
- a search boost exceeds `1.34e154`, a conservative sanity cap beyond which no meaningful ranking
  could use the value (smaller boosts can still degenerate scoring — see above)
- `--auth-type=basic` is set without username/password
- `--auth-type=apikey` is set without API keys
- `--auth-type=none` is set with auth credentials (conflicting intent)
- `--auth-type=basic` is combined with `--auth-api-keys` (mutually exclusive)
- `--ui-enabled` is set and `--ui-max-results` is outside `1`–`100`. While the UI is disabled, `--ui-max-results` is not validated, except by `acdc-mcp browse`, which validates it on every call
- `--server-mode`, `--shared-server-connect-wait` or `--shared-server-linger` is outside the values in [Server Mode Settings](#server-mode-settings); these are checked on every launch

API keys must be provided via the `X-API-Key` header in HTTP requests.

> [!CAUTION]
> **Security Best Practices:**
> - Never commit credentials to version control. Ensure `.env` files are in `.gitignore`.
> - Use a secrets manager (e.g., HashiCorp Vault, AWS Secrets Manager) in production.
> - For containerized deployments, use Kubernetes Secrets or Docker secrets.
> - Rotate credentials regularly and use strong, unique passwords/keys.
