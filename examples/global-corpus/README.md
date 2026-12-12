# Global Corpus

One directory of Markdown that every repository can search: decisions, preferences, lessons and research notes that are not tied to one codebase. It runs as a second MCP server next to the [per-repository one](../../README.md#a-repositorys-own-documentation), so an agent working in any repository can reach both.

[`corpus/`](corpus/) in this directory is a small working sample.

## Layout

```text
corpus/
├── .acdc/config.yaml
├── README.md
├── knowledge/                  # not tied to one project, grouped by topic
│   ├── debugging/flaky-tests.md
│   └── go/error-wrapping.md
└── projects/                   # one directory per project
    └── billing-api/retry-policy.md
```

The directory names are a convention, not a requirement. They do affect ranking: the words in a document's path are indexed as [path labels](../../docs/authoring-resources.md#path-labels), so `projects/billing-api/` helps a query that names the project.

## Manifest

A corpus needs a manifest. Without one, the server indexes only `README.md` and `docs/**/*.md`.

```yaml
# corpus/.acdc/config.yaml
server:
  name: acdc-corpus
  version: "1.0.0"
  instructions: >
    Global document corpus: decisions, preferences, lessons and digested
    research that apply across repositories. Search here before researching
    a familiar topic from scratch.

index:
  include:
    - "**/*.md"
```

`instructions` is what tells an agent when to search the corpus, so say what it holds. A selection that matches no file stops the server at startup; keep at least a `README.md` in a new corpus.

## Documents

```markdown
---
name: Billing API webhook retry policy
keywords: [billing-api, webhook, retry, backoff, idempotency]
description: Why payment webhooks retry with capped exponential backoff.
type: decision
status: stable
updated: 2025-03-10
---

# Billing API webhook retry policy

## Decision

Payment webhooks retry up to 6 times with exponential backoff capped at 10 minutes.
```

- A match on `keywords`, a heading or `name` outweighs a match in body text. Put the terms you would search for there.
- `description` appears in resource listings.
- `type`, `status` and `updated` are for you and your agents. The server ignores keys it does not know.
- Frontmatter is optional. Without it, the title comes from the first `#` heading and the description from the first paragraph.
- Link between documents with relative Markdown links. They work in an editor, and `--cross-ref` turns them into URIs an agent can read.

See [Authoring Content](../../docs/authoring-resources.md) for the full rules.

## Register

Register the corpus once per MCP host, under its own name and URI scheme:

```bash
claude mcp add --scope user --transport stdio acdc-corpus -- \
  acdc-mcp --content-dir "$HOME/corpus" --uri-scheme corpus --cross-ref

codex mcp add acdc-corpus -- \
  acdc-mcp --content-dir "$HOME/corpus" --uri-scheme corpus --cross-ref
```

| Flag | Why |
|------|-----|
| `--content-dir` | An absolute path, so the corpus is the same in every repository. |
| `--uri-scheme corpus` | Corpus URIs read `corpus://…`, so they cannot be confused with the `acdc://…` URIs of the per-repository server. |
| `--cross-ref` | Rewrites relative links between corpus documents into `corpus://` URIs. |

The MCP host starts the server in the repository you are working in, and the server reads a `.env` file from that directory. Flags take precedence over it, so the three settings above are safe; any other [setting](../../docs/configuration.md) in a repository's `.env` also applies to the corpus server.

## Try it

Browse the sample without an MCP host:

```bash
acdc-mcp browse --content-dir examples/global-corpus/corpus --uri-scheme corpus --cross-ref
```

Through an MCP host, an agent calls `search` and gets one result per matching chunk:

```text
search  {"query": "webhook retry backoff"}

- **Billing API webhook retry policy** · [corpus://projects/billing-api/retry-policy#decision](corpus://projects/billing-api/retry-policy#decision)
  - projects/billing-api/retry-policy.md > Billing API webhook retry policy > Decision · lines 12-14 · score 1.29
  - Decision — Payment <mark>webhooks</mark> <mark>retry</mark> up to 6 times with exponential <mark>backoff</mark> capped at 10 minutes. Every delivery carries an idempotency key, so a receiver can drop a repeat.
```

It then reads only the section it needs. The relative link in the source file arrives as a URI it can follow:

```text
read  {"uri": "corpus://projects/billing-api/retry-policy#rationale"}

## Rationale

A fixed 30-second interval overloaded receivers that were recovering from an outage. Backoff spreads the load; the cap keeps the last attempt within one hour of the first. See the [flaky test lesson](corpus://knowledge/debugging/flaky-tests) for how the overload was reproduced.
```

## Maintaining it

The server only reads. Add and edit documents with an editor or an agent, and keep the directory in Git to share it between machines. A running server picks up edits without a restart: `search` and `read` trigger a check of the directory, at most once every 2 seconds.
