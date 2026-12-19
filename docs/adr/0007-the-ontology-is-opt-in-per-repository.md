---
status: accepted
---

# The ontology is opt-in per repository

The ontology is enabled by a manifest switch, `ontology: {enabled: true}` in `.acdc/config.yaml`, and is off by default. With the switch off, `tools/list` holds only `search` and `read`, the `search` schema and description are those of v0.11.0 (no `graph_depth`, no `relatedOntology`), `ontology:` frontmatter is not parsed and no ontology diagnostics are logged. When any indexed document has an `ontology` key, the server logs one INFO hint at startup naming the switch. With the switch on, the server registers the three ontology tools and the ontology form of `search`.

Agents called the ontology tools in repositories that declare no ontology and got `No ontology entities are indexed.`; tools that cannot answer cost calls and context. The tool list is fixed for the life of the process, so the decision has to be made at startup, and the manifest is the startup-fixed, per-repository input that is already part of the shared-server identity ([ADR 0001](0001-startup-fixed-content-in-server-identity.md)).

## Considered options

- **Always on.** The previous behaviour. Rejected for the reason above, and because it changes the `search` schema for every repository.
- **Enable automatically when entities exist at startup.** No configuration, but the tool list would depend on the content at startup: a content refresh that adds the first entity could not add the tools, and two sessions on the same manifest could see different tool lists depending on when their server started.
- **A command-line flag or `ACDC_MCP_*` variable.** The ontology is a property of the repository's content, not of the launch; every MCP client configuration would have to repeat it, and a flag would have to join the shared-server identity separately.

## Consequences

- Repositories without the switch see exactly the v0.11.0 interface; enabling the ontology is an additive schema change.
- Toggling the switch is a manifest edit: sessions launched after it get a new shared server, and running sessions keep their tool list.
- An `ontology:` block in a repository that has not enabled the switch has no effect beyond the startup hint.
- Tool overrides in the manifest for ontology tools are ignored while the switch is off.
