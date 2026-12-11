# Wire protocol

The JSON contract shared by the Go server and the web client. These four files are the whole
surface: one Go struct set and one TypeScript type set, hand-maintained on both sides.

## What it owns

It owns the stream event union, chat blocks, WebSocket envelopes in both directions, and the
shared enums those carry. It owns shapes and names only — persistence and turn state machines
live outside it — but both sides serialize straight into these types, so a rename here is a
breaking wire change that no generator will catch.

## Entry points

- `server/internal/protocol/types.go:236` — `ChatBlock`, the flat Go struct that mirrors the TS block union.
- `server/internal/protocol/types.go:300` — `StreamEvent`, one struct holding every event variant's fields.
- `server/internal/protocol/types.go:420` — `WSServerMessage` envelope: `hello`, `event`, `replay_start/end`, `pong`, `error`.
- `server/internal/protocol/types.go:436` — `WSClientMessage`: `subscribe`, `turn.cancel`, `turn.steer`, approval/question/plan decisions.
- `server/internal/protocol/types.go:409` — `ThreadEventRecord`, a persisted row from `thread_events` re-emitted as an `event` message.
- `packages/core/protocol/events.ts:312` — `StreamEvent` discriminated union (26 variants), plus `WorkspaceEvent` at `:417`.
- `packages/core/protocol/events.ts:342` — `WSServerMessage` / `WSClientMessage` (`:377`) unions the client switches on.
- `packages/core/protocol/index.ts:1` — barrel re-exporting blocks, events, fleet, models, providers, targets.

## Invariants

These must hold across both languages; there is no schema check anywhere in the build.

- Go struct tags and TS field names agree exactly in camelCase; both sides are hand-written and nothing generates them.
- Every emitted event carries `type` and, except for thread-wide events such as `thread_rewound`, a `turnId`.
- `ChatBlock.seq` is monotonic per turn and stable across replay; `id` is the join key for later updates.
- Replay is `afterSeq`-driven: `hello` with `latestSeq`, then `replay_start`, rows in seq order, then `replay_end`.
- Enum values are lowercase snake_case strings and additive only; a client seeing an unknown value must degrade, not throw.

## Sharp edges

Places where the two hand-written halves have already drifted or are easy to break next time.

- `BackgroundTaskKind` disagrees today: Go emits `"monitor"` (`types.go:168`) while TS allows `subagent | shell | workflow | other` (`blocks.ts:147`), so a monitor task reaches the web client as an unknown kind.
- `ChatBlock.Status` and `StreamEvent.Status` are plain `string` in Go (`types.go:256`, `:329`) although TS types them per kind; a typo'd status compiles on the server and silently never matches a reducer.
- `StreamEvent` is one flat struct (`types.go:300`) rather than a union, so a field belonging to another variant can be emitted on the wrong event and still serialize cleanly.
- `ChatBlock.ThreadID` is tagged `json:"-"` (`types.go:239`): it exists in handlers and the DB but is never on the wire, so clients must key blocks by the envelope's thread, not by the block.
- `QuestionAnswers` is `map[string]any` in Go (`types.go:144`) against `Record<string, string | string[]>` in TS (`blocks.ts:72`), so malformed answers are accepted server-side and only break in the client.
- Adding a variant means editing both files plus the reducer switch; `events.ts:312` and `types.go:300` are the two places a reviewer must read together.
