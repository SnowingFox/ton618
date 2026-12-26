import type { UsageDailyPoint, UsageQuery, UsageTotals } from "@ton618/core";

// ---------------------------------------------------------------------------
// Range selection
// ---------------------------------------------------------------------------

export type PresetRange = "24h" | "7d" | "30d" | "90d" | "1y";

export const RANGE_PRESETS: readonly { id: PresetRange; label: string }[] = [
  { id: "24h", label: "24h" },
  { id: "7d", label: "7d" },
  { id: "30d", label: "30d" },
  { id: "90d", label: "90d" },
  { id: "1y", label: "1y" },
];

export interface UsageRangeState {
  range: PresetRange | "custom";
  /** Local calendar day, YYYY-MM-DD (custom only). */
  from?: string;
  /** Local calendar day, YYYY-MM-DD (custom only). */
  to?: string;
}

export function toLocalISODate(date: Date): string {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, "0");
  const d = String(date.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

/** Strictly parse YYYY-MM-DD as a local date (rejects overflow like 2026-02-31). */
export function parseLocalISODate(value: string | undefined): Date | undefined {
  if (!value) return undefined;
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!match) return undefined;
  const y = Number(match[1]);
  const m = Number(match[2]);
  const d = Number(match[3]);
  const date = new Date(y, m - 1, d);
  if (date.getFullYear() !== y || date.getMonth() !== m - 1 || date.getDate() !== d) {
    return undefined;
  }
  return date;
}

/** Order two YYYY-MM-DD days so `from <= to`. */
export function orderDays(a: string, b: string): { from: string; to: string } {
  return a <= b ? { from: a, to: b } : { from: b, to: a };
}

/** Local-day bounds as RFC3339 instants, so a custom range covers whole local days. */
export function localDayBounds(from: string, to: string): { from: string; to: string } | undefined {
  const ordered = orderDays(from, to);
  const start = parseLocalISODate(ordered.from);
  const end = parseLocalISODate(ordered.to);
  if (!start || !end) return undefined;
  const endOfDay = new Date(end.getFullYear(), end.getMonth(), end.getDate(), 23, 59, 59, 999);
  return { from: start.toISOString(), to: endOfDay.toISOString() };
}

const DAY_MS = 86_400_000;
/** The server sums up at most 400 days. */
const MOST_DAYS = 365;

/** Days of one's own choice, the last year of them when there are more. */
export function customRange(a: string, b: string): UsageRangeState {
  const { from, to } = orderDays(a, b);
  const last = parseLocalISODate(to)!;
  const first = toLocalISODate(new Date(last.getFullYear(), last.getMonth(), last.getDate() - (MOST_DAYS - 1)));
  return { range: "custom", from: from < first ? first : from, to };
}

/** The range as moments, whole hours for one that moves on. Every request of the page asks for the same ones. */
export function rangeBounds(state: UsageRangeState, at = new Date()): { from: string; to: string } {
  const custom = state.range === "custom" && state.from && state.to ? localDayBounds(state.from, state.to) : undefined;
  if (custom) return custom;
  const hour = new Date(at);
  hour.setMinutes(0, 0, 0);
  const to = hour.getTime() + 3_600_000;
  const days = { "24h": 1, "7d": 7, "30d": 30, "90d": 90, "1y": MOST_DAYS, custom: 30 }[state.range];
  return { from: new Date(to - days * DAY_MS).toISOString(), to: new Date(to).toISOString() };
}

export function buildUsageQuery(state: UsageRangeState, harness: string, limit: number): UsageQuery {
  return { harness: harness as UsageQuery["harness"], limit, range: "custom", ...rangeBounds(state) };
}

const SHORT_DATE = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });
const SHORT_DATE_YEAR = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  year: "numeric",
});

export function formatDay(value: string, now = new Date()): string {
  const date = parseLocalISODate(value);
  if (!date) return value;
  return (date.getFullYear() === now.getFullYear() ? SHORT_DATE : SHORT_DATE_YEAR).format(date);
}

// ---------------------------------------------------------------------------
// Calendar month grid (date range picker)
// ---------------------------------------------------------------------------

export interface CalendarCell {
  iso: string;
  inMonth: boolean;
}

