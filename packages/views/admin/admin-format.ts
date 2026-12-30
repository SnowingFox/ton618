import type {
  AdminRange,
  BillingAccount,
  LedgerEntry,
  LedgerEntryType,
  MachineDisplayStatus,
  MachineMetricsRange,
  Percentiles,
} from "@ton618/core";
import { formatDuration } from "@ton618/ui";

// ---------------------------------------------------------------------------
// Money (integer micro-USD)
// ---------------------------------------------------------------------------

export const MICROS_PER_USD = 1_000_000;

const GROUPED = new Intl.NumberFormat("en-US", { maximumFractionDigits: 0 });

/**
 * Micro-USD to a dollar string with integer math, never floats:
 * `$1.23`, `$1,234.56`; below a cent it keeps four decimals (`$0.0042`), and below a
 * hundredth of a cent six (`$0.000042`). Negative values read `-$0.42`.
 */
export function formatMicros(micros: number | undefined | null): string {
  const m = Math.round(micros ?? 0);
  if (m === 0) return "$0.00";
  const sign = m < 0 ? "-" : "";
  const abs = Math.abs(m);
  if (abs >= 10_000) {
    const cents = Math.round(abs / 10_000);
    const dollars = Math.floor(cents / 100);
    const rest = String(cents % 100).padStart(2, "0");
    return `${sign}$${GROUPED.format(dollars)}.${rest}`;
  }
  if (abs >= 100) {
    const tenThousandths = Math.round(abs / 100);
    return `${sign}$0.${String(tenThousandths).padStart(4, "0")}`;
  }
  return `${sign}$0.${String(abs).padStart(6, "0")}`;
}

/** Whole dollars when the amount is round (`$20`, `$100`), otherwise `formatMicros`. */
export function formatMicrosShort(micros: number): string {
  if (micros !== 0 && micros % MICROS_PER_USD === 0) {
    const sign = micros < 0 ? "-" : "";
    return `${sign}$${GROUPED.format(Math.abs(micros) / MICROS_PER_USD)}`;
  }
  return formatMicros(micros);
}

export type AmountTone = "credit" | "debit" | "neutral";

export interface SignedAmount {
  text: string;
  tone: AmountTone;
}

/** `+$20.00` (credit) / `−$0.42` (debit, typographic minus) / `$0.00`. */
export function formatSignedMicros(micros: number): SignedAmount {
  if (micros > 0) return { text: `+${formatMicros(micros)}`, tone: "credit" };
  if (micros < 0) return { text: `−${formatMicros(-micros)}`, tone: "debit" };
  return { text: formatMicros(0), tone: "neutral" };
}

/** Ledger amount column: signed money, colored by direction. */
export function ledgerAmount(entry: Pick<LedgerEntry, "amountMicros">): SignedAmount {
  return formatSignedMicros(entry.amountMicros);
}

export const LEDGER_TYPE_LABEL: Record<LedgerEntryType, string> = {
  machine_time: "Machine time",
  sandbox_time: "Sandbox time",
  model_usage: "Model usage",
  topup: "Top-up",
  plan_change: "Plan change",
  plan_grant: "Plan credits",
  adjustment: "Adjustment",
  period_reset: "Period reset",
};

export function ledgerTypeLabel(type: string): string {
  return LEDGER_TYPE_LABEL[type as LedgerEntryType] ?? type;
}

export const LEDGER_SOURCE_LABEL: Record<string, string> = {
  included_minutes: "Included minutes",
  included_model: "Included model credits",
  balance: "Balance",
  external: "External",
  free: "Free models",
  unbilled: "Not billed",
};

/**
 * Parse a dollar amount typed by a person ("12", "$12.50", "1,000") into micros.
 * Returns null for anything that isn't a plain non-negative amount with at most six decimals.
 */
export function parseUsdToMicros(input: string): number | null {
  const typed = input.trim().replace(/^\$/, "");
  // A comma only between groups of three digits. "12,50" is twelve and a half in many languages, never 1,250.
  if (typed.includes(",") && !/^\d{1,3}(,\d{3})+(\.\d*)?$/.test(typed)) return null;
  const cleaned = typed.replace(/,/g, "");
  const match = /^(\d+)(?:\.(\d{0,6}))?$/.exec(cleaned);
  if (!match) return null;
  const whole = Number(match[1]);
  const frac = (match[2] ?? "").padEnd(6, "0");
  const micros = whole * MICROS_PER_USD + Number(frac);
  return Number.isSafeInteger(micros) ? micros : null;
}

