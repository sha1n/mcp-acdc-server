# Development Guide

This guide covers building, testing, and contributing to `mcp-acdc-server`.

## Prerequisites

- [Go](https://go.dev/doc/install) 1.27+
- [Make](https://www.gnu.org/software/make/)
- [golangci-lint](https://golangci-lint.run/welcome/install/) (for linting)
- [Docker](https://docs.docker.com/get-docker/) (optional, for container builds)

## Building from Source

```bash
# Clone the repository
git clone https://github.com/sha1n/mcp-acdc-server.git
cd mcp-acdc-server

# Install dependencies
make install

# Build for your current platform
make go-build-current

# Build for all platforms (Linux, macOS, Windows)
make build
```

The compiled binary is located at `bin/acdc-mcp`.

## Building Docker Image

```bash
make build-docker
```

## Makefile Reference

| Command | Description |
|---------|-------------|
| `make install` | Tidy Go modules |
| `make build` | Build binaries for all platforms |
| `make go-build-current` | Build for current OS/Arch only |
| `make build-docker` | Build Docker image |
| `make test` | Run all tests |
| `make test-sharedserver` | Run the shared server integration tests only |
| `make test-race-sharedserver` | Run the shared server integration tests and production packages under the race detector |
| `make coverage` | Run all tests and report coverage of production packages (`tests/` is not measured) |
| `make coverage-html` | Run `make coverage` and open the report in a browser |
| `make bench` | Run the search measurement benchmarks |
| `make lint` | Run linters (go vet, golangci-lint, format check) |
| `make complexity` | Run function-level complexity analysis only |
| `make format` | Format source files |
| `make run-ui` | Build the current binary and serve the Web UI over the sample content on `http://localhost:8080/ui/` |
| `make clean` | Remove build artifacts |

## Running Tests

```bash
# Run all tests
make test

# Run tests with coverage
make coverage
```

The shared server tests under `tests/integration/sharedserver/` run in-process, except the binary tier in `tests/integration/sharedserver/binary` (macOS and Linux only). That tier builds `acdc-mcp` once and launches it as real processes, each test in a private directory under `/tmp` that it sets as `HOME`, `XDG_RUNTIME_DIR`, `XDG_STATE_HOME` and `TMPDIR`, so no test touches your real user directories. It runs as part of `make test` and `make test-sharedserver`, or alone:

```bash
go test ./tests/integration/sharedserver/binary/...
```

## Search Benchmarks

`make bench` reports index build time, query latency, segment count and Go
heap for the in-memory and on-disk indexes at several batch sizes. It is a
measurement instrument, not a regression gate — it asserts nothing about
timings or sizes.

The default corpus (`internal/search/testdata/corpus`) is far too small to
compare anything: every batch size collapses into a single batch, so both
index kinds report one segment. Point it at a real corpus instead, and
optionally repeat that corpus to reach a larger scale:

```bash
make bench BENCHFLAGS="-corpus=$HOME/docs -corpus-dup=2"
```

`BENCHFLAGS` is forwarded to the test binary. When invoking `go test`
directly, the package path must come **before** these flags:

```bash
# Works
go test ./internal/search/ -run '^$' -bench=. -corpus-dup=2

# Fails with a misleading "no Go files in ."
go test -corpus-dup=2 ./internal/search/
```

`-corpus` and `-corpus-dup` are registered by the test binary rather than by
`go test`, so `go test` consumes the unknown flag itself and never sees the
package path that follows it.

## Code Style

- Standard Go formatting (`gofmt`) is enforced
- Run `make lint` before committing to check for issues
- Run `make format` to auto-format code

### Complexity

`gocognit` (cognitive, max 20) and `gocyclo` (cyclomatic, max 12) gate every
function. Thresholds live in `.golangci.yml`, `make lint` enforces them, and the
`complexity` CI job reports a breach as its own check. `_test.go` files are
exempt because table-driven and integration tests are legitimately branchy;
shared helpers under `tests/integration/testkit/` are not exempt.
