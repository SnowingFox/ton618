import type {
  Outcome,
  OutcomeDefinition,
  OutcomeDirection,
  OutcomeReading,
  OutcomeStatus,
} from "@ton618/core";

/** The board's main filter (Devin's four stages); paused and stopped fold into them. */
export type OutcomeStage = "scoping" | "awaiting_approval" | "running" | "completed";

export const OUTCOME_STAGES: readonly { id: OutcomeStage | "all"; label: string }[] = [
  { id: "all", label: "All" },
  { id: "scoping", label: "Scoping" },
  { id: "awaiting_approval", label: "Awaiting approval" },
  { id: "running", label: "Running" },
  { id: "completed", label: "Completed" },
];

export function outcomeStage(status: OutcomeStatus): OutcomeStage | null {
  switch (status) {
    case "proposed":
    case "scoping":
      return "scoping";
    case "awaiting_approval":
      return "awaiting_approval";
    case "running":
    case "met_monitoring":
    case "paused_budget":
    case "paused":
      return "running";
    case "completed":
    case "stopped":
      return "completed";
    default:
      return null;
  }
}

export interface OutcomeStatusMeta {
  label: string;
  /** neutral | active | attention | done: drives the dot, never a fill. */
  tone: "neutral" | "active" | "attention" | "done" | "muted";
}

export function outcomeStatusMeta(status: OutcomeStatus): OutcomeStatusMeta {
  switch (status) {
    case "proposed":
      return { label: "Proposed", tone: "neutral" };
    case "scoping":
      return { label: "Scoping", tone: "neutral" };
    case "awaiting_approval":
      return { label: "Awaiting approval", tone: "attention" };
    case "running":
      return { label: "Running", tone: "active" };
    case "met_monitoring":
      return { label: "Target met", tone: "done" };
    case "paused_budget":
      return { label: "Paused · budget", tone: "attention" };
    case "paused":
      return { label: "Paused", tone: "muted" };
    case "completed":
      return { label: "Completed", tone: "done" };
    case "stopped":
      return { label: "Stopped", tone: "muted" };
    case "dismissed":
      return { label: "Dismissed", tone: "muted" };
    default:
      return { label: String(status), tone: "neutral" };
  }
}

/** The goal kind as a chip label: one-time (reach it, then complete) or ongoing (hold it). */
export function outcomeKindLabel(kind: Outcome["kind"] | string | undefined): "One-time" | "Ongoing" {
  return kind === "ongoing" ? "Ongoing" : "One-time";
}

/** Whether the owner has something to decide on this outcome. */
export function outcomeNeedsYou(outcome: Outcome): boolean {
  return (
    outcome.status === "proposed" ||
    outcome.status === "awaiting_approval" ||
    outcome.status === "paused_budget" ||
    Boolean(outcome.budget.pendingRequest) ||
    Boolean(outcome.pendingPlan) ||
    Boolean(outcome.pendingCompletion) ||
    Boolean(outcome.pendingDefinition)
  );
}

/* -------------------------------------------------------------------------- */
/* Measurement definition (TON-192)                                           */
/* -------------------------------------------------------------------------- */

const STAT_LABEL: Record<string, string> = {
  p50: "p50",
  p90: "p90",
  p95: "p95",
  p99: "p99",
  mean: "Mean",
  count: "Count",
  sum: "Sum",
  rate: "Rate",
  value: "Value",
};

/** "rolling 14 days", "calendar week", "point in time". */
export function formatDefinitionWindow(w: OutcomeDefinition["window"]): string {
  switch (w.kind) {
    case "rolling":
      return `rolling ${w.days} ${w.days === 1 ? "day" : "days"}`;
    case "calendar":
      return `calendar ${w.period}`;
    default:
      return "point in time";
  }
}

/**
 * The definition as one quiet line: "p90 · rolling 14 days · merged MRs that ran typecheck ·
 * n ≥ 100". The source and the command are shown separately (they run long).
 */
export function formatDefinitionLine(def: OutcomeDefinition | null | undefined): string {
  if (!def) return "";
  const parts = [STAT_LABEL[def.statistic] ?? def.statistic, formatDefinitionWindow(def.window)];
  if (def.population) parts.push(def.population);
  if (def.minSample) parts.push(`n ≥ ${def.minSample.toLocaleString("en-US")}`);
  return parts.join(" · ");
}

/** The current definition version (1 for outcomes from before versions). */
export function definitionVersion(outcome: Pick<Outcome, "definitionVersion">): number {
  return outcome.definitionVersion ?? 1;
}

