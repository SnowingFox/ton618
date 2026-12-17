import { describe, expect, test } from "bun:test";
import type { Outcome, OutcomeReading } from "@ton618/core";
import {
  budgetLevel,
  chartRange,
  formatBudgetShape,
  formatMetricValue,
  formatPeriodChange,
  isTargetMet,
  isTowardTarget,
  outcomeNeedsYou,
  outcomeProgress,
  outcomeStage,
  periodChange,
  rangeOptions,
  readingsInRange,
  formatBudgetSpent,
  outcomeKindLabel,
  formatDefinitionLine,
  formatReadingWindow,
  readingCounts,
} from "./outcome-model";
import { OUTCOMES_PREFIX, resolveComposerSubmitAction } from "../composer/composer-logic";
import { planProgress } from "../workspace-panel/outcomes-tab";
import { budgetDecidedLine } from "./budget-decision";

const DAY = 86_400_000;
const now = Date.parse("2026-12-16T10:00:00Z");
const r = (id: string, value: number, daysAgo: number): OutcomeReading => ({
  id,
  value,
  measuredAt: new Date(now - daysAgo * DAY).toISOString(),
});

describe("metric formatting", () => {
  test("units", () => {
    expect(formatMetricValue(5.9, "min")).toBe("5.9 min");
    expect(formatMetricValue(96, "%")).toBe("96%");
    expect(formatMetricValue(14, "tests")).toBe("14");
    expect(formatMetricValue(0.72, "")).toBe("0.72");
    expect(formatMetricValue(null, "min")).toBe("–");
  });
  test("budget shape", () => {
    expect(formatBudgetShape(240, 8, "monthly")).toBe("$240 + $8/mo");
    expect(formatBudgetShape(120, 20, "weekly")).toBe("$120 + $20/wk");
    expect(formatBudgetShape(0, 0)).toBe("$0");
  });
});

describe("direction and progress", () => {
  test("toward the target is tinted only when it moves the right way", () => {
    expect(isTowardTarget(-1, "lower")).toBe(true);
    expect(isTowardTarget(1, "lower")).toBe(false);
    expect(isTowardTarget(3, "higher")).toBe(true);
    expect(isTowardTarget(0, "higher")).toBe(false);
  });
  test("progress from baseline to target, clamped", () => {
    expect(outcomeProgress(7.9, 5, 5.9)).toBeCloseTo(0.69, 2);
    expect(outcomeProgress(7.9, 5, 9)).toBe(0);
    expect(outcomeProgress(7.9, 5, 4)).toBe(1);
    expect(outcomeProgress(null, 5, 4)).toBeNull();
  });
  test("target met per direction", () => {
    expect(isTargetMet({ direction: "lower", target: 5, current: 4.8 })).toBe(true);
    expect(isTargetMet({ direction: "higher", target: 98, current: 96 })).toBe(false);
  });
});

describe("goal kind (TON-179)", () => {
  test("one quiet label per kind; unknown or missing reads as one-time (the default)", () => {
    expect(outcomeKindLabel("one_time")).toBe("One-time");
    expect(outcomeKindLabel("ongoing")).toBe("Ongoing");
    expect(outcomeKindLabel(undefined)).toBe("One-time");
  });
  test("a completion card waiting at the target needs the owner", () => {
    const o = { status: "met_monitoring", kind: "one_time", budget: { approved: true, totalUsd: 70, spentUsd: 18, leftUsd: 52, oneTimeUsd: 70 },
      pendingCompletion: { summary: "", at: "2026-12-17T00:00:00Z" } } as Outcome;
    expect(outcomeNeedsYou(o)).toBe(true);
  });
});

describe("plan progress on the Overview row (TON-182)", () => {
  test("done and skipped count as finished; needs-you is called out; no plan → null", () => {
    const t = (status: Outcome["tasks"][number]["status"]) => ({ key: status, title: status, status });
    expect(planProgress([t("done"), t("done"), t("cancelled"), t("in_progress"), t("needs_you")])).toEqual({ done: 3, total: 5, needsYou: 1 });
    expect(planProgress([])).toBeNull();
  });
});