/** Sunday-first 6-or-fewer week grid for (year, month0), padded with adjacent days. */
export function buildMonthGrid(year: number, month0: number): CalendarCell[] {
  const first = new Date(year, month0, 1);
  const daysInMonth = new Date(year, month0 + 1, 0).getDate();
  const cells: CalendarCell[] = [];
  for (let i = first.getDay(); i > 0; i--) {
    cells.push({ iso: toLocalISODate(new Date(year, month0, 1 - i)), inMonth: false });
  }
  for (let d = 1; d <= daysInMonth; d++) {
    cells.push({ iso: toLocalISODate(new Date(year, month0, d)), inMonth: true });
  }
  let pad = 1;
  while (cells.length % 7 !== 0) {
    cells.push({ iso: toLocalISODate(new Date(year, month0 + 1, pad++)), inMonth: false });
  }
  return cells;
}

export function shiftMonth(year: number, month0: number, delta: number): { year: number; month0: number } {
  const date = new Date(year, month0 + delta, 1);
  return { year: date.getFullYear(), month0: date.getMonth() };
}

// ---------------------------------------------------------------------------
// Budget
// ---------------------------------------------------------------------------

export function monthBounds(now = new Date()): { from: string; to: string; label: string } {
  const start = new Date(now.getFullYear(), now.getMonth(), 1);
  const end = new Date(now.getFullYear(), now.getMonth() + 1, 0, 23, 59, 59, 999);
  return {
    from: start.toISOString(),
    to: end.toISOString(),
    label: start.toLocaleDateString(undefined, { month: "long" }),
  };
}

export interface BudgetStatus {
  percent: number;
  remaining: number;
  projected: number;
  level: "ok" | "warn" | "over";
}

/**
 * Spend vs monthly budget, plus a straight-line month-end projection.
 * `warn` once 80% is used or the projection overshoots.
 */
export function budgetStatus(
  spentUsd: number,
  budgetUsd: number,
  now = new Date(),
): BudgetStatus {
  const spent = Math.max(0, spentUsd || 0);
  const daysInMonth = new Date(now.getFullYear(), now.getMonth() + 1, 0).getDate();
  const elapsedDays = Math.max(
    1,
    now.getDate() - 1 + (now.getHours() * 60 + now.getMinutes()) / (24 * 60),
  );
  const projected = (spent / elapsedDays) * daysInMonth;
  if (!(budgetUsd > 0)) {
    return { percent: 0, remaining: 0, projected, level: "ok" };
  }
  const percent = (spent / budgetUsd) * 100;
  const level: BudgetStatus["level"] =
    spent > budgetUsd ? "over" : percent >= 80 || projected > budgetUsd ? "warn" : "ok";
  return { percent, remaining: Math.max(0, budgetUsd - spent), projected, level };
}

export function parseBudgetInput(raw: string): number | null {
  const cleaned = raw.replace(/[$,\s]/g, "");
  if (!cleaned) return null;
  const value = Number(cleaned);
  if (!Number.isFinite(value) || value <= 0) return null;
  return Math.round(value * 100) / 100;
}

// ---------------------------------------------------------------------------
// Derived metrics
// ---------------------------------------------------------------------------

/** Share of prompt tokens served from cache. */
export function cacheHitRate(totals: Pick<UsageTotals, "inputTokens" | "cacheReadTokens" | "cacheWriteTokens">): number {
  const prompt = totals.inputTokens + totals.cacheReadTokens + totals.cacheWriteTokens;
  if (prompt <= 0) return 0;
  return totals.cacheReadTokens / prompt;
}

export interface MixSegment {
  key: "input" | "output" | "cacheRead" | "cacheWrite" | "reasoning";
  label: string;
  value: number;
  share: number;
}

export function tokenMix(totals: UsageTotals): MixSegment[] {
  const raw: Omit<MixSegment, "share">[] = [
    { key: "cacheRead", label: "Cache read", value: totals.cacheReadTokens },
    { key: "input", label: "Input", value: totals.inputTokens },
    { key: "output", label: "Output", value: totals.outputTokens },
    { key: "cacheWrite", label: "Cache write", value: totals.cacheWriteTokens },
    { key: "reasoning", label: "Reasoning", value: totals.reasoningTokens },
  ];
  const sum = raw.reduce((acc, s) => acc + Math.max(0, s.value), 0);
  return raw.map((s) => ({ ...s, share: sum > 0 ? Math.max(0, s.value) / sum : 0 }));
}

