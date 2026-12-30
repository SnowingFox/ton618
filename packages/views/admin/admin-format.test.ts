import { describe, expect, test } from "bun:test";
import { readFileSync, readdirSync } from "node:fs";
import type { BillingAccount, BillingPlan } from "@ton618/core";
import {
  countAwake,
  creditSources,
  formatBucketLabel,
  formatBucketTitle,
  formatBytes,
  formatLatency,
  formatMicros,
  formatMicrosShort,
  formatPercentileTile,
  formatRatio,
  formatSignedMicros,
  granularityForRange,
  ledgerAmount,
  LEDGER_SOURCE_LABEL,
  ledgerTypeLabel,
  meterTone,
  parseUsdToMicros,
} from "./admin-format";

describe("formatMicros", () => {
  test("dollars and cents from integer micros", () => {
    expect(formatMicros(1_230_000)).toBe("$1.23");
    expect(formatMicros(20_000_000)).toBe("$20.00");
    expect(formatMicros(1_234_560_000)).toBe("$1,234.56");
    expect(formatMicros(10_000)).toBe("$0.01");
  });

  test("rounds to the nearest cent at or above a cent", () => {
    expect(formatMicros(1_235_000)).toBe("$1.24");
    expect(formatMicros(999_999_999)).toBe("$1,000.00");
  });

  test("small values keep four decimals, tiny values six", () => {
    expect(formatMicros(4_200)).toBe("$0.0042");
    expect(formatMicros(100)).toBe("$0.0001");
    expect(formatMicros(42)).toBe("$0.000042");
  });

  test("zero, missing and negative", () => {
    expect(formatMicros(0)).toBe("$0.00");
    expect(formatMicros(undefined)).toBe("$0.00");
    expect(formatMicros(-420_000)).toBe("-$0.42");
    expect(formatMicros(-4_200)).toBe("-$0.0042");
  });

  test("short form drops cents only for whole dollars", () => {
    expect(formatMicrosShort(20_000_000)).toBe("$20");
    expect(formatMicrosShort(500_000_000)).toBe("$500");
    expect(formatMicrosShort(1_500_000)).toBe("$1.50");
  });
});

describe("ledger sign rendering", () => {
  test("credits get a plus and the credit tone", () => {
    expect(formatSignedMicros(20_000_000)).toEqual({ text: "+$20.00", tone: "credit" });
  });

  test("debits use a typographic minus and the debit tone", () => {
    expect(ledgerAmount({ amountMicros: -4_200 })).toEqual({ text: "−$0.0042", tone: "debit" });
    expect(ledgerAmount({ amountMicros: -1_500_000 })).toEqual({ text: "−$1.50", tone: "debit" });
  });

  test("zero is neutral without a sign", () => {
    expect(formatSignedMicros(0)).toEqual({ text: "$0.00", tone: "neutral" });
  });

  test("type labels fall back to the raw type", () => {
    expect(ledgerTypeLabel("machine_time")).toBe("Machine time");
    expect(ledgerTypeLabel("topup")).toBe("Top-up");
    expect(ledgerTypeLabel("refund")).toBe("refund");
  });

  test("every type and source that the server writes into the ledger has a name", () => {
    const dir = new URL("../../../server/internal/billing/", import.meta.url);
    const code = readdirSync(dir).filter((f) => f.endsWith(".go") && !f.endsWith("_test.go")).map((f) => readFileSync(new URL(f, dir), "utf8")).join("\n");
    const written = (kind: string) => [...code.matchAll(new RegExp(`^\\s*(?:const )?${kind}[A-Z]\\w*\\s*=\\s*"(\\w+)"`, "gm"))].map((m) => m[1]!);
    const types = written("Entry");
    const sources = written("Source");
    expect(types).toContain("sandbox_time");
    expect(sources).toContain("unbilled");
    expect(types.filter((type) => ledgerTypeLabel(type) === type)).toEqual([]);
    expect(sources.filter((source) => !LEDGER_SOURCE_LABEL[source])).toEqual([]);
  });
});

describe("parseUsdToMicros", () => {
  test("accepts plain amounts", () => {
    expect(parseUsdToMicros("5")).toBe(5_000_000);
    expect(parseUsdToMicros("$12.50")).toBe(12_500_000);
    expect(parseUsdToMicros("1,000")).toBe(1_000_000_000);
    expect(parseUsdToMicros(" 0.000001 ")).toBe(1);
  });

  test("rejects junk, negatives and too many decimals", () => {
    expect(parseUsdToMicros("")).toBeNull();
    expect(parseUsdToMicros("-5")).toBeNull();
    expect(parseUsdToMicros("5.0000001")).toBeNull();
    expect(parseUsdToMicros("five")).toBeNull();
  });

  test("a comma stands only between groups of three digits (TON-622)", () => {
    for (const refused of ["12,50", "7,5", "1,00", ",500", "1,0000", "1,000,00", "12,50.00", "1000,000", "1.000,50"]) expect(parseUsdToMicros(refused)).toBeNull();
    expect(parseUsdToMicros("$12,345,678.90")).toBe(12_345_678_900_000);
  });
});