/**
 * A reading counts toward the line, the change and the status when it conforms (or predates
 * definitions) and was measured under the current version. Off-definition readings and readings
 * from older versions stay in Activity.
 */
export function readingCounts(r: OutcomeReading, version: number): boolean {
  return r.conformance !== "off" && (r.definitionVersion == null || r.definitionVersion === version);
}

/** "Dec 3 – Dec 17 · n=360"; "window not recorded" for a reading from before definitions. */
export function formatReadingWindow(r: OutcomeReading): string {
  const parts: string[] = [];
  if (r.windowStart && r.windowEnd) parts.push(`${formatShortDate(r.windowStart)} – ${formatShortDate(r.windowEnd)}`);
  if (r.sampleSize != null) parts.push(`n=${r.sampleSize.toLocaleString("en-US")}`);
  if (parts.length === 0) return r.conformance === "unknown" ? "window not recorded" : "";
  return parts.join(" · ");
}

const PERCENT_UNITS = new Set(["%", "pct", "percent"]);

function isPercentUnit(unit: string | undefined): boolean {
  return PERCENT_UNITS.has((unit ?? "").trim().toLowerCase());
}

/** Units that read as a count (no decimals, no unit suffix after the number). */
const COUNT_UNITS = new Set(["", "count", "tests", "bugs", "issues", "items", "prs", "alerts", "errors"]);

export function isCountUnit(unit: string | undefined): boolean {
  return COUNT_UNITS.has((unit ?? "").trim().toLowerCase());
}

/** A metric number: integers plain, else at most 1 decimal below 100 and 2 below 1. */
export function formatMetricNumber(value: number): string {
  if (!Number.isFinite(value)) return "–";
  const abs = Math.abs(value);
  if (Number.isInteger(value) || abs >= 100) {
    return Math.round(value).toLocaleString("en-US");
  }
  if (abs < 1) return trimZeros(value.toFixed(2));
  return trimZeros(value.toFixed(1));
}

function trimZeros(s: string): string {
  return s.includes(".") ? s.replace(/\.?0+$/, "") : s;
}

/** "7.9 min", "96%", "412 ms", "14" (count units drop the suffix). */
export function formatMetricValue(value: number | null | undefined, unit?: string): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return "–";
  const n = formatMetricNumber(value);
  const u = (unit ?? "").trim();
  if (!u || isCountUnit(u)) return n;
  if (isPercentUnit(u)) return `${n}%`;
  if (u === "$" || u.toLowerCase() === "usd") return `$${n}`;
  return `${n} ${u}`;
}

/** Unit suffix shown beside the big number ("min", "%"), or "" for counts. */
export function metricUnitSuffix(unit?: string): string {
  const u = (unit ?? "").trim();
  if (!u || isCountUnit(u)) return "";
  if (isPercentUnit(u)) return "%";
  return u;
}

/** Moving this way is progress. */
export function isTowardTarget(change: number, direction: OutcomeDirection): boolean {
  if (change === 0) return false;
  return direction === "lower" ? change < 0 : change > 0;
}

/** "↓ 1.2 this week", "↑ 3 pp this week"; null when there is no change to show. */
export function formatWeekChange(
  change: number | null | undefined,
  unit?: string,
): { arrow: "↑" | "↓"; text: string } | null {
  if (change === null || change === undefined || !Number.isFinite(change) || change === 0) {
    return null;
  }
  const abs = formatMetricNumber(Math.abs(change));
  const suffix = isPercentUnit(unit) ? " pp" : "";
  return { arrow: change < 0 ? "↓" : "↑", text: `${abs}${suffix} this week` };
}

/** 0..1 of the way from baseline to target (null when either is missing or they are equal). */
export function outcomeProgress(
  baseline: number | null | undefined,
  target: number | null | undefined,
  current: number | null | undefined,
): number | null {
  if (baseline == null || target == null || current == null) return null;
  const span = target - baseline;
  if (span === 0) return null;
  return Math.max(0, Math.min(1, (current - baseline) / span));
}

/** Target reached (or beaten) by the current value. */
export function isTargetMet(outcome: Pick<Outcome, "direction" | "target" | "current">): boolean {
  if (outcome.target == null || outcome.current == null) return false;
  return outcome.direction === "lower"
    ? outcome.current <= outcome.target
    : outcome.current >= outcome.target;
}

