import { describe, expect, test } from "bun:test";
import type { UsageDailyPoint, UsageTotals } from "@ton618/core";
import {
  budgetStatus,
  buildHeatmapWeeks,
  buildMonthGrid,
  buildUsageQuery,
  cacheHitRate,
  describeRange,
  fillDailySeries,
  formatTokenCount,
  localDayBounds,
  monthBounds,
  orderDays,
  parseBudgetInput,
  parseLocalISODate,
  shiftMonth,
  toLocalISODate,
  tokenMix,
} from "./usage-model";
import { localTimeZone } from "./usage-summary-model";

describe("date helpers", () => {
  test("round-trips local ISO days", () => {
    expect(toLocalISODate(new Date(2026, 0, 5))).toBe("2026-01-05");
    expect(parseLocalISODate("2026-01-05")?.getDate()).toBe(5);
  });

  test("rejects malformed and overflowing days", () => {
    expect(parseLocalISODate("2026-02-31")).toBeUndefined();
    expect(parseLocalISODate("26-2-1")).toBeUndefined();
    expect(parseLocalISODate(undefined)).toBeUndefined();
  });

  test("orders reversed ranges", () => {
    expect(orderDays("2026-12-09", "2026-12-01")).toEqual({ from: "2026-12-01", to: "2026-12-09" });
  });

  test("local day bounds cover whole local days", () => {
    const bounds = localDayBounds("2026-12-09", "2026-12-01")!;
    const from = new Date(bounds.from);
    const to = new Date(bounds.to);
    expect(toLocalISODate(from)).toBe("2026-12-01");
    expect(from.getHours()).toBe(0);
    expect(toLocalISODate(to)).toBe("2026-12-09");
    expect(to.getHours()).toBe(23);
    expect(to.getMinutes()).toBe(59);
  });

  test("month grid is padded to whole weeks starting Sunday", () => {
    // December 2026 starts on a Tuesday.
    const grid = buildMonthGrid(2026, 11);
    expect(grid.length % 7).toBe(0);
    expect(grid[0]).toEqual({ iso: "2026-11-29", inMonth: false });
    expect(grid[2]).toEqual({ iso: "2026-12-01", inMonth: true });
    expect(grid.filter((c) => c.inMonth)).toHaveLength(31);
  });

  test("shiftMonth wraps years", () => {
    expect(shiftMonth(2026, 11, 1)).toEqual({ year: 2027, month0: 0 });
    expect(shiftMonth(2026, 0, -1)).toEqual({ year: 2025, month0: 11 });
  });
});

describe("buildUsageQuery", () => {
  test("presets pass through", () => {
    expect(buildUsageQuery({ range: "7d" }, "codex", 100)).toEqual({
      range: "7d",
      harness: "codex",
      tz: localTimeZone(), // its days are the reader's
      limit: 100,
    });
  });

  test("custom ranges become RFC3339 bounds", () => {
    const q = buildUsageQuery({ range: "custom", from: "2026-12-01", to: "2026-12-09" }, "all", 50);
    expect(q.range).toBe("custom");
    expect(toLocalISODate(new Date(q.from!))).toBe("2026-12-01");
    expect(toLocalISODate(new Date(q.to!))).toBe("2026-12-09");
  });

  test("incomplete custom range falls back to 30d", () => {
    expect(buildUsageQuery({ range: "custom", from: "2026-12-01" }, "all", 50).range).toBe("30d");
  });

  test("describes ranges", () => {
    expect(describeRange({ range: "all" })).toBe("All time");
    const now = new Date(2026, 11, 10);
    expect(describeRange({ range: "custom", from: "2026-12-09", to: "2026-12-01" }, now)).toContain("–");
  });
});

describe("budget", () => {
  const now = new Date(2026, 11, 11, 0, 0); // 10 full days elapsed in a 31-day month

  test("projects linearly and flags warn when projection overshoots", () => {
    const status = budgetStatus(10, 25, now);
    expect(status.percent).toBeCloseTo(40);
    expect(status.remaining).toBeCloseTo(15);
    expect(status.projected).toBeCloseTo(31);
    expect(status.level).toBe("warn");
  });

  test("ok when well under budget", () => {
    expect(budgetStatus(1, 100, now).level).toBe("ok");
  });

  test("over when spent exceeds budget", () => {
    const status = budgetStatus(120, 100, now);
    expect(status.level).toBe("over");
    expect(status.remaining).toBe(0);
  });

  test("no budget means no percent", () => {
    expect(budgetStatus(5, 0, now).percent).toBe(0);
  });

  test("parses budget input", () => {
    expect(parseBudgetInput("$1,200.505")).toBe(1200.51);
    expect(parseBudgetInput("abc")).toBeNull();
    expect(parseBudgetInput("-5")).toBeNull();
    expect(parseBudgetInput("")).toBeNull();
  });

  test("month bounds span the calendar month", () => {
    const bounds = monthBounds(new Date(2026, 11, 10));
    expect(toLocalISODate(new Date(bounds.from))).toBe("2026-12-01");
    expect(toLocalISODate(new Date(bounds.to))).toBe("2026-12-31");
  });
});

