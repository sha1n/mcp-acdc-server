---
status: accepted
---

# A spawner owns each candidate until it grants it, and the grant comes before the lock

A session proxy, or `browse` in shared mode, starts a candidate shared server whenever a dial fails, without waiting for it. A candidate that froze before running any code kept being joined by new candidates, and nothing ever ended it: each frozen one outlived its session. We make the spawner own each candidate until it grants it. The spawner and the candidate share a socketpair passed as fd 3 together with the hidden `--shared-server-handoff=1` flag. The candidate claims a grant on it just before trying the identity lock, and the spawner either grants it or kills it. A spawner has at most one ungranted candidate. It kills that candidate at its grant deadline (2 s, doubling after each expiry, capped by the connect wait), at the end of the discovery that started it, or when a late `Start` returns. Once granted, a candidate is never signalled by its spawner.

## Considered options

- **A one-way pipe or a signal as the grant.** Checking and killing are not atomic, so a candidate could be killed after it took the lock. A signal also gives no end of file when the spawner dies.
- **The candidate limits its own life.** A candidate frozen before `main` runs no code.
- **An environment marker instead of a flag.** An older binary ignores it, binds, and would then be killed after binding.
- **Grant after the lock.** A candidate waiting for its grant would hold the lock and block every other session proxy behind a stalled spawner.
- **Retry without the flag when the binary rejects it.** That would bring back the unsupervised path.

## Consequences

- The candidate runs in its own session (`Setsid`), so the host's terminal and process-group signals do not reach it. That was always the intent of the detach, and only its spawner's kill, before the grant, can end it early.
- A binary at the spawn path that predates the flag exits at once and never serves. A downgrade or rebuild with equal stamps, or an unstamped binary replaced on disk, now leads to a fallback, a failed recovery or a `browse` error where it used to attach.
- A spawner that is SIGKILLed, or that exits while a `Start` has not returned, can leave one candidate that never reached the exchange. A `Start` that never returns stops that spawner from starting more.
- With a connect wait under 2 s, a frozen first candidate is not retried.
- `browse` in shared mode handles SIGINT and SIGTERM. It kills its ungranted candidate, then ends by the same signal, waiting at most 500 ms.
