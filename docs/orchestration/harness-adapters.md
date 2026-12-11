# Harness adapters

## What it owns

`server/internal/harness` is the only layer that talks to a coding CLI. It owns process launch,
stdin/stdout stream decoding, permission and question callbacks, steer/cancel, and translation of
each CLI's native protocol into `protocol.StreamEvent` and a final `TurnOutcome`. Everything above
it (`internal/turn`, `internal/api`) sees one `Runner` abstraction and no CLI-specific types.

## Entry points

- `server/internal/harness/harness.go:215` — the `Runner` contract: `ID()` plus `StartTurn`.
- `server/internal/harness/harness.go:229` — `NewRegistry` wires Claude (default), Codex, OpenCode.
- `server/internal/harness/harness.go:328` — `BuildRouteEnv` builds the per-process env map.
- `server/internal/harness/claude.go:35` — `ClaudeRunner.StartTurn` spawns `claude -p` stream-json.
- `server/internal/harness/claude.go:138` — `buildClaudeArgs`, including resume and permission flags.
- `server/internal/harness/claude.go:490` — `handleLine` decodes each stream-json line into events.
- `server/internal/harness/codex.go:40` — `CodexRunner.StartTurn`, app-server first, `codex exec` fallback.
- `server/internal/harness/opencode.go:39` — `OpenCodeRunner.StartTurn`, ACP first, `opencode run` fallback.
- `server/internal/harness/claudeevents/claudeevents.go:17` — `Usage` and tool-result normalizers.

## Invariants

- `StartTurn` returns an error only when no turn was created; after that, failures surface through
  `ActiveTurn.Wait()` and `TurnOutcome`, never as a dropped error.
- Environment is built per process by `BuildRouteEnv`; no adapter mutates the server's `os.Environ`.
- `Registry` is `RWMutex`-guarded and safe for concurrent `Get`/`Register`; change the default only
  via `SetDefault`, since callers rely on Claude being the implicit fallback.
- A single stdout line may reach 16 MiB (`MaxScannerBufferBytes`); every scanner is buffered to it.
- Stderr is diagnostic only and is capped (`DefaultStderrCapBytes`) so a chatty CLI cannot exhaust memory.
- Optional capabilities are interfaces, not assumptions: adapters that cannot steer, interrupt,
  rewind, or report context expose nothing and callers must type-assert.

## Sharp edges

- `server/internal/harness/claude.go:177` — plan mode maps to `bypassPermissions` when the caller
  already asked for plan permissions; reordering that branch silently changes tool approval behaviour.
- `server/internal/harness/codex.go:50` — any app-server startup error falls through to the exec
  transport; only a cancelled context short-circuits. A real app-server regression looks like a
  degraded turn rather than a failure.
- `server/internal/harness/opencode.go:45` — same ACP-to-`run` fallback shape; the fallback turn
  cannot steer, so steer receipts differ by transport.
- `server/internal/harness/harness.go:334` — a route context window below 100k is replaced with the
  1M default, so a small model inherits an oversized auto-compact ceiling.
- `server/internal/harness/claude.go:149` — `--resume` without the matching `--resume-session-at` /
  `--fork-session` flags resumes a session the caller may have intended to branch.
- `server/internal/harness/claudeevents/tasks.go:53` — task notifications are parsed from CLI prose and
  XML tags (`<summary>`, `<task-id>`); a wording change in the CLI breaks subagent tracking silently.
