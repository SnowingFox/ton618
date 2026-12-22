import type { StreamEvent } from "../protocol/events";
import type { ThreadStreamState } from "./thread-stream-state";
import { reduceTurnLifecycleEvent } from "./thread-stream-turn-lifecycle";
import { reduceBlockEvent } from "./thread-stream-block-events";
import { reduceInteractionEvent } from "./thread-stream-interaction-events";
import { reduceTaskEvent } from "./thread-stream-task-events";

/** Main-agent activity (or turn end) that ends a turn's idle-waiting phase. */
const CLEARS_TURN_WAITING = new Set<StreamEvent["type"]>([
  "text_delta",
  "thinking_delta",
  "tool_call_started",
  "turn_steered",
  "turn_completed",
  "turn_failed",
  "turn_cancelled",
]);

export function reduceThreadEvent(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: StreamEvent,
): ThreadStreamState {
  // Strictly idempotent: ignore duplicate or out-of-date sequences.
  if (seq <= prev.lastAppliedSeq) {
    return prev;
  }
  const next = reduceThreadEventInner(prev, seq, ts, event);
  // Any main-agent output (or the end of the turn) also ends a retry back-off.
  if (!CLEARS_TURN_WAITING.has(event.type) || !("turnId" in event)) {
    return next;
  }
  const turnId = event.turnId;
  const turn = turnId ? next.turnsById[turnId] : undefined;
  if (
    !turnId ||
    !turn ||
    (turn.waitingOnTasks === undefined && turn.retrying === undefined && turn.reconnecting === undefined)
  ) {
    return next;
  }
  const { waitingOnTasks: _cleared, retrying: _retrying, reconnecting: _back, ...rest } = turn;
  return { ...next, turnsById: { ...next.turnsById, [turnId]: rest } };
}

function reduceThreadEventInner(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: StreamEvent,
): ThreadStreamState {
  switch (event.type) {
    case "machine_status":
    case "sandbox_status":
    case "turn_retrying":
    case "turn_waiting":
    case "turn_started":
    case "rate_limit_updated":
    case "turn_usage":
    case "turn_completed":
    case "turn_failed":
    case "turn_cancelled":
      return reduceTurnLifecycleEvent(prev, seq, ts, event);
    case "text_delta":
    case "thinking_delta":
    case "thinking_done":
    case "tool_call_started":
    case "tool_call_delta":
    case "tool_call_completed":
    case "diff_snapshot":
    case "steer_cancelled":
    case "thread_rewound":
    case "turn_steered":
      return reduceBlockEvent(prev, seq, ts, event);
    case "plan_proposed":
    case "plan_decided":
    case "approval_requested":
    case "approval_resolved":
    case "question_requested":
    case "question_answered":
      return reduceInteractionEvent(prev, seq, ts, event);
    case "task_started":
    case "task_updated":
    case "task_completed":
      return reduceTaskEvent(prev, seq, ts, event);
  }
}
