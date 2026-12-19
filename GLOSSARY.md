# ACDC MCP Server

An MCP server that serves a directory of Markdown documents to agents: full-text search over their chunks, the documents as MCP resources, and prompts.

## Language

### Content

**Content directory**:
The directory a server is launched against, which holds everything it serves.
_Avoid_: Content root, content repository, content source, content location

**Manifest**:
The optional file in a **content directory** that declares the **server info**, the instructions, tool description overrides, the **selection** and whether the ontology is enabled.
_Avoid_: Metadata, server metadata, metadata manifest, config file, configuration

**Server info**:
The name and version a server reports to **MCP hosts**, declared in the **manifest** or derived under **zero-config**.
_Avoid_: Server identity, server metadata

**Zero-config**:
Serving a **content directory** that has no **manifest**, with built-in **server info**, instructions and **selection**.
_Avoid_: Defaulted manifest, default mode, lenient index

**Discovery**:
Finding the Markdown files in a **content directory** that become a server's **documents**.
_Avoid_: Scanning, configured indexing

**Selection**:
The include and exclude patterns that choose which Markdown files under the **content directory** become **documents**. The **manifest** declares them; under **zero-config** the server uses built-in ones.
_Avoid_: Index, index patterns, configured index, configured chunk indexing

**Resources directory**:
The directory inside a **content directory** whose Markdown files become the **documents** when a **manifest** is present and declares no **selection**. It is a current, supported way to lay out content.
_Avoid_: Legacy layout, legacy mode, legacy discovery

**Document**:
One Markdown file that **discovery** found and the server serves.
_Avoid_: Source document, source, resource file, file

**Document path**:
A **document**'s slash-separated file path, relative to the **content directory** when a **selection** chose it, or to the **resources directory** when it was found there.
_Avoid_: Source path, relative path, file path

**Title**:
A **document**'s display name: its frontmatter `name`, otherwise its first level-1 heading. It is empty when the **document** has neither.
_Avoid_: Name, source title, resource name

**Keyword**:
A search term an author assigns to a **document** in its frontmatter.
_Avoid_: Tag

**Path label**:
A word derived from a **document path**.
_Avoid_: Path segment, path token

**Label**:
A normalized value, taken whole from one of a **document**'s **path labels** or **keywords**, that each of the document's **chunks** carries.
_Avoid_: Tag, facet

**Cross-reference**:
A relative Markdown link from one **document** to another. Cross-reference rewriting, when enabled, serves it as the target's **document URI**; the **Web UI** follows it either way.
_Avoid_: Crossref, link transform

**Prompt**:
A Markdown template in a **content directory** that the server offers to **MCP hosts** as an MCP prompt with named arguments, each required or optional.
_Avoid_: Slash command, prompt template

**Content fixed at startup**:
The **manifest** and the **prompts**: content a server reads once at startup and a **content refresh** never updates.
_Avoid_: Static content, server metadata

**Content refresh**:
The in-place update of a running server's **catalog** and **search index** after its **documents** change.
_Avoid_: Reload, hot reload, watching, document refresh, catalog refresh

### Structure and addressing

**Section**:
A heading at the document's outer block level and the content under it, up to the next such heading of any level. A section never includes its subsections. A heading with no content under it yields no **chunk**.
_Avoid_: Subsection, block

**Preamble**:
The content of a **document** before its first **section**, or the whole body when there is none.
_Avoid_: Intro, header

**Part**:
One of the consecutive pieces, split at Markdown block boundaries, that a **section** or **preamble** is divided into when it is too long to be one **chunk**.
_Avoid_: Split, segment, page

**Chunk**:
The unit a server indexes and returns from search: a whole **preamble**, a whole **section**, or one **part** of either.
_Avoid_: Passage, piece

**Heading path**:
The headings that enclose a **chunk**, outermost first.
_Avoid_: Breadcrumb, heading ancestry

**Fragment**:
The text after `#` in a **chunk URI** or **section URI**, which identifies a **preamble**, a **section** or a **part** within its **document**.
_Avoid_: Anchor, slug

