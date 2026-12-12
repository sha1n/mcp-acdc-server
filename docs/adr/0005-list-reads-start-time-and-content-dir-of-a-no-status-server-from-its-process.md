---
status: accepted
---

# `list` reads the start time and content dir of a `no-status` server from its process

Amends ADR-0004, which listed a shared server that gives no status with only its PID. A server started by a binary that predates the status hello is listed as `no-status`, and a user running several of them could not tell which serves what. When a probe gets no valid status line for the dialed identity, the prober now asks the operating system about the process behind the peer PID it already holds, and `list` shows that process's start time (`STARTED`, `started_at`) and content dir (`CONTENT DIR`, `content_dir`). The lookup is part of probing in `internal/sharedserver`; `internal/serverlist` only maps the probe and stays free of OS calls. It runs only when the server gave no status, so a reported status always wins.

The start time comes from `kern.proc.pid.<pid>` on macOS, and on Linux from field 22 of `/proc/<pid>/stat`, in clock ticks since the `btime` boot time of `/proc/stat`. Those ticks are in USER_HZ, taken as the constant 100, because Go has no `sysconf(_SC_CLK_TCK)` without cgo and USER_HZ is 100 on every architecture Go supports. The content dir comes from the argument vector only: `kern.procargs2` on macOS, `/proc/<pid>/cmdline` on Linux. It is the value of the last `--content-dir <v>` or `--content-dir=<v>`, reported only when it is an absolute path. On other Unix systems both stay unknown. Any failed lookup leaves the value unknown and never fails the probe.

The JSON gains no field. The optional `started_at` and `content_dir` are filled, and an unknown value stays `null`. The JSON does not mark where a value came from, and `state` does not prove it, because a status line may carry any nonempty state. Both values are the reported ones when the probe received a valid status, OS-derived when a live server gave none, and unknown for a `stale` or `unreachable` socket, where no process is asked. The version stays unknown and the state stays `no-status`.

## Considered options

- **Read the content dir from `ACDC_MCP_CONTENT_DIR` or a config file as well.** Another process's environment cannot be read reliably, and its config file would have to be found and parsed as that process saw it. A content dir set that way stays unknown.
- **Resolve a relative `--content-dir` against the process's working directory.** That directory cannot be read portably. A relative value stays unknown rather than being reported against the wrong directory.
- **List the clients of a `no-status` server by enumerating the peers of its socket.** Reading another process's socket peers is costly and differs per OS and kernel version. Its clients stay unlisted, with `unavailable` reason `no_status`.
- **Re-check after the lookup that the PID still belongs to the server.** The window is tiny and a second check would carry the same window.
- **Do the lookup in `internal/serverlist`.** It would put OS calls in a package that only maps and renders probes.

## Consequences

- The peer PID is still read from the live connection before anything is written. The process lookup happens after the status request has failed, so in that short window the server could have exited and its PID been reused by another process, whose start time and arguments would then be shown. This is accepted.
- An OS-derived content dir is the absolute value as it was passed on the command line, not resolved the way the server identity resolves it, so it may differ in form from what the same server would report and sort differently.
- The lister still never opens a lock file or attaches to a server, and an old server still logs one `Refused shared server connection without a valid hello line` warning per probe.
- Version, settings and clients of a `no-status` server stay unknown.