const MAX_SERIES_DAYS = 400;

/** Minimum days shown on the daily axis for each preset. */
const PRESET_SPAN_DAYS: Record<PresetRange, number> = {
  "24h": 2,
  "7d": 7,
  "30d": 30,
  "90d": 90,
  "1y": 365,
};

function addDays(day: string, delta: number): string | undefined {
  const date = parseLocalISODate(day);
  if (!date) return undefined;
  return toLocalISODate(new Date(date.getFullYear(), date.getMonth(), date.getDate() + delta));
}

function daysBetween(from: string, to: string): number {
  const a = parseLocalISODate(from);
  const b = parseLocalISODate(to);
  if (!a || !b) return 0;
  return Math.round((b.getTime() - a.getTime()) / DAY_MS);
}

function emptyDay(day: string): UsageDailyPoint {
  return {
    day,
    totalTokens: 0,
    inputTokens: 0,
    outputTokens: 0,
    cacheTokens: 0,
    costUsd: 0,
    turns: 0,
    intensity: 0,
  };
}

/**
 * A gap-free daily series for the chart. The server only returns days with usage (and buckets
 * by its own day boundary), so the axis is anchored on the data: it keeps every returned day,
 * fills missing days with zeros and widens to the selected range's span. Custom ranges use
 * their own from/to.
 */
export function fillDailySeries(
  daily: readonly UsageDailyPoint[],
  state: UsageRangeState,
  today: string = toLocalISODate(new Date()),
): UsageDailyPoint[] {
  const byDay = new Map<string, UsageDailyPoint>();
  for (const p of daily) {
    if (parseLocalISODate(p.day)) byDay.set(p.day, p);
  }
  const days = [...byDay.keys()].sort();

  let from: string | undefined;
  let to: string | undefined;
  if (state.range === "custom" && state.from && state.to) {
    const ordered = orderDays(state.from, state.to);
    from = days[0] && days[0] < ordered.from ? days[0] : ordered.from;
    to = days.at(-1) && days.at(-1)! > ordered.to ? days.at(-1) : ordered.to;
  } else {
    const preset: PresetRange = state.range === "custom" ? "30d" : state.range;
    to = days.at(-1) ?? today;
    const spanStart = addDays(to, -(PRESET_SPAN_DAYS[preset] - 1));
    from = days[0] && spanStart && days[0] < spanStart ? days[0] : spanStart;
  }
  if (!from || !to || from > to) return days.map((d) => byDay.get(d)!);

  // Very long "All" histories: keep the most recent window.
  if (daysBetween(from, to) >= MAX_SERIES_DAYS) {
    from = addDays(to, -(MAX_SERIES_DAYS - 1)) ?? from;
  }

  const out: UsageDailyPoint[] = [];
  for (let day: string | undefined = from; day && day <= to; day = addDays(day, 1)) {
    out.push(byDay.get(day) ?? emptyDay(day));
  }
  return out;
}

export function formatTokenCount(count: number | undefined): string {
  const n = count ?? 0;
  if (n >= 1_000_000_000) return `${trim(n / 1_000_000_000)}B`;
  if (n >= 1_000_000) return `${trim(n / 1_000_000)}M`;
  if (n >= 1_000) return `${trim(n / 1_000)}K`;
  return String(Math.round(n));
}

function trim(value: number): string {
  return value >= 100 ? value.toFixed(0) : value >= 10 ? value.toFixed(1).replace(/\.0$/, "") : value.toFixed(2).replace(/\.?0+$/, "");
}

export function formatUsd(value: number | undefined): string {
  const n = value ?? 0;
  if (n === 0) return "$0";
  if (n < 0.01) return "<$0.01";
  if (n < 100) return `$${n.toFixed(2)}`;
  return `$${n.toLocaleString(undefined, { maximumFractionDigits: 0 })}`;
}

/** Running time as a total says no seconds: "1h 5m", "12m", and "40s" only below a minute. */
export function formatRunningTime(seconds: number): string {
  if (seconds < 60) return `${Math.max(0, Math.round(seconds))}s`;
  const minutes = Math.floor(seconds / 60);
  return [minutes >= 60 && `${Math.floor(minutes / 60).toLocaleString("en-US")}h`, minutes % 60 > 0 && `${minutes % 60}m`].filter(Boolean).join(" ");
}
