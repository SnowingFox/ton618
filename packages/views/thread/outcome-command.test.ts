import { describe, expect, test } from "bun:test";
import type { Outcome } from "@galaxia/core";
import { isOutcomeCommand, kickoffOutcome, outcomeCommandGoal } from "./outcome-command";

function outcome(over: Partial<Outcome>): Outcome {
  return {
    id: "o1",
    code: "OC-7",
    captainId: "cap",
    title: "CI",
    metric: "CI p90",
    direction: "lower",
    kind: "one_time",
    baseline: null,
    target: null,
    current: null,
    weekChange: null,
    progress: null,
    status: "proposed",
    budget: { oneTimeUsd: 0, recurringUsd: 0, approved: false } as Outcome["budget"],
    tasks: [],
    readings: [],
    links: [],
    createdAt: "2026-12-17T00:00:00Z",
    updatedAt: "2026-12-17T00:00:00Z",
    canManage: true,
    ...over,
  } as Outcome;
}

describe("outcome command (TON-176)", () => {
  test("the bubble shows the goal, not the text the captain reads", () => {
    expect(outcomeCommandGoal("New outcome: cut CI time")).toBe("cut CI time");
    expect(outcomeCommandGoal("cut CI time")).toBe("cut CI time");
    expect(isOutcomeCommand("outcome_new")).toBe(true);
    expect(isOutcomeCommand(undefined)).toBe(false);
  });

  test("the status line finds the outcome its turn (or steer) led to", () => {
    const list = [
      outcome({ id: "a", kickoffTurnId: "t1" }),
      outcome({ id: "b", kickoffTurnId: "t2", kickoffSteerId: "s1" }),
      outcome({ id: "c", kickoffTurnId: "t3", status: "dismissed" }),
    ];
    expect(kickoffOutcome(list, "t1")?.id).toBe("a");
    expect(kickoffOutcome(list, "t2", "s1")?.id).toBe("b");
    // A turn's own bubble doesn't claim an outcome started by a steer inside it.
    expect(kickoffOutcome(list, "t2")).toBeUndefined();
    // Dismissed proposals fall back to "will propose a metric".
    expect(kickoffOutcome(list, "t3")).toBeUndefined();
  });
});
