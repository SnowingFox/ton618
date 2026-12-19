import { describe, expect, test } from "bun:test";
import type { Outcome, OutcomeReading } from "@ton618/core";
import {
  budgetLevel,
  buildMachineOptions,
  chartRange,
  extractApprovalTiers,
  formatBudgetShape,
  formatMachineLabel,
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
  suggestedTierIndex,
  formatBudgetSpent,
  outcomeKindLabel,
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
    expect(outcomeStage("proposed")).toBe("awaiting_approval");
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

describe("Needs you (TON-226 unified approval)", () => {
  test("a proposed outcome asks Approve goal (one card); paused and pending budget ask to approve", async () => {
    const { outcomeDecisions } = await import("../workspace-panel/outcomes-tab");
    const budget = { approved: false, totalUsd: 0, spentUsd: 0, leftUsd: 0, oneTimeUsd: 0 };
    const mk = (over: Partial<Outcome>): Outcome =>
      ({ id: over.code, code: "OC-1", title: "Cut CI p90", metric: "CI p90", status: "running", budget, readings: [], links: [], tasks: [], ...over }) as Outcome;
    const got = outcomeDecisions([
      mk({
        code: "OC-1",
        status: "proposed",
        pendingApproval: {
          id: "req-1",
          tiers: [{ oneTimeUsd: 45, label: "Full", suggested: true }],
          requestedAt: "2026-12-19T00:00:00Z",
          threadId: "cap-1",
          turnId: "turn-1",
        },
      }),
      mk({ code: "OC-2", status: "paused_budget" }),
      mk({ code: "OC-3", budget: { ...budget, approved: true, pendingRequest: { id: "r", oneTimeUsd: 80, requestedAt: "" } } }),
      mk({ code: "OC-4", status: "proposed", canManage: false }),
    ]);
    expect(got.map((d) => `${d.code}:${d.kind}`)).toEqual(["OC-1:approve", "OC-2:paused", "OC-3:budget"]);
    expect(got[0]?.card).toEqual({ threadId: "cap-1", turnId: "turn-1" });
  });

  test("approval tiers & machine options (TON-226)", () => {
    const tiers = extractApprovalTiers([
      { oneTimeUsd: 15, label: "Pilot" },
      { oneTimeUsd: 45, label: "Full sweep", suggested: true },
      { oneTimeUsd: 120, label: "Extended" },
    ]);
    expect(tiers).toHaveLength(3);
    expect(suggestedTierIndex(tiers)).toBe(1);

    const defaults = extractApprovalTiers(undefined, 60);
    expect(defaults).toHaveLength(3);
    expect(defaults[1]).toMatchObject({ oneTimeUsd: 60, suggested: true });

    // Recurring-only fallback preserves oneTimeUsd = 0 and scales recurringUsd.
    const recurringOnly = extractApprovalTiers(undefined, 0, 20, "monthly");
    expect(recurringOnly.map((t) => [t.oneTimeUsd, t.recurringUsd])).toEqual([
      [0, 10],
      [0, 20],
      [0, 40],
    ]);

    // Small base (< $10) keeps pilot strictly below suggested.
    const smallBase = extractApprovalTiers(undefined, 4);
    expect(smallBase[0]!.oneTimeUsd).toBeLessThan(smallBase[1]!.oneTimeUsd);

    // Large base caps Extended at $1,000,000 and deduplicates collapsed tiers at the limit.
    const large = extractApprovalTiers(undefined, 800_000);
    expect(large.map((t) => t.oneTimeUsd)).toEqual([280_000, 800_000, 1_000_000]);
    const atLimit = extractApprovalTiers(undefined, 1_000_000);
    expect(atLimit.map((t) => t.oneTimeUsd)).toEqual([350_000, 1_000_000]);
    expect(atLimit[1]?.suggested).toBe(true);
    const recAtLimit = extractApprovalTiers(undefined, 0, 1_000_000, "monthly");
    expect(recAtLimit.map((t) => t.recurringUsd)).toEqual([500_000, 1_000_000]);

    // Mixed tiers keep one-time-only tier free of recurringUsd.
    const mixed = extractApprovalTiers(
      [
        { oneTimeUsd: 15, label: "Pilot" },
        { oneTimeUsd: 45, recurringUsd: 8, recurringPeriod: "monthly", label: "Full", suggested: true },
      ],
      45,
      8,
      "monthly",
    );
    expect(mixed[0]!.recurringUsd).toBeUndefined();
    expect(mixed[1]!.recurringUsd).toBe(8);

    expect(formatMachineLabel("cloud:xlarge")).toBe("Cloud · XL");
    expect(formatMachineLabel("cloud:medium")).toBe("Cloud · Medium");
    expect(formatMachineLabel("local")).toBe("Local machine");

    const opts = buildMachineOptions({
      proposedValue: "cloud:medium",
      cloudEnabled: true,
      cloudSizes: [
        { id: "small", label: "Small", vcpu: 2, memoryMb: 4096, diskMb: 20480 },
        { id: "medium", label: "Medium", vcpu: 4, memoryMb: 8192, diskMb: 40960 },
      ],
      devices: [{ id: "dev-1", name: "MacBook Pro", kind: "local" }],
    });
    expect(opts.map((o) => `${o.value}:${o.proposed ? "P" : ""}`)).toEqual([
      "cloud:small:",
      "cloud:medium:P",
      "local:dev-1:",
    ]);
  });
});
