import { describe, expect, test } from "bun:test";
import { crewRowSpend, paidByPlan } from "./crew-activity-model";

describe("crewRowSpend", () => {
  const now = Date.parse("2026-12-15T10:00:00Z");

  test("adds the running turn's elapsed time to the finished turns", () => {
    const spend = crewRowSpend(
      { workedMs: 60_000, runningSince: "2026-12-15T09:59:30Z", totalCostUsd: 1.25 },
      true,
      now,
    );
    expect(spend).toEqual({ workedMs: 90_000, costUsd: 1.25 });
  });

  test("an idle thread shows only its finished turns", () => {
    expect(
      crewRowSpend({ workedMs: 5_000, runningSince: "2026-12-15T09:59:30Z", totalCostUsd: 0 }, false, now),
    ).toEqual({ workedMs: 5_000, costUsd: undefined });
  });

  test("nothing spent stays empty instead of 0s / $0", () => {
    expect(crewRowSpend(undefined, false, now)).toEqual({ workedMs: undefined, costUsd: undefined });
    expect(crewRowSpend({ workedMs: 400, totalCostUsd: 0 }, false, now)).toEqual({
      workedMs: undefined,
      costUsd: undefined,
    });
  });

  test("falls back to the thread's own cost when no summary is loaded yet", () => {
    expect(crewRowSpend(undefined, false, now, 3.5)).toEqual({ workedMs: undefined, costUsd: 3.5 });
  });
});

test("only a thread on a person's own plan shows an estimate", () => {
  expect(paidByPlan("subscription:codex")).toBe(true);
  expect(paidByPlan("official")).toBe(false);
  expect(paidByPlan(undefined)).toBe(false);
});
