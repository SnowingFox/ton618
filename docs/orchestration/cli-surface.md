# CLI surface

## What it owns

The `ton` command-line surface in `apps/cli/src`: the runtime gate that executes before any
command module loads, the registration of every top-level command onto the shared `cac`
instance, and the subcommand dispatch inside commands such as `threads` and `fleet`.
It owns argument shape, flag vocabulary, and terminal presentation; the HTTP calls and
rendering helpers behind `runtime` belong to their own modules.

## Entry points

- `apps/cli/src/cli.ts:19` — `runCli`: checks the Node.js floor, then lazily imports `./cli/app`.
- `apps/cli/src/cli.ts:48` — `isSupportedNodeVersion`: semver comparison against `MIN_NODE_VERSION`.
- `apps/cli/src/cli.ts:63` — `formatUnsupportedNodeVersionMessage`: builds the actionable upgrade text.
- `apps/cli/src/commands/index.ts:18` — `registerCoreCommands`: mounts all thirteen registered
  top-level commands, in a fixed order, on the `cli` instance.
- `apps/cli/src/commands/threads/index.ts:24` — `registerThreadsCommand`: declares the `threads`
  command (aliases `thread`, `th`) and its full flag set.
- `apps/cli/src/commands/threads/index.ts:75` — `runThreadsCommand`: switch dispatch with aliases
  such as `ls`, `get`, `new`, `rm`, and `wait`.
- `apps/cli/src/commands/fleet.ts:212` — `runFleetCommand`: fetch summary, filter, then emit JSON
  or a table.
- `apps/cli/src/commands/fleet.ts:27` — `filterFleetSummary`: pure predicate over a `FleetSummary`.

## Invariants

- The version gate runs before the command app is imported (`cli.ts:25` precedes `cli.ts:32`), so
  an unsupported runtime gets the friendly message rather than a module error.
- An unparsable version is unsupported: `isSupportedNodeVersion` returns `false` when parsing
  fails (`cli.ts:50-51`).
- Every top-level command is registered through `registerCoreCommands`, so help and dispatch read
  the same list (`index.ts:22-34`).
- Unknown `threads` subcommands raise `SilentError`, giving users usage text instead of a stack
  trace (`threads/index.ts:125`).
- Fleet filtering happens once, before both output modes, so JSON and table results always agree
  (`fleet.ts:218-221`).

## Sharp edges

- Adding a command needs both the import block and the call list in `index.ts` (`:3-15` and
  `:22-34`); registering in only one place leaves the command invisible in `ton help`.
- All `threads` flags are declared on the parent command (`threads/index.ts:36-73`), so flags from
  one subcommand appear on every subcommand and a mistyped flag is accepted silently.
- The subcommand list is duplicated by hand in three places: the `usage` string
  (`threads/index.ts:35`), the `switch` cases (`:83-123`), and the error text (`:126`).
- `isStaleRunningThread` requires `liveActive === false` (`fleet.ts:24-25`); an `undefined` value is
  neither live nor stale, so older payloads render with no tag at all.
- `filterFleetSummary` drops tasks without a `threadId` only when a filter is active
  (`fleet.ts:46-53`), so an unassigned task vanishes exactly when someone filters.
