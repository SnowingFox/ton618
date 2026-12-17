/**
 * The ONE primary action of a decision card or row (TON-181, owner: black and rounder): Approve /
 * "Approve $40 + $5/mo" on the budget card and row, Track goal, Complete, "Add $20". Everything
 * else on those cards stays ghost (⋯, Cancel, Dismiss, Keep monitoring).
 *
 * The owner is choosing between an 8px corner and a full pill; `TON618_DECISION_SHAPE` in
 * localStorage ("r8" | "pill") lets the screenshots show both. The default is "pill" until they
 * pick, and then this constant is all that changes.
 */
export type DecisionPrimaryShape = "r8" | "pill";

const DEFAULT_SHAPE: DecisionPrimaryShape = "pill";

export function decisionPrimaryShape(): DecisionPrimaryShape {
  try {
    const v = globalThis.localStorage?.getItem("TON618_DECISION_SHAPE");
    if (v === "r8" || v === "pill") return v;
  } catch {
    // no storage (tests, SSR)
  }
  return DEFAULT_SHAPE;
}

/** Props for the decision primary Button: `<Button {...decisionPrimary()} size="sm">`. */
export function decisionPrimary(): { variant: "primary"; shape: DecisionPrimaryShape } {
  return { variant: "primary", shape: decisionPrimaryShape() };
}
