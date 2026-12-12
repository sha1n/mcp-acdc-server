---
status: accepted
---

# `list` asks each shared server for its status, and a server is named by its peer PID

Nothing showed which shared servers a user was running, what they served or who was attached, and the Web UI of a running server could be opened only by repeating the exact settings of its launch. We add a third hello kind, `status`, beside `session` and `browse`. A shared server answers it with one status line and closes the connection, without attaching a session, without touching the linger, and without waiting for its build. `acdc-mcp list` dials every socket in the per-user endpoint directory and sends it. A server is named to the user by its process ID, which the lister reads from the peer credentials of the socket it dialed (`LOCAL_PEERPID` on macOS, `SO_PEERCRED` on Linux), never from the status line. `acdc-mcp browse --pid` finds its server the same way and sends the existing browse hello on the connection whose peer PID matched.

The status line is a contract between binaries of different versions. It is one JSON object, valid only when it carries the dialed server identity and a non-empty `state`. Every other field is optional, absent means unknown, and readers ignore fields they do not know. It has no version number: fields are only ever added, and a change that cannot be made that way gets a new hello kind.

## Considered options

- **Scan the lock files, or try each lock, to tell live servers from dead ones.** A granted candidate tries its identity's lock exactly once (ADR-0003), so a lister that held a lock even briefly could make that candidate exit. The lister never opens a lock file; a refused connection is what marks a socket as stale.
- **A registry file written by each shared server.** It would go stale on every crash and would add a second source of truth beside the socket.
- **Report the PID in the status line.** A server started by an older binary does not know the status hello, so it would have no PID and `browse --pid` could not reach it. The kernel's answer also cannot be wrong about which process is listening.
- **Name a server by its identity, or a prefix of it, in `browse`.** The identity is a 32-character hash that no other tool shows. A PID is short, is what `ps` shows, and is unique among running servers.
- **Resolve the PID first, then dial that server's socket again for the browse hello.** Between the two dials a successor could have rebound the socket. The PID is checked and the hello is sent on one connection.
- **A version number in the status line.** Readers would have to refuse versions they do not know, which turns every additive change into an incompatibility.
- **Let the status request count against the linger, as a pending `browse` does.** Polling `list` would then keep idle servers alive.

## Consequences

- A shared server started by a binary that predates the status hello refuses it. `list` shows it with its PID and the state `no-status`, cannot list its clients or settings, and says so in its `unavailable` section. Each such probe writes one `Refused shared server connection without a valid hello line` warning to that server's log, because that server warns about any connection without a valid hello. Amended by ADR-0005: `list` also shows the start time and content dir of a `no-status` server, when available, read from its process.
- A connection that closes before sending any hello byte is logged at Debug, not Warn, from this version on: that is what a `browse --pid` lookup does to every server whose PID does not match.
- The peer PID must be read right after connecting and before anything is written. macOS no longer reports it once the peer has closed, and an older server closes as soon as it has refused the hello.
- A platform without a peer PID lookup would list servers without a PID and could not browse by PID. Shared servers exist only on macOS and Linux today, which both have one.
- A status line carries the settings a shared server acts on, taken from an explicit list in the binary. Authentication settings are not on it, and a setting added later is not reported until it is added to that list.
- Only what answers on a socket in the endpoint directory is visible. Per-session servers and SSE servers register nowhere and cannot be listed.
- The status line's `clients` are the attached sessions that have received their ready line. A session proxy's PID in it is the peer PID of its connection, read by the shared server.
- `list` reports a PID that can be reused by another process after its server exits. `browse --pid` only ever matches a process that is listening on a socket in the user's endpoint directory at that moment.