export function formatUsd(amount: number | null | undefined, opts?: { cents?: boolean }): string {
  if (amount === null || amount === undefined || !Number.isFinite(amount)) return "$0";
  const cents = opts?.cents ?? (amount > 0 && amount < 10 && !Number.isInteger(amount));
  if (cents) return `$${amount.toFixed(2)}`;
  return `$${Math.round(amount).toLocaleString("en-US")}`;
}

/** "$240 + $8/mo", "$240", "$8/wk". */
export function formatBudgetShape(
  oneTimeUsd: number,
  recurringUsd?: number,
  period?: string,
): string {
  const parts: string[] = [];
  if (oneTimeUsd > 0) parts.push(formatUsd(oneTimeUsd));
  if (recurringUsd && recurringUsd > 0) {
    parts.push(`${formatUsd(recurringUsd)}/${period === "weekly" ? "wk" : "mo"}`);
  }
  return parts.length > 0 ? parts.join(" + ") : "$0";
}

/**
 * The budget as one phrase everywhere (TON-179 wording, never "left"): "spent $48 of $40". The
 * amounts are whole dollars except small cents ("spent $0.40 of $70"). over = spent past the total.
 */
export function formatBudgetSpent(budget: Pick<Outcome["budget"], "spentUsd" | "totalUsd">): { text: string; over: boolean } {
  const spent = formatUsd(budget.spentUsd, { cents: budget.spentUsd > 0 && budget.spentUsd < 1 });
  return { text: `spent ${spent} of ${formatUsd(budget.totalUsd)}`, over: budget.spentUsd > budget.totalUsd };
}

/** Fraction of the budget still available (0..1). */
export function budgetLeftFraction(budget: Outcome["budget"]): number {
  if (!budget.totalUsd || budget.totalUsd <= 0) return 0;
  return Math.max(0, Math.min(1, budget.leftUsd / budget.totalUsd));
}

