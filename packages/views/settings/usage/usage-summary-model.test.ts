import { describe, expect, test } from "bun:test";
import type { UsageSummary, UsageSummarySeries } from "@ton618/core";
import {
  MAX_SPLIT_SERIES,
  buildSpendChart,
  chartCaption,
  formatAllowance,
  formatMicrosAxis,
  formatMicrosCompact,
  periodLabel,
  rangeLabel,
  spendQueryRange,
} from "./usage-summary-model";

function series(key: string, billed: number[], tokens: number[], estApi = billed.map(() => 0)): UsageSummarySeries {
  const sum = (xs: number[]) => xs.reduce((a, b) => a + b, 0);
  return {
    key,
    label: key.toUpperCase(),
    totals: { billedMicros: sum(billed), estApiMicros: sum(estApi), tokens: sum(tokens) },
    billed,
    estApi,
    tokens,
  };
}

function summary(over: Partial<UsageSummary> = {}): UsageSummary {
  const starts = [0, 1, 2].map((h) => new Date(2026, 11, 11, h).toISOString());
  return {
    from: starts[0]!,
    to: new Date(2026, 11, 11, 3).toISOString(),
    bucket: "hour",
    source: "all",
    timeZone: "UTC",
    planId: "lite",
    planName: "Lite",
    period: { start: new Date(2026, 11, 11).toISOString(), end: new Date(2026, 11, 18).toISOString(), daysLeft: 5 },
    allowances: [],
    totals: {
      billedMicros: 6,
      estApiMicros: 0,
      tokens: 60,
      modelBilledMicros: 6,
      machineBilledMicros: 0,
      promptTokens: 0,
      cacheReadTokens: 0,
      cacheReadShare: 0,
      unpricedTokens: 0,
      unpricedModels: [],
    },
    buckets: starts.map((start, i) => ({ start, billedMicros: i, estApiMicros: 0, tokens: 10 * (i + 1) })),
    splits: {
      model: [series("a", [0, 1, 2], [5, 10, 15]), series("b", [0, 0, 1], [5, 10, 15])],
      member: [],
      private: [series("project", [0, 1, 3], [10, 20, 30])],
    },
    ...over,
  };
}

describe("spendQueryRange", () => {
  test("current period defers to the server", () => {
    expect(spendQueryRange("current")).toEqual({});
  });
  test("rolling ranges end on the next whole hour", () => {
    const now = new Date(2026, 11, 13, 14, 27, 5);
    const r = spendQueryRange("7d", now);
    expect(new Date(r.to!).getTime()).toBe(new Date(2026, 11, 13, 15).getTime());
    expect(new Date(r.to!).getTime() - new Date(r.from!).getTime()).toBe(7 * 86_400_000);
  });
});

describe("labels", () => {
  test("range label treats the end as exclusive", () => {
    const now = new Date(2026, 11, 13);
    expect(rangeLabel(new Date(2026, 11, 11).toISOString(), new Date(2026, 11, 14).toISOString(), now)).toBe(
      "Dec 11 – Dec 13",
    );
    expect(rangeLabel(new Date(2026, 11, 11).toISOString(), new Date(2026, 11, 11, 5).toISOString(), now)).toBe(
      "Dec 11",
    );
  });
  test("period label", () => {
    expect(periodLabel(summary(), new Date(2026, 11, 13))).toBe("Dec 11 – Dec 18, 5 days left");
    expect(periodLabel(summary({ period: { start: "2026-12-11T00:00:00Z", end: "2026-12-12T00:00:00Z", daysLeft: 1 } }))).toContain(
      "1 day left",
    );
  });
  test("chart caption", () => {
    expect(chartCaption("billed", "model", "hour")).toBe("Billed by ton618 per hour, by model");
    expect(chartCaption("tokens", "total", "day")).toBe("Tokens per day");
  });
});

describe("buildSpendChart", () => {
  test("total uses the bucket metric", () => {
    const chart = buildSpendChart(summary(), "tokens", "total");
    expect(chart.empty).toBe(false);
    expect(chart.buckets.map((b) => b.values.total)).toEqual([10, 20, 30]);
    expect(chart.buckets[1]!.label).toBe("01:00");
    expect(chart.buckets[0]!.label).toBe("Dec 11");
  });
  test("split drops series with nothing for the metric and orders by total", () => {
    const chart = buildSpendChart(summary(), "billed", "model");
    expect(chart.series.map((s) => s.key)).toEqual(["a", "b"]);
    expect(chart.buckets[2]!.values).toEqual({ a: 2, b: 1 });
    const est = buildSpendChart(summary(), "estApi", "model");
    expect(est.empty).toBe(true);
    expect(est.series).toEqual([]);
  });
  test("an empty split is empty, not faked", () => {
    expect(buildSpendChart(summary(), "tokens", "member").empty).toBe(true);
    expect(buildSpendChart(summary({ buckets: [] }), "billed", "total").empty).toBe(true);
  });
  test("folds the smallest series into Other", () => {
    const many = Array.from({ length: MAX_SPLIT_SERIES + 2 }, (_, i) =>
      series(`m${i}`, [0, 0, 0], [100 - i, 0, 0]),
    );
    const chart = buildSpendChart(summary({ splits: { model: many, member: [], private: [] } }), "tokens", "model");
    expect(chart.series).toHaveLength(MAX_SPLIT_SERIES);
    expect(chart.series.at(-1)!.label).toBe("Other (3)");
    const folded = many.slice(MAX_SPLIT_SERIES - 1).reduce((s, m) => s + m.tokens[0]!, 0);
    expect(chart.buckets[0]!.values.__other).toBe(folded);
  });
});

describe("formatting", () => {
  test("micros", () => {
    expect(formatMicrosCompact(0)).toBe("$0");
    expect(formatMicrosCompact(16_160_000)).toBe("$16.16");
    expect(formatMicrosCompact(1_234_000_000)).toBe("$1,234");
    expect(formatMicrosCompact(4_000)).toBe("<$0.01");
    expect(formatMicrosAxis(16_000_000)).toBe("$16");
    expect(formatMicrosAxis(500_000)).toBe("$0.5");
    expect(formatMicrosAxis(2_500_000)).toBe("$2.5");
  });
  test("allowances", () => {
    expect(formatAllowance(3_840_000, "micros")).toBe("$3.84");
    expect([0, 1, 9_999, 10_000].map((n) => formatAllowance(n, "micros"))).toEqual(["$0", "<$0.01", "<$0.01", "$0.01"]);
    expect(formatAllowance(20_000_000, "micros")).toBe("$20");
    expect(formatAllowance(29_328, "minutes")).toBe("29,328");
  });
});
