---
name: "Authoring Content"
description: "How to write documents and prompts for ACDC"
keywords: [resources, prompts, frontmatter, markdown, authoring]
---

# Authoring Content for ACDC

This guide explains how to create documents and prompts that the ACDC server can serve to AI agents.

## Writing Documents

Documents are Markdown files stored in the resources directory, `.acdc/resources/`. Each file needs YAML frontmatter with at least `name` and `description`:

```yaml
---
name: "My Document"
description: "A short summary shown in resource listings"
keywords: [optional, search, terms]
---
```

### Frontmatter Fields

| Field | Required | Purpose |
|---|---|---|
| `name` | Yes | Display name shown in `resources/list` |
| `description` | Yes | Short summary for the resource listing |
| `keywords` | No | List of terms that boost this document in search results |

### Organising Files

Place documents in subdirectories to keep things tidy. The directory structure is reflected in the document URI, where `<scheme>` is `acdc` by default and set by `--uri-scheme`:

```
.acdc/resources/
  guides/getting-started.md    ->  <scheme>://guides/getting-started
  reference/configuration.md   ->  <scheme>://reference/configuration
```

### Cross-Referencing

Link between documents using relative Markdown paths. When the server runs with `--cross-ref`, these links are automatically rewritten into `<scheme>://` document URIs so the agent can follow them:

```markdown
See the [Configuration Reference](../reference/configuration.md) for details.
```

## Writing Prompts

Prompts live under `.acdc/prompts/` as Markdown files with special frontmatter:

```yaml
---
name: explain-topic
description: "Explains a topic using available documents"
arguments:
  - name: topic
    description: The topic to explain
    required: true
  - name: depth
    description: "brief or detailed"
    required: false
---
```

### Template Syntax

Prompt bodies use Go templates. Reference arguments with `{{.argName}}` and use conditionals:

```
{{if .depth}}Provide a {{.depth}} explanation.{{else}}Provide a concise overview.{{end}}
```

### Referencing Documents

Prompts can direct the agent to read specific documents using their URI:

```
Start by reading `<scheme>://guides/getting-started`.
```

## Further Reading

- [Getting Started](getting-started.md) — Overview of key concepts.
- [Search Features](../reference/search-features.md) — How keywords affect search ranking.
