# Docker with Local Content Path

This is the easiest way to try MCP ACDC with your own local Markdown documents. It uses a direct Docker volume mount to share local files with the server container.

## ✨ Benefits

- **Rapid Iteration**: Changes to your local markdown files are immediately reflected in the server (after a short discovery delay).
- **Simplicity**: Single service setup with no complex orchestration.
- **Easy Customization**: Add your Markdown files under `sample-content/.acdc/resources/`, each with `name` and `description` frontmatter, or declare a selection in an `index` block of `sample-content/.acdc/config.yaml` (or change the mount path). See [Authoring Content](../../docs/authoring-resources.md).

## 🚀 Usage

### 1. Start the server
```bash
docker-compose up -d
```

### 2. Verify
Test the health endpoint:
```bash
curl http://localhost:8080/health
```

### 3. Connect Your Agent
Configure your MCP host:
- **URL**: `http://localhost:8080/sse`
- **Transport**: SSE (Server-Sent Events)

## 📂 Content Structure

This example mounts the shared `examples/sample-content/` directory. You can iterate on the documents there or point the `volumes` section in `docker-compose.yml` to your own documentation path.

## Cleanup

```bash
docker-compose down
```
