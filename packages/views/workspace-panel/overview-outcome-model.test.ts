import { expect, test } from "bun:test";
import { approvedBudget, overviewMetric, overviewTrend } from "./overview-outcome-model";

const sample = (minute: number, value: number) => ({
  id: `${minute}`, measuredAt: new Date(minute * 60_000).toISOString(), value,
});

test("the trend uses only finite measurements in time order and shares its scale with the target", () => {
  const rows = [sample(4, 7), sample(1, 3), sample(0, 2), sample(2, NaN), { ...sample(3, 50), measuredAt: "" }];
  const trend = overviewTrend(rows, 46)!;
  expect(trend.points.map((p) => p.value)).toEqual([2, 3, 7]);
  expect(trend.points.map((p) => p.x)).toEqual([2, 16.75, 61]);
  expect(trend.targetY).toBe(3);
  expect(overviewTrend(rows, 0)?.targetY).toBe(17);
  expect(rows[0]?.value).toBe(7);
});

test("missing, single and flat histories never gain invented observations", () => {
  expect(overviewTrend([], 50)).toBeNull();
  expect(overviewTrend([sample(0, 0)])?.points).toMatchObject([{ x: 61, y: 10 }]);
  expect(overviewTrend([sample(0, -2), sample(1, -2)], -2)?.targetY).toBe(10);
  expect(overviewMetric({ current: 0, target: 46, unit: "review units" })).toBe("0 of 46 review units");
  expect(overviewMetric({ target: 0, unit: "issues" })).toBe("No readings · Target 0 issues");
});

test("only approved funded budgets have meters and a pending top-up is never counted", () => {
  const budget = { approved: true, oneTimeUsd: 10, spentUsd: 12.25, leftUsd: 0, totalUsd: 10 };
  expect(approvedBudget({ ...budget, approved: false })).toBeNull();
  expect(approvedBudget({ ...budget, totalUsd: 0 })).toBeNull();
  expect(approvedBudget({ ...budget, spentUsd: NaN })).toBeNull();
  expect(approvedBudget({ ...budget, pendingRequest: { id: "r", oneTimeUsd: 100, requestedAt: "now" } }))
    .toEqual({ spend: "$12.25 of $10", fraction: 1, refill: "No refill" });
  expect(approvedBudget({ ...budget, recurringPeriod: "weekly", recurringUsd: 5 })?.refill).toBe("$5 weekly");
});