/** Minimum "Other" top-up (any amount from $5). */
export const MIN_TOPUP_MICROS = 5 * MICROS_PER_USD;
export const TOPUP_PRESETS_MICROS = [20, 100, 500].map((usd) => usd * MICROS_PER_USD);

// ---------------------------------------------------------------------------
// Numbers, durations, bytes
// ---------------------------------------------------------------------------

export function formatCount(n: number | undefined | null): string {
  return GROUPED.format(Math.round(n ?? 0));
}

/** A 0..1 ratio as a percentage: `96.2%`, `100%`, `0%`. */
export function formatRatio(ratio: number | undefined | null, digits = 1): string {
  const r = Number.isFinite(ratio) ? (ratio as number) : 0;
  const pct = r * 100;
  if (pct === 0 || pct === 100) return `${pct}%`;
  return `${pct.toFixed(digits)}%`;
}

/**
 * Latency / short durations: `420ms` under a second, `4.2s` under ten seconds, then the
 * shared `formatDuration` (`12s`, `1m 5s`), so seconds are always shown.
 */
export function formatLatency(ms: number | undefined | null): string {
  if (ms === undefined || ms === null || !Number.isFinite(ms) || ms < 0) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 10_000) return `${(Math.floor(ms / 100) / 10).toFixed(1)}s`;
  return formatDuration(ms);
}

export interface PercentileTile {
  /** p50, the headline. */
  value: string;
  /** `p95 4.8s · 120 samples`. */
  detail: string;
  empty: boolean;
}

/** p50 headline plus p95 and sample count; `—` with "No samples" when count is 0. */
export function formatPercentileTile(p: Percentiles | undefined | null): PercentileTile {
  if (!p || p.count <= 0) return { value: "—", detail: "No samples", empty: true };
  return {
    value: formatLatency(p.p50),
    detail: `p95 ${formatLatency(p.p95)} · ${formatCount(p.count)} ${p.count === 1 ? "sample" : "samples"}`,
    empty: false,
  };
}

const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB"] as const;

/** Binary byte sizes with one decimal under 10: `512 MB`, `2.1 GB`, `0 B`. */
export function formatBytes(bytes: number | undefined | null): string {
  let n = Math.max(0, bytes ?? 0);
  let unit = 0;
  while (n >= 1024 && unit < BYTE_UNITS.length - 1) {
    n /= 1024;
    unit += 1;
  }
  const text = unit === 0 || n >= 10 ? String(Math.round(n)) : n.toFixed(1).replace(/\.0$/, "");
  return `${text} ${BYTE_UNITS[unit]}`;
}

export function formatMachineMinutes(minutes: number | undefined | null): string {
  return `${formatCount(minutes)} min`;
}

// ---------------------------------------------------------------------------
// Time buckets and labels
// ---------------------------------------------------------------------------

export type BucketGranularity = "minute" | "hour" | "day";