**Document URI**:
The URI that identifies a **document**: the server's URI scheme followed by the **document path** without its file extension.
_Avoid_: Resource URI, source URI, base URI

**Chunk URI**:
A **document URI** followed by `#` and a **fragment**, addressing exactly one **chunk**.
_Avoid_: Fragment URI, chunk ID, resource URI

**Section URI**:
A **document URI** followed by `#` and a **section**'s **fragment**, addressing the whole **section** with every **part**. A **preamble** has the same kind of address.
_Avoid_: Logical section, base fragment

**Resource**:
The MCP resource through which a server lists and serves one whole **document**. **Chunks** and **sections** are not resources.
_Avoid_: Resource file

### Search

**Catalog**:
The **documents** and their **chunks** that a server currently serves.
_Avoid_: Chunk catalog, corpus

**Search index**:
The full-text index of the **catalog**'s **chunks** that every search runs against.
_Avoid_: Index, Bleve index

**Search result**:
One **chunk** returned by a search, identified by its **chunk URI**.
_Avoid_: Hit, citation, chunk citation, reference

**Match**:
An occurrence, in one searchable field of a **chunk**, of a query term after stemming, or of an **exact phrase**. A term match need not contain the term exactly as typed, and an exact-phrase match spans the whole word its last word is a prefix of. A **snippet** marks only the matches in the chunk's text.
_Avoid_: Hit

**Exact phrase**:
Words in a search query between double quotes. Every **search result** must contain each exact phrase in one searchable field of its **chunk**, with the words in the same order and next to each other. Every word but the last matches a whole word; the last word matches any word that starts with it, so `"environment variable"` matches "environment variables" but not "environments variable". In Markdown content, a phrase never crosses a block, table cell or table row boundary. Case is ignored, punctuation separates words, and there is no stemming. A single quoted word is an exact phrase of one word, so it matches every word that starts with it. Unquoted words in the same query only affect ranking.
_Avoid_: Exact match, quoted search, phrase query

**Snippet**:
A short passage of a **search result**'s plain text, cut around its **matches**. When it has no match to mark, it is taken from the start of that text. When the **chunk** has no text, it is the **document**'s **title**.
_Avoid_: Highlight, excerpt

**Boost**:
The relative weight a search gives to **matches** in one field of a **chunk**: **title**, **heading path**, **path labels**, **keywords** or content.
_Avoid_: Rank multiplier, score multiplier, weight

**Result mode**:
Whether the `search` tool returns each **search result** as a reference only or together with its **chunk**'s content.
_Avoid_: Output mode, search mode

**Per-document cap**:
The limit on how many **search results** the `search` tool returns from one **document**, set by the **result mode**. The **Web UI** applies none.
_Avoid_: Result diversity, per-source cap

**Label filter**:
A **label** that every **search result** of a **Web UI** search must carry. A label-only search has label filters and no query, and returns the matching **chunks** in document order, unranked.
_Avoid_: Label search, label listing, browse

### Ontology

**Ontology entity**:
A **document** whose frontmatter declares it a module, contract, invariant or ADR, so that it can be related to other entities.
_Avoid_: Node, ontology document, component

**Entity ID**:
The name by which an **ontology entity** is referenced: its document URI, or an optional alias the author gives it.
_Avoid_: Entity name, key

**Relation**:
A typed, directed link from one **ontology entity** to another: depends on, implements, governs, constrains or supersedes.
_Avoid_: Edge, link, dependency

**Owns glob**:
A path pattern by which a module or contract claims the files under the **content directory** that it is responsible for.
_Avoid_: Ownership rule, path pattern, scope

**Owning module**:
The module responsible for a path: the module whose **owns glob** is the most specific match for it, or, when a contract's is, each module that implements that contract.
_Avoid_: Owner, code owner

**Utility hub**:
An **ontology entity** that many others depend on, such as a logging library, marked so that it is not offered as related context.
_Avoid_: Shared library, common module

**Hub dampening**:
Ranking a related entity lower the more entities depend on or implement it, so widely used entities do not crowd out specific ones. Governs, constrains and supersedes relations do not count.
_Avoid_: Hub penalty, popularity filter

