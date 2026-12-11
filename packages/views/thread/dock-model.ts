/**
 * Pure state for the plan dock above the composer. No React; unit tested in
 * `dock-model.test.ts`.
 */

/** `open`: the plan tray shows. `pill`: only a small "Plan" pill. `hidden`: nothing. */
export type PlanDockState = "open" | "pill" | "hidden";

/**
 * A proposed plan opens as a tray. Hiding it (×) leaves a "Plan" pill to bring
 * it back; dismissing the pill hides it entirely until a different plan
 * arrives. A higher-priority tray (approval, question) also shrinks it to the pill.
 */
export function resolvePlanDockState(
  planId: string | null | undefined,
  minimizedPlanId: string | null,
  dismissedPlanId: string | null,
  otherTrayOpen = false,
): PlanDockState {
  if (!planId) return "hidden";
  if (dismissedPlanId === planId) return "hidden";
  if (minimizedPlanId === planId || otherTrayOpen) return "pill";
  return "open";
}

/**
 * A `proposed` plan is stale once a later turn exists: the user moved on
 * without deciding. Stale plans get no tray or pill; the transcript keeps the
 * block as "Plan (not reviewed)".
 */
export function isPlanStale(planTurnId: string, turnOrder: readonly string[]): boolean {
  const index = turnOrder.indexOf(planTurnId);
  return index >= 0 && index < turnOrder.length - 1;
}