describe("metrics", () => {
  const totals: UsageTotals = {
    totalTokens: 1000,
    inputTokens: 200,
    outputTokens: 100,
    cacheReadTokens: 600,
    cacheWriteTokens: 100,
    reasoningTokens: 0,
    totalCostUsd: 1,
    turnCount: 2,
    threadCount: 1,
  };

  test("cache hit rate uses prompt-side tokens", () => {
    expect(cacheHitRate(totals)).toBeCloseTo(600 / 900);
    expect(cacheHitRate({ inputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 })).toBe(0);
  });

  test("token mix shares sum to 1", () => {
    const mix = tokenMix(totals);
    expect(mix.reduce((a, s) => a + s.share, 0)).toBeCloseTo(1);
    expect(mix.find((s) => s.key === "cacheRead")!.share).toBeCloseTo(0.6);
  });

  test("heatmap aligns first day to its weekday", () => {
    const daily: UsageDailyPoint[] = ["2026-12-01", "2026-12-02"].map((day) => ({
      day,
      totalTokens: 1,
      inputTokens: 1,
      outputTokens: 0,
      cacheTokens: 0,
      costUsd: 0,
      turns: 1,
      intensity: 9,
    }));
    const weeks = buildHeatmapWeeks(daily);
    expect(weeks).toHaveLength(1);
    expect(weeks[0]![0]).toBeNull(); // Sunday
    expect(weeks[0]![2]?.day).toBe("2026-12-01"); // Tuesday
    expect(weeks[0]![2]?.intensity).toBe(4); // clamped
  });

  test("formats token counts compactly", () => {
    expect(formatTokenCount(908724)).toBe("909K");
    expect(formatTokenCount(1_250_000)).toBe("1.25M");
    expect(formatTokenCount(12_300)).toBe("12.3K");
    expect(formatTokenCount(42)).toBe("42");
  });
});

describe("fillDailySeries", () => {
  const pt = (day: string, totalTokens = 100): UsageDailyPoint => ({
    day,
    totalTokens,
    inputTokens: totalTokens,
    outputTokens: 0,
    cacheTokens: 0,
    costUsd: 1,
    turns: 1,
    intensity: 2,
  });

  test("widens a sparse preset to its span, anchored on the last data day", () => {
    const out = fillDailySeries([pt("2026-12-09")], { range: "7d" }, "2026-12-10");
    expect(out.map((p) => p.day)).toEqual([
      "2026-12-03",
      "2026-12-04",
      "2026-12-05",
      "2026-12-06",
      "2026-12-07",
      "2026-12-08",
      "2026-12-09",
    ]);
    expect(out.at(-1)!.totalTokens).toBe(100);
    expect(out[0]!.totalTokens).toBe(0);
  });

  test("keeps all returned days and fills gaps", () => {
    const out = fillDailySeries([pt("2026-12-08"), pt("2026-12-05")], { range: "24h" }, "2026-12-10");
    expect(out.map((p) => p.day)).toEqual(["2026-12-05", "2026-12-06", "2026-12-07", "2026-12-08"]);
    expect(out.filter((p) => p.totalTokens > 0)).toHaveLength(2);
  });

  test("empty data still yields an axis ending today", () => {
    const out = fillDailySeries([], { range: "24h" }, "2026-12-10");
    expect(out.map((p) => p.day)).toEqual(["2026-12-09", "2026-12-10"]);
  });

  test("custom ranges use their own bounds across a month edge", () => {
    const out = fillDailySeries([pt("2026-12-01")], { range: "custom", from: "2026-12-02", to: "2026-11-29" }, "2026-12-10");
    expect(out.map((p) => p.day)).toEqual(["2026-11-29", "2026-11-30", "2026-12-01", "2026-12-02"]);
  });

  test("caps very long histories to the most recent window", () => {
    const out = fillDailySeries([pt("2024-01-01"), pt("2026-12-09")], { range: "all" }, "2026-12-10");
    expect(out).toHaveLength(400);
    expect(out.at(-1)!.day).toBe("2026-12-09");
  });
});