describe("percentile tiles", () => {
  test("latency switches units and always keeps seconds", () => {
    expect(formatLatency(420)).toBe("420ms");
    expect(formatLatency(4_280)).toBe("4.2s");
    expect(formatLatency(12_000)).toBe("12s");
    expect(formatLatency(65_000)).toBe("1m 5s");
    expect(formatLatency(undefined)).toBe("—");
  });

  test("p50 headline with p95 and samples", () => {
    expect(formatPercentileTile({ p50: 1_800, p95: 4_820, p99: 9_000, count: 120 })).toEqual({
      value: "1.8s",
      detail: "p95 4.8s · 120 samples",
      empty: false,
    });
    expect(formatPercentileTile({ p50: 300, p95: 300, p99: 300, count: 1 }).detail).toBe(
      "p95 300ms · 1 sample",
    );
  });

  test("no samples reads as empty", () => {
    expect(formatPercentileTile({ p50: 0, p95: 0, p99: 0, count: 0 })).toEqual({
      value: "—",
      detail: "No samples",
      empty: true,
    });
    expect(formatPercentileTile(undefined).empty).toBe(true);
  });

  test("ratios", () => {
    expect(formatRatio(0.9623)).toBe("96.2%");
    expect(formatRatio(1)).toBe("100%");
    expect(formatRatio(0)).toBe("0%");
    expect(formatRatio(Number.NaN)).toBe("0%");
  });

  test("bytes", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512 * 1024 * 1024)).toBe("512 MB");
    expect(formatBytes(2.1 * 1024 ** 3)).toBe("2.1 GB");
  });
});

describe("range buckets", () => {
  test("granularity follows the range", () => {
    expect(granularityForRange("1h")).toBe("minute");
    expect(granularityForRange("24h")).toBe("hour");
    expect(granularityForRange("7d")).toBe("day");
    expect(granularityForRange("30d")).toBe("day");
  });

  test("labels per granularity in local time", () => {
    const t = new Date(2026, 11, 9, 14, 5, 30);
    expect(formatBucketLabel(t, "minute")).toBe("14:05");
    expect(formatBucketLabel(t, "hour")).toBe("14:00");
    expect(formatBucketLabel(t, "day")).toBe("Dec 9");
    expect(formatBucketTitle(t, "hour")).toBe("Dec 9, 14:00");
    expect(formatBucketTitle(t, "day")).toBe("Dec 9");
    expect(formatBucketLabel("not a date", "day")).toBe("");
  });
});

describe("credit sources", () => {
  const plan: BillingPlan = {
    id: "lite",
    name: "Lite",
    monthlyPriceMicros: 20_000_000,
    includedMachineMinutes: 30_000,
    includedModelMicros: 20_000_000,
    memoryCapGb: 128,
    maxSize: "large",
    maxVcpu: 0,
    maxMemoryGb: 0,
    driveGb: 0,
    snapshotGb: 0,
    apiRpm: 60,
    sortOrder: 1,
  };
  const account: BillingAccount = {
    workspaceId: "ws",
    planId: "lite",
    plan,
    periodStart: "2026-12-01T00:00:00Z",
    periodEnd: "2027-01-01T00:00:00Z",
    machineMinutesUsed: 7_500,
    machineMinutesIncluded: 30_000,
    modelMicrosUsed: 25_000_000,
    modelMicrosIncluded: 20_000_000,
    balanceMicros: 12_340_000,
    awakeMemoryGb: 8,
    outOfCredits: false,
    updatedAt: "2026-12-10T00:00:00Z",
  };

  test("meters, remaining and reset dates", () => {
    const [minutes, model, balance] = creditSources(account);
    expect(minutes).toMatchObject({ usedShare: 0.25, remaining: "22,500 min", resetsAt: account.periodEnd });
    // Overspent included credits clamp to a full meter and nothing remaining.
    expect(model).toMatchObject({ usedShare: 1, remaining: "$0.00" });
    expect(balance).toMatchObject({ usedShare: null, remaining: "$12.34", resetsAt: null });
  });

  test("meter tone thresholds", () => {
    expect(meterTone(0.5)).toBe("ok");
    expect(meterTone(0.75)).toBe("warn");
    expect(meterTone(0.95)).toBe("danger");
  });

  test("awake machines count", () => {
    expect(countAwake({ active: 2, idle: 1, sleeping: 4, waking: 1 })).toBe(4);
  });
});
