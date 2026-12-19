# MCP ACDC Examples

This directory contains examples for deploying and running the MCP ACDC server. These examples demonstrate common patterns for loading content, using both Docker and a selection over plain directories.

## 📁 Available Patterns

Choose the pattern that best fits your workflow:

### 1. Local Content Path (Easiest for development)
**Location:** [`docker-local-content/`](docker-local-content/)

This example uses a direct Docker volume mount to share local markdown files with the server. It's the fastest way to iterate on your own documents.

- **URL**: `http://localhost:8080/sse`
- **Pattern**: Direct volume mount of a local directory.
- **Guide**: [Local Content Guide](docker-local-content/README.md)

### 2. Pre-packaged Image (Production-like)
**Location:** [`docker-image-content/`](docker-image-content/)

This example demonstrates how to use a pre-built content image (`sha1n/mcp-acdc-content`) and an init container to populate the server's content.

- **URL**: `http://localhost:8080/sse`
- **Pattern**: Init container with a remote content image.
- **Guide**: [Remote Image Guide](docker-image-content/README.md)

### 3. Repository Docs (Selection)
**Location:** [`repository-docs/`](repository-docs/)

This example indexes an existing repository's `docs/` directory directly via the `index` block in `.acdc/config.yaml`, instead of curating a dedicated `.acdc/resources/` tree. No Docker required — run `acdc-mcp` directly against the target repository.

- **Pattern**: A selection (`index.include`/`index.exclude`) over an arbitrary directory.
- **Guide**: [Repository Docs Guide](repository-docs/README.md)

### 4. Global Corpus (One corpus for every repository)
**Location:** [`global-corpus/`](global-corpus/)

This example serves one directory of notes — decisions, preferences, lessons, research — to every repository, as a second MCP server next to the per-repository one. No Docker required.

- **Pattern**: A selection over all Markdown in a dedicated directory, registered with its own name and URI scheme.
- **Guide**: [Global Corpus Guide](global-corpus/README.md)

### 5. Monorepo Ontology (Typed architecture graph)
**Location:** [`monorepo-ontology/`](monorepo-ontology/)

A mini monorepo (`checkout`, `pricing`, `promotions` and a shared `logger` utility hub) whose documents declare `ontology:` frontmatter: modules, contracts, an invariant and ADRs, with `owns` globs and typed relations. Its manifest enables the ontology (`ontology: {enabled: true}`). Run `acdc-mcp --content-dir ./examples/monorepo-ontology` and call `get_entity_subgraph`, `get_blast_radius`, or `search` with `graph_depth`.

- **Pattern**: A selection over Markdown next to the code it describes, with typed ontology relations.
- **Setup guide**: [Setting Up an Ontology for a Repository](../docs/ontology-setup.md) applies the same pattern to your own repository.
- **Guide**: [Ontology Frontmatter](../docs/authoring-resources.md#ontology-frontmatter)

---

## 📂 Sample Content

The Docker examples (`docker-local-content/` and `docker-image-content/`) use the sample content found in the [**`sample-content/`**](sample-content/) directory, under its `.acdc/` subdirectory:
- `.acdc/config.yaml`: Server info, instructions, and tool-description overrides.
- `.acdc/resources/`: Documents (with frontmatter and keywords).
- `.acdc/prompts/`: Parameterised prompts the agent can invoke.

`global-corpus/` carries its own sample under `corpus/`; `monorepo-ontology/` is its own content directory. `repository-docs/` is self-contained and instead points at an existing repository's own `docs/` directory — see its guide for setup.

## 📖 Related Guides

- [Authoring Resources Guide](../docs/authoring-resources.md) — Learn how to format your markdown for the best search results.
- [Configuration Reference](../docs/configuration.md) — Full list of environment variables and flags.
