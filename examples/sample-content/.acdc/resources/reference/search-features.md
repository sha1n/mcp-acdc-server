---
name: "Search Features"
description: "How the ACDC search engine works and how to optimise for it"
keywords: [search, keywords, boosting, fuzzy, bleve]
---

# Search Features

ACDC uses the [Bleve](https://blevesearch.com/) full-text search engine to index and query resources.

## What Gets Indexed

Every document is split into chunks — its preamble, each section, or the parts of a long one — and every chunk is indexed across five fields:

| Field | Source | Default boost | Purpose |
|---|---|---|---|
| `keywords` | Frontmatter `keywords` list | 3.0 | Lets authors assign keywords for discoverability |
| `heading_path` | The headings enclosing the chunk | 2.5 | Matches section topics |
| `source_title` | Frontmatter `name`, or the first H1 heading | 2.0 | Matches document titles |
| `path_labels` | Words from the document path | 1.25 | Matches file and directory names |
| `content` | The chunk's text, without Markdown syntax | 1.0 | Catches everything else |

Every boost is configurable. The frontmatter `description` is not indexed.

## How Searching Works

When an agent calls the `search` tool with a query:

1. The query is matched against all five fields.
2. Results are ranked by relevance, with higher-boost fields contributing more to the score.
3. Each result is one chunk, with its chunk URI, document title, heading path, line range, and a text snippet showing where the query matched the chunk's text; without such a match, the snippet is the start of that text, or the document title when the chunk has no text.

## Using Keywords Effectively

Keywords let you control discoverability without cluttering the prose. Good keywords are:

- **Synonyms** the reader might search for (e.g., `env` alongside *environment variables*).
- **Abbreviations** (e.g., `auth` for *authentication*).
- **Related concepts** that aren't mentioned in the body.

```yaml
keywords: [config, env, flags, transport, auth, uri-scheme]
```

Keep the list short — 3 to 8 terms is usually enough.

## Fuzzy Matching and Stemming

Search tolerates a one-character edit per query term in every field except `path_labels`, so minor typos in queries still return relevant results. English stemming means searching for `configure` also matches `configured` and `configuring`. There is no prefix matching: `config` does not match `configuration`.

## Tips for Better Results

1. Write a descriptive `name` and clear headings — together with `keywords`, they carry the most weight.
2. Add `keywords` for terms that don't appear naturally in the text.
3. Use clear headings and structured Markdown so snippets are meaningful.
4. Keep resources focused on a single topic for precise matches.

## See Also

- [Configuration Reference](configuration.md) — Server settings including search-related flags.
- [Authoring Content](../guides/authoring-content.md) — How to write resources and set keywords.
