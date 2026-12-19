import { toast } from "@galaxia/ui";

/**
 * What the user sees when a plan decision (Build, Edit & build, Request changes) is refused.
 * Never the raw server error (TON-92): a plan decided twice is a quiet no-op, and anything
 * else is one calm sentence with what to do next.
 */
export type PlanDecisionOutcome =
  | { kind: "silent" }
  | { kind: "notice"; message: string };

function codeOf(err: unknown): string | undefined {
  if (err && typeof err === "object" && "code" in err) {
    const code = (err as { code?: unknown }).code;
    return typeof code === "string" ? code : undefined;
  }
  return undefined;
}

export function planDecisionErrorOutcome(err: unknown): PlanDecisionOutcome {
  switch (codeOf(err)) {
    case "plan_already_decided":
      // A double click, or the plan was decided from another tab: the UI is already moving on.
      return { kind: "silent" };
    case "not_found":
      return { kind: "notice", message: "This plan is no longer available. Scroll down for the latest one." };
    case "plan_turn_busy":
      return { kind: "notice", message: "The planning turn is still wrapping up. Try again in a moment." };
    case "turn_already_active":
      return {
        kind: "notice",
        message: "Another turn is running on this thread. Stop it or wait for it to finish, then build the plan.",
      };
    default:
      return { kind: "notice", message: "Couldn't apply your decision on the plan. Try again." };
  }
}

/** Shows a refused plan decision to the user (or nothing, when it needs no word). */
export function showPlanDecisionError(err: unknown): void {
  const out = planDecisionErrorOutcome(err);
  if (out.kind === "notice") toast.message(out.message);
}
