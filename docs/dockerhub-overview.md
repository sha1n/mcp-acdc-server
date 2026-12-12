# mcp-acdc-server

**Agent Content Discovery Companion (ACDC) MCP Server**

A Model Context Protocol (MCP) server that gives AI agents searchable access to your Markdown content. Full-text search powered by [Bleve](https://github.com/blevesearch/bleve), dual transport (stdio/SSE), and optional authentication.

📦 **Source & full docs:** [github.com/sha1n/mcp-acdc-server](https://github.com/sha1n/mcp-acdc-server)

---

## Quick Start

> **Important:** The image defaults to the **`stdio`** transport. To run it as an HTTP service you must set `ACDC_MCP_TRANSPORT=sse` — publishing port 8080 alone is not enough.

**SSE (HTTP service):**

```bash
docker run -d --name acdc \
  -p 8080:8080 \
  -e ACDC_MCP_TRANSPORT=sse \
  -v "$(pwd)/content:/app/content:ro" \
  sha1n/mcp-acdc-server:latest

curl http://localhost:8080/health   # -> 200 OK
```

**stdio (agent launches the process):**

```bash
docker run -i --rm \
  -v "$(pwd)/content:/app/content:ro" \
  sha1n/mcp-acdc-server:latest
```

Under stdio the container's process is a session proxy that starts a detached shared server inside the same container. That shared server ends with the container, so it is shared only by sessions started with `docker exec` in that container. Add `-e ACDC_MCP_SERVER_MODE=session` to run one server process per container. See [Server Mode](https://github.com/sha1n/mcp-acdc-server/blob/master/docs/configuration.md#server-mode).

> **Important:** Since 0.8.0, the on-disk content convention moved from `mcp-metadata.yaml`, `mcp-prompts/`, and `mcp-resources/` to a single `.acdc/` directory; the server refuses to start on the old layout. See [Migrating](https://github.com/sha1n/mcp-acdc-server/blob/master/docs/authoring-resources.md#migrating).

### Zero-config content

No manifest required. Mount any repository and the server indexes `README.md` and `docs/**/*.md` using built-in server info and instructions:

```bash
docker run -d -p 8080:8080 -e ACDC_MCP_TRANSPORT=sse \
  -v "$(pwd):/app/content:ro" sha1n/mcp-acdc-server:latest
```

Add a `.acdc/config.yaml` to the content directory to override the defaults — customize server info and instructions, and add an `index` block to select Markdown by glob pattern. See the [Authoring Resources Guide](https://github.com/sha1n/mcp-acdc-server/blob/master/docs/authoring-resources.md).

---

## Image Details

| | |
|---|---|
| **Platforms** | `linux/amd64`, `linux/arm64` |
| **Base** | `alpine` |
| **Exposed port** | `8080` |
| **Working directory** | `/app` |
| **Content mount point** | `/app/content` |

Built-in environment defaults: `ACDC_MCP_CONTENT_DIR=/app/content`, `ACDC_MCP_HOST=0.0.0.0`, `ACDC_MCP_PORT=8080`.

### Tags

| Tag | Meaning |
|---|---|
| `latest` | Latest build of the default branch |
| `0.10.0`, `0.10` | Semver release tags. `0.10` follows patch releases; use the full version tag for a specific release, or an image digest for a reproducible deployment |
| `master` | Default-branch builds |
| `sha-<short>` | Immutable per-commit builds |

---

## Configuration

Every setting is available as a CLI flag or an `ACDC_MCP_*` environment variable. Environment variables are the natural fit for containers.

### Server

| Environment Variable | Description | Default |
|---|---|---|
| `ACDC_MCP_CONTENT_DIR` | Path to the content directory | `/app/content` (in image) |
| `ACDC_MCP_TRANSPORT` | `stdio` or `sse` | `stdio` |
| `ACDC_MCP_HOST` | Bind host (SSE only). An IPv6 address may be given bare or in brackets: `::1` and `[::1]` are equivalent. See [Host check](https://github.com/sha1n/mcp-acdc-server/blob/master/docs/web-ui.md#host-check) for which requests are rejected on the default bind | `0.0.0.0` |
| `ACDC_MCP_PORT` | Bind port (SSE only) | `8080` |
| `ACDC_MCP_URI_SCHEME` | URI scheme, e.g. `myorg` (URIs like `myorg://guides/setup`) | `acdc` |
| `ACDC_MCP_CROSS_REF` | Rewrite relative Markdown links into document URIs | `false` |
| `ACDC_MCP_SERVER_MODE` | `shared` or `session` (stdio only) | `shared` |
| `ACDC_MCP_SHARED_SERVER_CONNECT_WAIT` | How long a session tries to reach or start a shared server | `5s` |
| `ACDC_MCP_SHARED_SERVER_LINGER` | How long a shared server keeps running with no attached session, no live viewer and no pending `browse` | `30s` |

### Search

| Environment Variable | Description | Default |
|---|---|---|
| `ACDC_MCP_SEARCH_MAX_RESULTS` | Maximum results returned | `10` |
| `ACDC_MCP_SEARCH_RESULT_MODE` | `references` (search results) or `content` (search results plus chunk body) | `references` |
| `ACDC_MCP_SEARCH_IN_MEMORY` | Hold the index in memory instead of on disk | `true` |
| `ACDC_MCP_SEARCH_KEYWORDS_BOOST` | Boost for frontmatter keyword matches | `3.0` |
| `ACDC_MCP_SEARCH_HEADING_BOOST` | Boost for heading-path matches | `2.5` |
| `ACDC_MCP_SEARCH_TITLE_BOOST` | Boost for document-title matches | `2.0` |
| `ACDC_MCP_SEARCH_PATH_BOOST` | Boost for path-label matches | `1.25` |
| `ACDC_MCP_SEARCH_CONTENT_BOOST` | Boost for body-content matches | `1.0` |

### Authentication (SSE only)

| Environment Variable | Description | Default |
|---|---|---|
| `ACDC_MCP_AUTH_TYPE` | `none`, `basic`, or `apikey` | `none` |
| `ACDC_MCP_AUTH_BASIC_USERNAME` | Basic auth username | — |
| `ACDC_MCP_AUTH_BASIC_PASSWORD` | Basic auth password | — |
| `ACDC_MCP_AUTH_API_KEYS` | Comma-separated API keys, sent as `X-API-Key` | — |

```bash
docker run -d -p 8080:8080 \
  -e ACDC_MCP_TRANSPORT=sse \
  -e ACDC_MCP_AUTH_TYPE=apikey \
  -e ACDC_MCP_AUTH_API_KEYS=key1,key2 \
  -v "$(pwd)/content:/app/content:ro" \
  sha1n/mcp-acdc-server:latest
```

Startup fails fast on contradictory auth configuration — for example `basic` without credentials, or `basic` combined with API keys.

### Web UI (SSE only)

| Environment Variable | Description | Default |
|---|---|---|
| `ACDC_MCP_UI_ENABLED` | Serve the read-only browser UI at `/ui/` and its JSON API at `/api/v1/` | `false` |
| `ACDC_MCP_UI_MAX_RESULTS` | Default number of Web UI search results, `1`–`100`; validated only when the UI is enabled | `20` |

```bash
docker run -d -p 8080:8080 \
  -e ACDC_MCP_TRANSPORT=sse \
  -e ACDC_MCP_UI_ENABLED=true \
  -v "$(pwd)/content:/app/content:ro" \
  sha1n/mcp-acdc-server:latest
```

Then open `http://<host>:8080/ui/`. The UI uses the same port and authentication as `/sse`: basic auth works through the browser's login prompt, while API-key auth needs a reverse proxy that adds the `X-API-Key` header. Under `stdio` the setting is ignored with a warning.

Details: [Web UI Guide](https://github.com/sha1n/mcp-acdc-server/blob/master/docs/web-ui.md).

Full reference: [Configuration Guide](https://github.com/sha1n/mcp-acdc-server/blob/master/docs/configuration.md).

---

## Health Check

In SSE mode the server exposes an **unauthenticated** `/health` endpoint returning `200 OK`, suitable for Kubernetes probes and Compose health checks:

```yaml
livenessProbe:
  httpGet:
    path: /health
    port: 8080
readinessProbe:
  httpGet:
    path: /health
    port: 8080
```

---

## Docker Compose

```yaml
services:
  mcp-acdc-server:
    image: sha1n/mcp-acdc-server:latest
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      - ACDC_MCP_CONTENT_DIR=/app/content
      - ACDC_MCP_TRANSPORT=sse
      - ACDC_MCP_HOST=0.0.0.0
      - ACDC_MCP_PORT=8080
    volumes:
      - ./content:/app/content:ro
    restart: unless-stopped
    healthcheck:
      test: ["CMD", "wget", "-qO-", "http://localhost:8080/health"]
      interval: 30s
      timeout: 3s
      start_period: 5s
      retries: 3
```

The SSE server shuts down gracefully on `SIGTERM`, so `docker stop` and `docker compose down` end the container promptly instead of waiting out the stop timeout. See [Lifecycle](https://github.com/sha1n/mcp-acdc-server/blob/master/docs/configuration.md#lifecycle).

Ready-made deployment and content-configuration examples live in [`examples/`](https://github.com/sha1n/mcp-acdc-server/tree/master/examples):

- **[Local Content](https://github.com/sha1n/mcp-acdc-server/tree/master/examples/docker-local-content)** — direct bind mount, for rapid iteration.
- **[Image Content](https://github.com/sha1n/mcp-acdc-server/tree/master/examples/docker-image-content)** — production-like init-container pattern that ships content as its own image.
- **[Repository Docs](https://github.com/sha1n/mcp-acdc-server/tree/master/examples/repository-docs)** — chunk indexing over an existing repository's `docs/` directory.

---

## Connecting an Agent

**Claude Code:**

SSE:

```bash
claude mcp add --scope user --transport sse acdc http://<host>:8080/sse
```

stdio (the agent launches the container):

```bash
claude mcp add --scope user --transport stdio acdc -- docker run -i --rm -v "$(pwd)/content:/app/content:ro" sha1n/mcp-acdc-server:latest
```

**Gemini CLI:**

SSE:

```bash
gemini mcp add --scope user --transport sse --trust acdc http://<host>:8080/sse
```

stdio (the agent launches the container):

```bash
gemini mcp add --scope user --transport stdio --trust acdc docker -- run -i --rm -v "$(pwd)/content:/app/content:ro" sha1n/mcp-acdc-server:latest
```

For authenticated servers, supply the `Authorization` or `X-API-Key` header through your MCP host's configuration.

---

## Features

- **Full-text search** — stemming, exact phrases, and per-field boosting
- **Document discovery** — finds documents automatically
- **Dynamic prompt discovery** — prompts scanned automatically
- **Content refresh** — `search`, `read`, and resource reads re-check the content directory (debounced to once every 2s) and rebuild in place, so mid-session edits appear without a restart
- **MCP compliant** — works with any MCP-capable agent
- **Dual transport** — `stdio` for local agents, `sse` for remote/containerized deployments
- **Optional authentication** — basic auth or API keys
- **Optional Web UI** — read-only browser search and document page on the SSE port, off by default

---

## License

Apache-2.0 — see [LICENSE](https://github.com/sha1n/mcp-acdc-server/blob/master/LICENSE).