describe("decided budget line (TON-181)", () => {
  test("the ask is the captain's, the decision the person's", () => {
    expect(
      budgetDecidedLine({ approved: true, granted: "$40 + $5/mo", asked: "$80 + $10/mo", requester: "Release captain", decider: "Alex Kim", note: "start with caching" }),
    ).toBe("Approved $40 + $5/mo of $80 + $10/mo asked by Release captain · Alex Kim: “start with caching”");
    expect(budgetDecidedLine({ approved: true, granted: null, asked: "$80", requester: "Release captain", decider: "Alex Kim" })).toBe("Approved by Alex Kim");
    expect(budgetDecidedLine({ approved: false, granted: null, asked: "$80", requester: "Release captain", decider: "Alex Kim", note: "re-plan" })).toBe(
      "Declined by Alex Kim · “re-plan”",
    );
  });
});

describe("budget wording (TON-179/181)", () => {
  test("one 'spent $x of $y' phrase, never 'left'; over budget is flagged", () => {
    expect(formatBudgetSpent({ spentUsd: 48, totalUsd: 40 })).toEqual({ text: "spent $48 of $40", over: true });
    expect(formatBudgetSpent({ spentUsd: 18.5, totalUsd: 70 })).toEqual({ text: "spent $19 of $70", over: false });
    expect(formatBudgetSpent({ spentUsd: 0.4, totalUsd: 70 }).text).toBe("spent $0.40 of $70");
  });
});

describe("board stages and needs-you", () => {
  test("paused and met fold into Running; stopped into Completed", () => {
    expect(outcomeStage("paused_budget")).toBe("running");
    expect(outcomeStage("met_monitoring")).toBe("running");
    expect(outcomeStage("stopped")).toBe("completed");
    expect(outcomeStage("proposed")).toBe("scoping");
    expect(outcomeStage("dismissed")).toBeNull();
  });
  test("a pending budget request or a paused outcome needs the owner", () => {
    const base = { status: "running", budget: { approved: true, totalUsd: 100, spentUsd: 10, leftUsd: 90, oneTimeUsd: 100 } } as Outcome;
    expect(outcomeNeedsYou(base)).toBe(false);
    expect(outcomeNeedsYou({ ...base, status: "paused_budget" })).toBe(true);
    expect(
      outcomeNeedsYou({ ...base, budget: { ...base.budget, pendingRequest: { id: "x", oneTimeUsd: 50, requestedAt: "" } } }),
    ).toBe(true);
    expect(budgetLevel({ ...base.budget, spentUsd: 85, leftUsd: 15 })).toBe("low");
    expect(budgetLevel({ ...base.budget, spentUsd: 100, leftUsd: 0 })).toBe("out");
  });
});

describe("date range", () => {
  const readings = [r("a", 8, 60), r("b", 7.5, 25), r("c", 6.5, 6), r("d", 5.9, 0)];
  test("filters readings and computes the period change", () => {
    expect(readingsInRange(readings, "7d", now).map((x) => x.id)).toEqual(["c", "d"]);
    expect(readingsInRange(readings, "30d", now).map((x) => x.id)).toEqual(["b", "c", "d"]);
    expect(readingsInRange(readings, "all", now)).toHaveLength(4);
    expect(periodChange(readingsInRange(readings, "30d", now))).toBeCloseTo(-1.6);
    expect(formatPeriodChange(-1.6, "min", "30d")).toEqual({ arrow: "↓", text: "1.6 in 30 days" });
    expect(formatPeriodChange(3, "%", "7d")).toEqual({ arrow: "↑", text: "3 pp this week" });
  });
  test("Since start is offered only between 7 and 30 days of tracking", () => {
    expect(rangeOptions(now - 14 * DAY, now).map((o) => o.id)).toContain("tracking");
    expect(rangeOptions(now - 60 * DAY, now).map((o) => o.id)).not.toContain("tracking");
    expect(rangeOptions(now - 2 * DAY, now).map((o) => o.id)).not.toContain("tracking");
  });
  test("chart range: lines fit the data, bars start at zero", () => {
    const line = chartRange([7.9, 5.9], 5, 7.9, "line");
    expect(line.min).toBeGreaterThan(0);
    expect(line.max).toBeGreaterThan(7.9);
    expect(chartRange([148, 104], 80, 148, "bars").min).toBe(0);
  });
});

