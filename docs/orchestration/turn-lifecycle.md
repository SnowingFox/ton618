# Turn lifecycle

## What it owns

The turn lifecycle owns at most one live turn per thread: reserving the slot, persisting the `TurnRecord`, streaming harness events through a normalizer, routing interactive approvals and questions, and settling into `completed`, `failed`, or `cancelled`. It also reconciles threads whose persisted status claims an active turn but whose in-memory turn is gone.

## Entry points

- `server/internal/turn/coordinator.go:312` — `StartTurn`: validates input, reserves the per-thread slot, persists the turn, then launches asynchronously.
- `server/internal/turn/coordinator.go:458` — `go c.launchTurn(...)`: hands the slow path off the request path.
- `server/internal/turn/coordinator.go:529` — `launchTurn`: worktree, route, MCP config and harness start, wrapped in a recover.
- `server/internal/turn/coordinator.go:826` — `finishTurn`: waits the harness outcome and emits the terminal event.
- `server/internal/turn/coordinator.go:737` — `SendOrSteer`: steers a live steerable turn, otherwise starts a new one.
- `server/internal/turn/coordinator.go:1085` — `CancelTurn`: interrupts the main turn, or reconciles a stuck thread.
- `server/internal/turn/coordinator.go:964` — `handleApprovalCallback` (and `:1021` `handleQuestionCallback`): resolves broker waits.
- `server/internal/turn/coordinator.go:1224` — `StopTask`: stops a running task, or rewrites the persisted block when idle.
- `server/internal/turn/coordinator.go:1395` — `CancelSteer`: withdraws a queued steer before the harness consumes it.
- `server/internal/turn/tasks.go:114` — `ResumeTask`: re-enters a stopped subagent through `SendOrSteer`.
- `server/internal/turn/coordinator.go:1425` — `RewindTurn`: rewinds history, optionally restoring files, and truncates turns after it.
- `server/internal/turn/interaction.go:61` — `WaitApproval`: blocks the harness on a channel until the user decides.
- `packages/core/protocol/events.ts:312` — `StreamEvent` union every turn event must join.

## Invariants

- One `managedTurn` occupies `Coordinator.active[threadID]`, and the slot is taken under `c.mu` before any external process starts (`coordinator.go:333-340`).
- Every exit path releases the slot and closes `m.done` exactly once, so `WaitThreadIdle` and `Shutdown` cannot hang.
- The terminal event is emitted before the thread status moves off running, so clients never see an idle thread with an open turn (`coordinator.go:938-951`).
- A turn emits exactly one terminal event: `failLaunch` covers pre-harness failure, `finishTurn` covers everything after.
- Steering never mutates plan mode, harness, model or other thread settings; only `StartTurn` applies overrides.
- Approvals and questions are keyed by id and removed on both resolve and cancellation, so a stale decision cannot answer a later request.
- The broker channel is buffered (size 1) with a non-blocking send, so a resolve that loses the race cannot deadlock the HTTP handler.

## Sharp edges

- A launch failure must go through `failLaunch`; a bare return or unrecovered panic leaves the placeholder slot held and the thread stuck `running` (`coordinator.go:531`).
- `m.active` is written during launch, so reading it directly races; use `harnessTurn`/`liveTurn`, which wait on `m.launched` (`coordinator.go:766`, `:777`).
- `SendOrSteer` retries once: a steer that hits a closing input stream must fall back to a fresh start or the message is dropped (`coordinator.go:744-758`).
- `close(m.done)` exists in both `releaseSlot` (`:494`) and `finishTurn` (`:841`); double-closing panics, so exactly one path may own a turn.
- Cancelling while subagents run intentionally interrupts only the main turn; forcing the slot release there would orphan live tasks (`coordinator.go:1096-1102`).
- Rewind repeats the slot reservation by hand (`:1441`), so any new reservation rule must be applied there too.
