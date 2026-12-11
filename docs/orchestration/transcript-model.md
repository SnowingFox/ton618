# Transcript model

The pure projection layer that turns a thread's ordered `ChatBlock` stream into the
rows the transcript renders: segments, work groups, subagent tasks, and the steps
inside them.

## What it owns

It decides which blocks are shown, in what order, and in which grouping — the
per-turn segmentation around steer bubbles, background-task de-duplication, and
the live/ended status settlement of tasks whose terminal event never arrived.
It owns no state and performs no I/O: every function is pure and is called from
render-time `useMemo` in `TurnView`.

## Entry points

- `packages/views/thread/transcript-model.ts:865` — `partitionTurnBlocks`: splits a turn into renderable blocks vs. subagent tasks.
- `packages/views/thread/transcript-model.ts:803` — `splitTurnIntoSegments`: cuts the turn at steer blocks and lifts the final answer.
- `packages/views/thread/transcript-model.ts:411` — `resolveTaskBlocks`: joins the tool-call and task records Claude Code emits per background job.
- `packages/views/thread/transcript-model.ts:337` — `settleTaskBlock`: marks orphaned tasks done/stopped once their turn ended.
- `packages/views/thread/transcript-steps.tsx:175` — `toTranscriptStep`: maps one `ChatBlock` to a step row (title, status, category).
- `packages/views/thread/transcript-steps.tsx:613` — `TranscriptStepList`: the component that groups and renders those steps.
- `packages/views/thread/turn-view.tsx:404` — `TurnView`: the consumer that composes partition → segments → steps.
- `packages/core/stores/thread-stream-store.ts:596` — `reduceThreadEvent`: the ordered reducer that produces the block stream.

## Invariants

- Every block is rendered at most once: a task block shadows the tool call that launched it, and covered call ids are dropped.
- Segments stay chronological; blocks before a `steer` render above it, blocks after render below it.
- Functions are pure and side-effect free — same input yields the same partition, so they are safe in render.
- The store applies events strictly monotonically (`lastAppliedSeq`); state objects are replaced, never mutated.
- A live turn only lifts a *trailing* text block as the answer, so nothing jumps mid-stream.

## Sharp edges

- The native-id join has a title-matching fallback (`transcript-model.ts:507`, `titlesMatch` at `:381`); two jobs with similar titles can be stitched to the wrong task.
- `isPhantomSubagentTask` (`transcript-model.ts:80`, window `PHANTOM_TASK_MAX_MS` at `:73`) hides young subagent tasks — a real subagent that stays under 3s looks like a duplicate and disappears.
- The "is this the answer" test is a heuristic: ≥280 chars or an image (`REPORT_TEXT_MIN_CHARS`, `transcript-model.ts:645`). A short final answer after tool calls gets swallowed into the work group.
- A background shell silent for 10 minutes is force-settled (`SHELL_STALE_AFTER_MS`, `transcript-model.ts:294`), so a slow long-running command can show as completed.
- In an ended turn, `TranscriptStepList` rewrites streaming/running blocks as completed (`transcript-steps.tsx:626`); a late event then cannot un-complete them on screen.
- The store drops any event with `seq <= lastAppliedSeq` (`thread-stream-store.ts:605`); recovery from an out-of-order stream requires a re-hydrate, not a replay.