describe("/outcomes", () => {
  const base = { isStreaming: false, hasAttachments: false };
  test("alone opens the Outcomes; with a goal it asks the captain", () => {
    expect(resolveComposerSubmitAction({ ...base, value: "/outcomes" })).toEqual({ type: "outcomes", goal: "" });
    expect(resolveComposerSubmitAction({ ...base, value: "/outcomes list" })).toEqual({ type: "outcomes", goal: "" });
    expect(resolveComposerSubmitAction({ ...base, value: "/outcomes new keep CI under 5 min" })).toEqual({
      type: "submit",
      text: "New outcome: keep CI under 5 min",
      planMode: false,
      skills: [],
      intent: "outcome_new", // shown as the /outcomes new command (TON-176)
    });
    expect(resolveComposerSubmitAction({ ...base, isStreaming: true, value: "/outcomes cut p95 latency" })).toMatchObject({
      type: "steer",
      text: "New outcome: cut p95 latency",
    });
    expect(OUTCOMES_PREFIX.test("/outcomesx")).toBe(false);
    // Never a leading slash to the harness (Claude Code would answer "Unknown command").
    const sent = resolveComposerSubmitAction({ ...base, value: "/outcomes new keep CI under 5 min" });
    expect(sent.type === "submit" && sent.text.startsWith("/")).toBe(false);
  });
});

describe("Needs you (review #2)", () => {
  test("a proposed outcome asks Track goal; paused and pending budget ask to approve", async () => {
    const { outcomeDecisions } = await import("../workspace-panel/outcomes-tab");
    const budget = { approved: false, totalUsd: 0, spentUsd: 0, leftUsd: 0, oneTimeUsd: 0 };
    const mk = (over: Partial<Outcome>): Outcome =>
      ({ id: over.code, code: "OC-1", metric: "CI p90", status: "running", budget, readings: [], links: [], tasks: [], ...over }) as Outcome;
    const got = outcomeDecisions([
      mk({ code: "OC-1", status: "proposed" }),
      mk({ code: "OC-2", status: "paused_budget" }),
      mk({ code: "OC-3", budget: { ...budget, approved: true, pendingRequest: { id: "r", oneTimeUsd: 80, requestedAt: "" } } }),
      mk({ code: "OC-4", status: "proposed", canManage: false }),
    ]);
    expect(got.map((d) => `${d.code}:${d.kind}`)).toEqual(["OC-1:track", "OC-2:paused", "OC-3:budget"]);
  });
});

describe("measurement definition (TON-192)", () => {
  test("only readings that count move the change; off-definition and older versions don't", () => {
    const list: OutcomeReading[] = [
      { ...r("a", 366, 14), definitionVersion: 1, conformance: "unknown" },
      { ...r("b", 302, 1), definitionVersion: 1, conformance: "off", offReason: "window was 1 day" },
      { ...r("c", 352, 0), definitionVersion: 1, conformance: "ok" },
    ];
    expect(periodChange(list, 1)).toBe(-14);
    expect(readingCounts(list[1]!, 1)).toBe(false);
    expect(readingCounts(list[0]!, 1)).toBe(true); // "window not recorded" stays on the chart
    // After a definition change to v2 the v1 readings stop counting.
    expect(readingCounts(list[2]!, 2)).toBe(false);
    expect(periodChange([...list, { ...r("d", 210, 0), definitionVersion: 2, conformance: "ok" }], 2)).toBeNull();
    // Without a version (pre-filtered callers) every reading counts, as before.
    expect(periodChange(list)).toBe(-14);
  });
  test("the definition line and a reading's window", () => {
    expect(
      formatDefinitionLine({
        statistic: "p90",
        window: { kind: "rolling", days: 14 },
        population: "merged MRs that ran Frontend typecheck, main",
        minSample: 100,
        source: "GitLab CI",
      }),
    ).toBe("p90 · rolling 14 days · merged MRs that ran Frontend typecheck, main · n ≥ 100");
    expect(formatDefinitionLine({ statistic: "count", window: { kind: "calendar", period: "week" } })).toBe("Count · calendar week");
    expect(formatReadingWindow({ ...r("x", 1, 0), conformance: "unknown" })).toBe("window not recorded");
    expect(
      formatReadingWindow({ ...r("y", 1, 0), windowStart: "2026-12-03T09:00:00Z", windowEnd: "2026-12-17T09:00:00Z", sampleSize: 360, conformance: "ok" }),
    ).toBe("Dec 3 – Dec 17 · n=360");
  });
  test("a pending definition change needs the owner", () => {
    const o = {
      status: "running",
      budget: { approved: true },
      pendingDefinition: { requestId: "rq", definition: { statistic: "p90", window: { kind: "rolling", days: 7 } }, requestedAt: "" },
    } as unknown as Outcome;
    expect(outcomeNeedsYou(o)).toBe(true);
  });
});
