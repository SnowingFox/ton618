import type { ThreadUsageSummary } from "@ton618/core";

/** What one crew thread has cost so far in time and money (Overview crew rows). */

export interface CrewRowSpend {
  /** Time worked: finished turns plus the running turn's elapsed time; undefined before any. */
  workedMs?: number;
  /** Cost so far in USD; undefined when nothing was spent. */
  costUsd?: number;
}

/**
 * What a crew thread has spent so far. `now` ticks the running turn's elapsed time; a running
 * turn without a known start adds nothing (the next poll brings it). Zero values stay undefined
 * so the row never prints "0s" or "$0".
 */
export function crewRowSpend(
  summary: Pick<ThreadUsageSummary, "workedMs" | "runningSince" | "totalCostUsd"> | undefined,
  running: boolean,
  now: number,
  fallbackCostUsd?: number,
): CrewRowSpend {
  let worked = summary?.workedMs ?? 0;
  if (running && summary?.runningSince) {
    const since = Date.parse(summary.runningSince);
    if (Number.isFinite(since)) worked += Math.max(0, now - since);
  }
  const cost = summary?.totalCostUsd ?? fallbackCostUsd ?? 0;
  return {
    workedMs: worked >= 1000 ? worked : undefined,
    costUsd: cost > 0 ? cost : undefined,
  };
}

/** The thread runs on a person's own plan (Codex or Claude sign-in): its cost is a list-price estimate. */
export function paidByPlan(routeId: string | undefined): boolean {
  return routeId?.startsWith("subscription:") ?? false;
}
