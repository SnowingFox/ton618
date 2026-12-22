import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { isMainAgentStreaming, lastMainAgentActivityMs } from "./transcript-model";

/**
 * Fallback gap after the main agent's last output before an active turn without
 * a server `turn_waiting` signal reads as "waiting". Must exceed long LLM
 * thinking/reasoning pauses between tool calls so `WorkGroup` never flips
 * Working ↔ Worked and makes subagent cards twitch. Real idle waits after an
 * intermediate `result` set `turn.waitingOnTasks` and switch immediately.
 */
const MAIN_AGENT_QUIET_MS = 90_000;

/**
 * Is the main agent itself working (streaming, running a tool, or between two
 * of those moments)? Settles to false a few seconds after its last output so
 * the header can switch to "Waiting for N subagents" without flickering.
 *
 * `sinceMs` is when the segment began (turn start or the last steer): a segment
 * where the main agent hasn't produced anything yet counts from then, so a fresh
 * turn reads "Working" rather than "Waiting for" an earlier turn's subagents.
 */
export function useMainAgentBusy(
  blocks: readonly ChatBlock[],
  active: boolean,
  sinceMs?: number,
): boolean {
  const streaming = active && isMainAgentStreaming(blocks);
  const lastMs = active ? (lastMainAgentActivityMs(blocks) ?? sinceMs) : undefined;
  const [, forceTick] = React.useState(0);
  const quietForMs = lastMs !== undefined ? Date.now() - lastMs : Infinity;
  const recentlyActive = quietForMs < MAIN_AGENT_QUIET_MS;
  // Keyed on `lastMs`, not the render-time gap: that changed on every render and re-armed
  // the timer each time (TON-45).
  React.useEffect(() => {
    if (!active || streaming || !recentlyActive || lastMs === undefined) return;
    const timer = window.setTimeout(
      () => forceTick((n) => n + 1),
      Math.max(50, MAIN_AGENT_QUIET_MS - (Date.now() - lastMs)),
    );
    return () => window.clearTimeout(timer);
  }, [active, streaming, recentlyActive, lastMs]);
  return streaming || (active && recentlyActive);
}

/**
 * How long a live turn must stay quiet after a finished message before a Working line shows
 * under it. Most turns end within ~3s of their last text (p90 2.8s); this keeps that normal
 * ending from flashing a line, while a turn that keeps going says so.
 */
export const TEXT_SETTLED_WORKING_MS = 4_000;

/**
 * True once `when` has held and `sinceMs` is at least `quietMs` old. Never sets state per
 * render: one timer re-arms when its inputs change (TON-95).
 */
export function useQuietFor(
  when: boolean,
  sinceMs: number | undefined,
  quietMs: number,
): boolean {
  const [, forceTick] = React.useState(0);
  const quietForMs = when && sinceMs !== undefined ? Date.now() - sinceMs : 0;
  const reached = when && sinceMs !== undefined && quietForMs >= quietMs;
  React.useEffect(() => {
    if (!when || sinceMs === undefined || reached) return;
    const timer = window.setTimeout(
      () => forceTick((n) => n + 1),
      Math.max(50, quietMs - (Date.now() - sinceMs)),
    );
    return () => window.clearTimeout(timer);
  }, [when, sinceMs, reached, quietMs]);
  return reached;
}