**Blast radius**:
The **ontology entities** that may break when an entity changes: those that depend on it or implement it, directly or transitively.
_Avoid_: Impact set, dependents, reverse dependencies

**Injection ledger**:
The per-session record of which **ontology entities**, at which content, an agent session has already been given, so they are not given again.
_Avoid_: Cache, seen set, history

### Server mode

**Server mode**:
Whether a stdio launch joins a **shared server** or runs as a **per-session server**.
_Avoid_: Singleton mode

**Shared server**:
The one process that owns the **catalog** and **search index** for a **server identity**, serving every **session** that has that identity.
_Avoid_: Primary, master, daemon, singleton

**Session proxy**:
The per-session process an **MCP host** launches over stdio, which relays that **session** to a **shared server** instead of owning a **catalog** and **search index** itself.
_Avoid_: Client (a **client** is the **attached session** it carries), secondary, follower

**Per-session server**:
A server that owns its own **catalog** and **search index** for a single **session**; what a stdio launch is when the **server mode** is not shared, and what it becomes when a **shared server** cannot be used.
_Avoid_: Standalone server, legacy mode, private server

**Server identity**:
The value derived from the settings, the binary version and the **content fixed at startup** that make two launches interchangeable; **sessions** share a server only when their **server identities** are equal.
_Avoid_: Args hash, config hash, instance key

**Session**:
One MCP interaction between an **MCP host** and a server, covering the requests and notifications exchanged in it. A **session proxy** can carry a session across **recovery** onto a different **shared server**.
_Avoid_: Connection, client (see **client**)

**MCP host**:
The application that runs an agent and launches or connects to a server to open a **session**.
_Avoid_: MCP client, client (see **client**)

**Attached session**:
A **session** currently connected to a **shared server**.
_Avoid_: Connection, active session; client outside `acdc-mcp list` (see **client**)

**Client**:
An **attached session** as `acdc-mcp list` reports it: the **session** together with the process ID of the **session proxy** that carries it and what its **MCP host** said about itself. The word belongs to that command's flags and output only; everywhere else the term is **attached session**. One client is one session, so an **MCP host** with two sessions is two clients. A **viewer** is not a client.
_Avoid_: Using it for a **session proxy**, an **MCP host** or a **viewer** on its own

**Status request**:
The question `acdc-mcp list` asks a **shared server** over its socket: what it serves, with which settings, and which **sessions** are attached. It is not an **attached session** and does not hold off the **linger**.
_Avoid_: Ping, health check

**Linger**:
The time a **shared server** stays up with no **attached sessions**, no **live viewers** and no pending `browse` before it shuts down. A pending `browse` holds off the linger like a **session**, and its release restarts the linger, so the page it opened has a whole linger to send its first heartbeat.
_Avoid_: Idle timeout, grace period, keep-alive

**Recovery**:
What a **session proxy** does after losing its **shared server**: find or start a replacement and resume the **session** on it.
_Avoid_: Reconnect, failover, restart

**Candidate**:
A process that a **session proxy** or `browse` starts to become the **shared server** for a **server identity**. Until it is granted, its spawner may kill it; once granted it tries the identity's lock once and either serves or exits silently.
_Avoid_: Spawn, contender, child server

**Grant**:
The one-time permission a **candidate**'s spawner gives it to try the identity's lock, sent as one byte on the handoff socket. A candidate that is not granted exits without taking the lock, and a granted candidate is never signalled by its spawner afterwards.
_Avoid_: Commit, approval, handoff

### Web UI

**Web UI**:
The read-only browser interface for searching and reading a server's content.
_Avoid_: Dashboard, frontend, console

**Viewer**:
A browser page of the **Web UI** that is currently open on a server.
_Avoid_: Client, tab, session, document viewer

**Live viewer**:
A **viewer** the server still counts as open because it sent a heartbeat recently. A closed page stays a **live viewer** for a short time after its last heartbeat.
_Avoid_: Open page, active viewer

**Preview**:
The rendered content of a **search result**'s **chunk**, shown in the **Web UI** when the result is expanded.
_Avoid_: Excerpt
