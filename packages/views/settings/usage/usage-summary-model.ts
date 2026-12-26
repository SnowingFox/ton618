import type {
  UsageSummary,
  UsageSummaryBucket,
  UsageSummarySeries,
  UsageSummarySource,
} from "@ton618/core";

// ---------------------------------------------------------------------------
// Spend and tokens: source, metric and split selection
// ---------------------------------------------------------------------------

export type SpendMetric = "billed" | "estApi" | "tokens";
export type SpendSplit = "total" | "model" | "member" | "private";

export const SPEND_SOURCES: readonly { id: UsageSummarySource; label: string }[] = [
  { id: "all", label: "All sources" },
  { id: "ton618", label: "Billed by ton618" },
  { id: "own", label: "Own plans & keys" },
];

export const SPEND_SPLITS: readonly { id: SpendSplit; label: string }[] = [
  { id: "total", label: "Total" },
  { id: "model", label: "Models" },
  { id: "member", label: "Members" },
  { id: "private", label: "Private work" },
];

export function localTimeZone(): string | undefined {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined;
  } catch {
    return undefined;
  }
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// ---------------------------------------------------------------------------
// Chart series
// ---------------------------------------------------------------------------

export interface SpendChartSeries {
  key: string;
  label: string;
  color: string;
}

export interface SpendChartBucket {
  key: string;
  label: string;
  title: string;
  values: Record<string, number>;
}

/**
 * Categorical chart tokens, assigned by rank within one split. `--chart-1` (ink) leads; the
 * remainder ("Other") is the muted token so it never reads as a real series.
 */
const SERIES_TOKENS = [
  "var(--chart-1)",
  "var(--chart-6)",
  "var(--chart-2)",
  "var(--chart-4)",
  "var(--chart-7)",
  "var(--chart-3)",
] as const;
export const OTHER_COLOR = "var(--chart-other)";
export const MAX_SPLIT_SERIES = SERIES_TOKENS.length;

const METRIC_FIELD: Record<SpendMetric, "billed" | "estApi" | "tokens"> = {
  billed: "billed",
  estApi: "estApi",
  tokens: "tokens",
};

function metricTotal(s: UsageSummarySeries, metric: SpendMetric): number {
  return metric === "billed"
    ? s.totals.billedMicros
    : metric === "estApi"
      ? s.totals.estApiMicros
      : s.totals.tokens;
}

export function bucketMetric(
  b: UsageSummary["buckets"][number],
  metric: SpendMetric,
): number {
  return metric === "billed" ? b.billedMicros : metric === "estApi" ? b.estApiMicros : b.tokens;
}

function bucketLabels(
  start: string,
  bucket: UsageSummaryBucket,
): { label: string; title: string } {
  const d = new Date(start);
  const day = `${MONTHS[d.getMonth()]} ${d.getDate()}`;
  if (bucket === "day") return { label: day, title: day };
  const hh = String(d.getHours()).padStart(2, "0");
  return { label: d.getHours() === 0 ? day : `${hh}:00`, title: `${day}, ${hh}:00` };
}

/**
 * Stacked chart data for one metric and split. Series with nothing for the metric are dropped;
 * past MAX_SPLIT_SERIES the smallest are folded into "Other". `empty` is true when the split
 * has no series for the metric (the toggle shows an honest empty state).
 */
