# gitwatch

Detects git changes made outside ton618 (an agent running `git switch -c`, `git worktree add`,
a person committing in a terminal) and reconciles the affected threads with what is on disk.

## What it owns

It owns the poll loop that joins threads to `(target, effective cwd)` checkouts and the
fingerprint cache that says whether a checkout moved. It owns writing `branch`, `cwd` and
`worktreePath` back to threads whose persisted view drifted, and the `git.changed` /
`thread.updated` workspace events those writes imply. It does not own turns, sessions, the
database schema, or git execution itself (that is `internal/target`).

## Entry points

- `server/internal/gitwatch/watcher.go:129` `New` — wires store, nodes, broadcaster, turn activity; applies `Config` defaults.
- `server/internal/gitwatch/watcher.go:152` `Start` / `Stop` — background loop, bounded shutdown wait.
- `server/internal/gitwatch/watcher.go:167` `CheckThread` — non-blocking kick for an immediate re-check, e.g. after a turn ends.
- `server/internal/gitwatch/watcher.go:215` `Poll` — one reconciliation pass: refresh, pick due watches, fan out by target.
- `server/internal/gitwatch/watcher.go:267` `refresh` — rebuilds the watch set from recently active, non-archived threads.
- `server/internal/gitwatch/watcher.go:382` `check` — fingerprint compare, then a `GitHead` read only when it moved.
- `server/internal/gitwatch/watcher.go:443` `reconcileThreads` — persists drifted fields and broadcasts `thread.updated`.
- `server/internal/gitwatch/watcher.go:511` `LocalFingerprint` / `RemoteFingerprint` — the cheap change signals, stat-only locally, one exec remotely.

## Invariants

- The server stat-reads a path only when the target is local **and** the node is embedded; every
  other target fingerprints through `ExecOnce` (watcher.go:368, 566). A daemon-hosted "local"
  target shares path names, not the server filesystem.
- A changed or unreadable fingerprint is never treated as "no change": the pre-read equality
  check short-circuits only for a non-empty match (watcher.go:398).
- Threads are re-read immediately before the write, and only `branch`, `cwd` and `worktreePath`
  are copied onto the fresh row, so a concurrent PATCH or status change survives (watcher.go:455).
- `git.changed` is broadcast only when the head actually moved, never on the first observation of
  a watch (watcher.go:424); `thread.updated` is broadcast once per written thread (watcher.go:473).
- The watch set stays bounded — 500 threads read, at most `MaxWatches` (200) pairs, most recently
  active first (watcher.go:268, 340).

## Sharp edges

- `localFS` is `kind == local && rt.Info().Embedded` (watcher.go:368). Dropping the `Embedded`
  clause makes the server stat its own `/workspace` for a remote agent's checkout and silently
  report the wrong branch.
- Polls of one target run sequentially (watcher.go:370); an 8s remote fingerprint timeout per
  watch means a slow ssh host delays every other watch on it, though other targets proceed.
- Local fingerprints use nanosecond mtime and size (watcher.go:522), remote ones use `%Y.%s`
  (watcher.go:560) — second granularity. A same-size ref rewrite inside one second is invisible
  remotely, which is why `logs/HEAD` and `worktrees/*/HEAD` contents are also read.
- `ApplyHead` sets `worktreePath` only when it is currently empty (watcher.go:491): leaving a
  worktree is never observed, and a stale `worktreePath` keeps grouping the thread there.
- An empty fingerprint (head read failed, so `commonDir` was never learned) misses the equality
  short-circuit and re-runs `GitHead` on every poll (watcher.go:392-406) — correct, but a
  non-repo or broken target costs a git process per interval.
