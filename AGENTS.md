# Repository Guidelines

## Project Structure & Module Organization

`cmd/acdc-mcp/` contains the CLI entry point. Core packages live under `internal/`: `app` wires startup, loads the manifest, and owns the CLI flags, content refresh and `browse`; `mcp` exposes the tools, resources and prompts; `search` wraps Bleve; `content` defines the `.acdc/` layout, loads Markdown files with frontmatter, parses and splits Markdown into chunks, and detects the superseded `mcp-*` layout; `resources` does discovery, holds the catalog and rewrites cross-references; `prompts` loads and renders prompts; `webui` (with `webui/render` and embedded `static/`) serves the Web UI and its JSON API; `sharedserver` (with `identity`, `endpoint`, `sessionproxy`, `procargs`) implements server mode; `hostguard` rejects non-loopback `Host` headers on loopback listeners. `serverlist` builds the result of `acdc-mcp list` from the status of each shared server and renders it as a table or JSON. Authentication and settings belong in `internal/auth` and `internal/config`; shared types belong in `internal/domain`; test-only helpers in `internal/testutil`. Unit tests sit beside their packages. End-to-end coverage lives in `tests/integration/`, with fixtures in `tests/integration/testkit/`. Keep documentation in `docs/` and deployment/content samples in `examples/`.

## Build, Test, and Development Commands

- `make install` tidies and resolves Go modules.
- `make go-build-current` builds the local binary as `bin/acdc-mcp`.
- `make build` cross-compiles supported Linux, macOS, and Windows binaries.
- `make test` runs all unit and integration tests.
- `make test-sharedserver` runs only the shared server integration tests.
- `make test-race-sharedserver` runs the shared server integration tests and production packages under the race detector.
- `make coverage` writes `coverage.out` and prints package/function coverage of production packages; everything under `tests/` and `internal/testutil/` still runs but is not measured.
- `make lint` runs `go vet`, golangci-lint, and the formatting check.
- `make complexity` runs the function-level complexity analysis on its own; `make lint` already includes it.
- `make format` applies simplified `gofmt` formatting.
- `make build-docker` builds `sha1n/mcp-acdc-server:latest`.

Run locally with `bin/acdc-mcp --content-dir ./examples/sample-content`; add `--transport sse` to exercise the HTTP/SSE path.

## Coding Style & Naming Conventions

Use standard Go formatting (tabs from `gofmt`) and idiomatic names: exported identifiers in `PascalCase`, unexported identifiers in `camelCase`, and short lowercase packages. Keep packages focused. Return contextual errors rather than logging deep inside packages. Use `log/slog` for structured logging and `stderr` so stdio protocol traffic remains valid. Run `make format && make lint` before submitting. Function-level complexity is gated by `gocognit` (max 20) and `gocyclo` (max 12), configured in `.golangci.yml`; `_test.go` files are exempt but `tests/integration/testkit/` is not.

## Testing Guidelines

Follow test-driven development: add a failing test before production changes. Use Go's `testing` package and Testify where helpful. Name tests `TestSubject_Scenario`; prefer table-driven cases for validation and parsing. Add unit tests for local behavior and integration tests for observable MCP, authentication, transport, or configuration behavior. CI runs linting and `make coverage`; no fixed threshold is declared, so preserve meaningful behavioral coverage.

## Commit & Pull Request Guidelines

Use Conventional Commits, as reflected in history: `feat(scope): summary`, `fix: summary`, `docs: summary`, or `build(deps): summary`. Mark breaking changes explicitly. Pull requests should explain behavior and contract changes, link relevant issues, list verification commands, and update docs/examples for user-visible configuration or CLI changes. Include screenshots or terminal output only when they clarify observable behavior. Keep each PR focused and ensure CI passes.

## Security & Configuration Tips

Configuration may come from flags, files, or `ACDC_MCP_*` environment variables. Never commit credentials, API keys, generated coverage files, or local content indexes. Preserve the unauthenticated `/health` endpoint contract when changing SSE middleware.

## Agent skills

### Issue tracker

Issues and specs live in GitHub Issues (`sha1n/mcp-acdc-server`), via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five-role vocabulary: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` at the repo root and ADRs in `docs/adr/`. See `docs/agents/domain.md`.