/** Budget is low (heads-up at 80% spent) or out. */
export function budgetLevel(budget: Outcome["budget"]): "ok" | "low" | "out" | "none" {
  if (!budget.approved || budget.totalUsd <= 0) return "none";
  if (budget.leftUsd <= 0) return "out";
  if (budget.spentUsd >= budget.totalUsd * 0.8) return "low";
  return "ok";
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "Dec 14" (no year: boards show recent weeks). */
export function formatShortDate(iso: string | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return `${MONTHS[d.getMonth()]} ${d.getDate()}`;
}

/** Readings sorted oldest first, invalid values dropped. */
export function sortedReadings(readings: readonly OutcomeReading[]): OutcomeReading[] {
  return readings
    .filter((r) => Number.isFinite(r.value) && !Number.isNaN(Date.parse(r.measuredAt)))
    .slice()
    .sort((a, b) => Date.parse(a.measuredAt) - Date.parse(b.measuredAt));
}

/** Bars for count metrics read in whole numbers; lines for everything continuous. */
export function chartKindFor(outcome: Pick<Outcome, "unit" | "readings">): "line" | "bars" {
  if (!isCountUnit(outcome.unit)) return "line";
  const values = outcome.readings.map((r) => r.value);
  return values.length > 0 && values.length <= 24 && values.every((v) => Number.isInteger(v))
    ? "bars"
    : "line";
}

/**
 * The chart's y range. Bars start at 0 (their length is the value). Lines fit the readings,
 * the target and the baseline with a little headroom, so a move from 7.9 to 5.9 reads as the
 * real change it is instead of a flat line near the top.
 */
export function chartRange(
  values: readonly number[],
  target: number | null | undefined,
  baseline?: number | null,
  kind: "line" | "bars" = "line",
): { min: number; max: number } {
  const all = [...values];
  if (target != null && Number.isFinite(target)) all.push(target);
  if (baseline != null && Number.isFinite(baseline)) all.push(baseline);
  if (all.length === 0) return { min: 0, max: 1 };
  let max = Math.max(...all);
  let min = Math.min(...all);
  if (kind === "bars") {
    min = Math.min(0, min);
    return { min, max: max + (max - min) * 0.08 || 1 };
  }
  if (max === min) {
    const pad = Math.abs(max) * 0.1 || 1;
    return { min: min - pad, max: max + pad };
  }
  const pad = (max - min) * 0.18;
  min -= pad;
  max += pad;
  if (Math.min(...all) >= 0) min = Math.max(0, min);
  return { min, max };
}

/** Captain's open outcome first, then by status and recency. */
export function sortOutcomes(list: readonly Outcome[]): Outcome[] {
  const rank = (o: Outcome) => {
    if (outcomeNeedsYou(o)) return 0;
    switch (outcomeStage(o.status)) {
      case "running":
        return 1;
      case "awaiting_approval":
        return 2;
      case "scoping":
        return 3;
      default:
        return 4;
    }
  };
  return list.slice().sort((a, b) => {
    const r = rank(a) - rank(b);
    if (r !== 0) return r;
    return Date.parse(b.updatedAt) - Date.parse(a.updatedAt);
  });
}

/* -------------------------------------------------------------------------- */
/* Date range (one calm control: 7D · 30D · 90D · All, plus Since tracking start) */
/* -------------------------------------------------------------------------- */

export type OutcomeRange = "7d" | "30d" | "90d" | "all" | "tracking";

export const OUTCOME_RANGE_KEY = "ton618.outcomes.range";

const RANGE_DAYS: Record<"7d" | "30d" | "90d", number> = { "7d": 7, "30d": 30, "90d": 90 };

export function isOutcomeRange(v: unknown): v is OutcomeRange {
  return v === "7d" || v === "30d" || v === "90d" || v === "all" || v === "tracking";
}

/** The range start (ms), or null for All. "tracking" starts at the tracking start. */
export function rangeStartMs(range: OutcomeRange, nowMs: number, trackingStartMs?: number | null): number | null {
  if (range === "all") return null;
  if (range === "tracking") return trackingStartMs ?? null;
  return nowMs - RANGE_DAYS[range] * 86_400_000;
}

/** Offer "Since tracking start" only when it is shorter than 30 days back (else 30D covers it). */
export function rangeOptions(trackingStartMs: number | null | undefined, nowMs: number): { id: OutcomeRange; label: string }[] {
  const base: { id: OutcomeRange; label: string }[] = [
    { id: "7d", label: "7D" },
    { id: "30d", label: "30D" },
    { id: "90d", label: "90D" },
    { id: "all", label: "All" },
  ];
  if (trackingStartMs && nowMs - trackingStartMs < 30 * 86_400_000 && nowMs - trackingStartMs > 7 * 86_400_000) {
    base.splice(1, 0, { id: "tracking", label: "Since start" });
  }
  return base;
}

/** Readings inside the range (oldest first). */
export function readingsInRange(
  readings: readonly OutcomeReading[],
  range: OutcomeRange,
  nowMs: number,
  trackingStartMs?: number | null,
): OutcomeReading[] {
  const from = rangeStartMs(range, nowMs, trackingStartMs);
  const sorted = sortedReadings(readings);
  return from === null ? sorted : sorted.filter((r) => Date.parse(r.measuredAt) >= from);
}

/**
 * Change across the range: last - first reading inside it (null with fewer than 2). Pass the
 * outcome's definition version to count only the readings that count (TON-192).
 */
export function periodChange(readings: readonly OutcomeReading[], version?: number): number | null {
  const list = version == null ? readings : readings.filter((r) => readingCounts(r, version));
  if (list.length < 2) return null;
  const d = list[list.length - 1]!.value - list[0]!.value;
  return Math.round(d * 1000) / 1000;
}

export function rangeLabel(range: OutcomeRange): string {
  switch (range) {
    case "7d":
      return "this week";
    case "30d":
      return "in 30 days";
    case "90d":
      return "in 90 days";
    case "tracking":
      return "since start";
    default:
      return "overall";
  }
}

/** The change to show: the period delta, as "↓ 1.2 in 30 days" (pp for percentages). */
export function formatPeriodChange(
  change: number | null | undefined,
  unit: string | undefined,
  range: OutcomeRange,
): { arrow: "↑" | "↓"; text: string } | null {
  if (change === null || change === undefined || !Number.isFinite(change) || change === 0) return null;
  const abs = formatMetricNumber(Math.abs(change));
  const suffix = isPercentUnit(unit) ? " pp" : "";
  return { arrow: change < 0 ? "↓" : "↑", text: `${abs}${suffix} ${rangeLabel(range)}` };
}

export function readStoredRange(fallback: OutcomeRange = "30d"): OutcomeRange {
  try {
    const v = typeof window !== "undefined" ? window.localStorage.getItem(OUTCOME_RANGE_KEY) : null;
    return isOutcomeRange(v) ? v : fallback;
  } catch {
    return fallback;
  }
}

export function storeRange(range: OutcomeRange): void {
  try {
    window.localStorage.setItem(OUTCOME_RANGE_KEY, range);
  } catch {
    // storage unavailable: the choice lasts for this view only
  }
}