export function buildSpendChart(
  summary: UsageSummary,
  metric: SpendMetric,
  split: SpendSplit,
): { series: SpendChartSeries[]; buckets: SpendChartBucket[]; empty: boolean } {
  const field = METRIC_FIELD[metric];
  const base = summary.buckets.map((b) => ({
    key: b.start,
    ...bucketLabels(b.start, summary.bucket),
    values: {} as Record<string, number>,
  }));

  if (split === "total") {
    for (const [i, b] of summary.buckets.entries()) base[i]!.values.total = bucketMetric(b, metric);
    const empty = summary.buckets.every((b) => bucketMetric(b, metric) <= 0);
    return {
      series: [{ key: "total", label: "Total", color: SERIES_TOKENS[0] }],
      buckets: base,
      empty,
    };
  }

  const all = summary.splits[split]
    .filter((s) => metricTotal(s, metric) > 0)
    .sort((a, b) => metricTotal(b, metric) - metricTotal(a, metric) || a.key.localeCompare(b.key));
  if (all.length === 0) return { series: [], buckets: base, empty: true };

  const overflow = all.length > MAX_SPLIT_SERIES;
  const head = overflow ? all.slice(0, MAX_SPLIT_SERIES - 1) : all;
  const tail = overflow ? all.slice(MAX_SPLIT_SERIES - 1) : [];
  const series: SpendChartSeries[] = head.map((s, i) => ({
    key: s.key,
    label: s.label || s.key,
    color: SERIES_TOKENS[i]!,
  }));
  if (tail.length > 0) {
    series.push({ key: "__other", label: `Other (${tail.length})`, color: OTHER_COLOR });
  }
  for (const [i, bucket] of base.entries()) {
    for (const s of head) bucket.values[s.key] = s[field][i] ?? 0;
    if (tail.length > 0) {
      bucket.values.__other = tail.reduce((sum, s) => sum + (s[field][i] ?? 0), 0);
    }
  }
  return { series, buckets: base, empty: false };
}

/** Title above the chart: `Billed by ton618 per hour, by model`. */
export function chartCaption(
  metric: SpendMetric,
  split: SpendSplit,
  bucket: UsageSummaryBucket,
): string {
  const what =
    metric === "billed" ? "Billed by ton618" : metric === "estApi" ? "Est. API value" : "Tokens";
  const per = bucket === "hour" ? "per hour" : "per day";
  const by =
    split === "total"
      ? ""
      : split === "model"
        ? ", by model"
        : split === "member"
          ? ", by member"
          : ", private vs project work";
  return `${what} ${per}${by}`;
}

/** Honest empty-state copy for a split/metric with no data. */
export function emptySplitLabel(metric: SpendMetric, split: SpendSplit): string {
  if (metric === "billed") {
    return split === "total"
      ? "Nothing was billed to workspace credits in this range."
      : "Nothing billed to workspace credits to split in this range.";
  }
  if (metric === "estApi") {
    return "No priced usage on your own plans and keys in this range.";
  }
  return "No tokens in this range.";
}

// ---------------------------------------------------------------------------
// Number formatting
// ---------------------------------------------------------------------------

/** Micro-USD for big numbers: `$16.16`, `$1,234`, `$0` (never "<$0.01" noise on the cards). */
export function formatMicrosCompact(micros: number | undefined): string {
  const m = Math.max(0, Math.round(micros ?? 0));
  if (m === 0) return "$0";
  const usd = m / 1_000_000;
  if (usd < 0.01) return "<$0.01";
  if (usd < 1000) return `$${usd.toFixed(2)}`;
  return `$${Math.round(usd).toLocaleString("en-US")}`;
}

/** What models cost: `$412.60`. */
export const formatCost = (usd: number | undefined): string => formatMicrosCompact((usd ?? 0) * 1e6);

/** Axis ticks: `$16`, `$0.50`, `$1.2K`. */
export function formatMicrosAxis(micros: number): string {
  const usd = micros / 1_000_000;
  if (usd === 0) return "$0";
  if (usd >= 1000) return `$${trimNum(usd / 1000)}K`;
  if (usd >= 10) return `$${Math.round(usd)}`;
  if (usd >= 1) return `$${trimNum(usd)}`;
  return `$${usd.toFixed(usd >= 0.1 ? 2 : 3).replace(/0+$/, "").replace(/\.$/, "")}`;
}

function trimNum(v: number): string {
  return v.toFixed(1).replace(/\.0$/, "");
}

/** Allowance card numbers: `$3.84` / `$20` / `29,328`. */
export function formatAllowance(value: number, unit: "micros" | "minutes"): string {
  if (unit === "minutes") return Math.max(0, Math.round(value)).toLocaleString("en-US");
  const m = Math.max(0, Math.round(value));
  if (m > 0 && m < 10_000) return "<$0.01";
  if (m % 1_000_000 === 0) return `$${(m / 1_000_000).toLocaleString("en-US")}`;
  return `$${(m / 1_000_000).toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}