export function granularityForRange(range: AdminRange | MachineMetricsRange): BucketGranularity {
  switch (range) {
    case "1h":
      return "minute";
    case "24h":
      return "hour";
    default:
      return "day";
  }
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

/** Local-time axis label: `14:05` (minute), `14:00` (hour), `Dec 9` (day). */
export function formatBucketLabel(t: string | number | Date, granularity: BucketGranularity): string {
  const date = t instanceof Date ? t : new Date(t);
  if (Number.isNaN(date.getTime())) return "";
  switch (granularity) {
    case "minute":
      return `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
    case "hour":
      return `${pad2(date.getHours())}:00`;
    case "day":
      return `${MONTHS[date.getMonth()]} ${date.getDate()}`;
  }
}

/** Tooltip label for one bucket: `Dec 9, 14:00` for hours, `Dec 9` for days. */
export function formatBucketTitle(t: string | number | Date, granularity: BucketGranularity): string {
  if (granularity === "day") return formatBucketLabel(t, "day");
  return `${formatBucketLabel(t, "day")}, ${formatBucketLabel(t, granularity)}`;
}

/** Fixed-width timestamp for table cells: `Dec 9 14:02:33`. */
export function formatTimestamp(iso: string | undefined | null): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return `${MONTHS[date.getMonth()]} ${date.getDate()} ${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`;
}

/** Date-only label: `Jan 1, 2027`. */
export function formatDate(iso: string | undefined | null): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return `${MONTHS[date.getMonth()]} ${date.getDate()}, ${date.getFullYear()}`;
}

export const ADMIN_RANGES: readonly { id: AdminRange; label: string }[] = [
  { id: "24h", label: "24h" },
  { id: "7d", label: "7d" },
  { id: "30d", label: "30d" },
];

export const METRICS_RANGES: readonly { id: MachineMetricsRange; label: string }[] = [
  { id: "1h", label: "1h" },
  { id: "24h", label: "24h" },
];

// ---------------------------------------------------------------------------
// Credit sources (billing)
// ---------------------------------------------------------------------------

export interface CreditSource {
  key: "machine_minutes" | "model_credits" | "balance";
  label: string;
  /** Used share 0..1 for metered sources; null for the balance (no meter). */
  usedShare: number | null;
  used: string;
  remaining: string;
  total: string | null;
  /** When the allowance resets (period end); null for the balance (doesn't expire). */
  resetsAt: string | null;
}

function share(used: number, total: number): number {
  if (total <= 0) return used > 0 ? 1 : 0;
  return Math.min(1, Math.max(0, used / total));
}

export function creditSources(account: BillingAccount): CreditSource[] {
  const minutesLeft = Math.max(0, account.machineMinutesIncluded - account.machineMinutesUsed);
  const modelLeft = Math.max(0, account.modelMicrosIncluded - account.modelMicrosUsed);
  return [
    {
      key: "machine_minutes",
      label: "Included machine minutes",
      usedShare: share(account.machineMinutesUsed, account.machineMinutesIncluded),
      used: formatCount(account.machineMinutesUsed),
      remaining: formatMachineMinutes(minutesLeft),
      total: formatMachineMinutes(account.machineMinutesIncluded),
      resetsAt: account.periodEnd,
    },
    {
      key: "model_credits",
      label: "Included model credits",
      usedShare: share(account.modelMicrosUsed, account.modelMicrosIncluded),
      used: formatMicros(account.modelMicrosUsed),
      remaining: formatMicros(modelLeft),
      total: formatMicros(account.modelMicrosIncluded),
      resetsAt: account.periodEnd,
    },
    {
      key: "balance",
      label: "Purchased balance",
      usedShare: null,
      used: "",
      remaining: formatMicros(account.balanceMicros),
      total: null,
      resetsAt: null,
    },
  ];
}

/** Meter severity for a used share: calm under 75%, warning to 90%, then danger. */
export function meterTone(usedShare: number): "ok" | "warn" | "danger" {
  if (usedShare >= 0.9) return "danger";
  if (usedShare >= 0.75) return "warn";
  return "ok";
}

// ---------------------------------------------------------------------------
// Machines
// ---------------------------------------------------------------------------

export type MachineTone = "active" | "idle" | "busy" | "asleep" | "error";

export const MACHINE_STATUS_META: Record<MachineDisplayStatus, { label: string; tone: MachineTone }> = {
  starting: { label: "Starting", tone: "busy" },
  active: { label: "Active", tone: "active" },
  idle: { label: "Idle", tone: "idle" },
  saving: { label: "Saving", tone: "busy" },
  sleeping: { label: "Sleeping", tone: "asleep" },
  hibernated: { label: "Hibernated", tone: "asleep" },
  reclaimed: { label: "Reclaimed", tone: "asleep" },
  waking: { label: "Waking", tone: "busy" },
  error: { label: "Error", tone: "error" },
  deleting: { label: "Deleting", tone: "busy" },
};

export function machineStatusMeta(status: string): { label: string; tone: MachineTone } {
  return MACHINE_STATUS_META[status as MachineDisplayStatus] ?? { label: status, tone: "asleep" };
}

/** Machines that hold memory right now (count toward the plan's memory cap). */
export const AWAKE_STATUSES: readonly MachineDisplayStatus[] = ["starting", "waking", "active", "idle", "saving"];

export function countAwake(byStatus: Partial<Record<MachineDisplayStatus, number>>): number {
  return AWAKE_STATUSES.reduce((sum, s) => sum + (byStatus[s] ?? 0), 0);
}

/** A short id for dense tables: long generated ids keep their first 8 characters. */
export function shortId(id: string | undefined | null): string {
  if (!id) return "—";
  return id.length > 12 ? id.slice(0, 8) : id;
}
