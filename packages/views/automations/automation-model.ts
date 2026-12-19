import type { Automation, AutomationRun, AutomationTrigger, AutomationTriggerInput } from "@ton618/core";

/* -------------------------------------------------------------------------- */
/* Schedule presets (the Triggers card): Daily / Weekdays / Weekly / Hourly / Custom */
/* -------------------------------------------------------------------------- */

export type SchedulePreset = "daily" | "weekdays" | "weekly" | "hourly" | "custom";

export const SCHEDULE_PRESETS: readonly { id: SchedulePreset; label: string }[] = [
  { id: "daily", label: "Daily" },
  { id: "weekdays", label: "Weekdays" },
  { id: "weekly", label: "Weekly" },
  { id: "hourly", label: "Hourly" },
  { id: "custom", label: "Custom cron" },
];

export const WEEKDAY_LABELS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"] as const;

/** A schedule as the editor sees it. */
export interface ScheduleDraft {
  preset: SchedulePreset;
  /** HH:MM, 24h (daily, weekdays, weekly). */
  time: string;
  /** 0 = Sunday (weekly). */
  weekday: number;
  /** Minute past the hour (hourly). */
  minute: number;
  /** Raw 5-field cron (custom). */
  cron: string;
  timezone: string;
}

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

function parseClock(time: string): { h: number; m: number } {
  const match = /^(\d{1,2}):(\d{2})$/.exec(time.trim());
  if (!match) return { h: 9, m: 0 };
  const h = Math.min(23, Math.max(0, Number(match[1])));
  const m = Math.min(59, Math.max(0, Number(match[2])));
  return { h, m };
}

/** Compile a draft to a 5-field cron expression. */
export function draftToCron(d: ScheduleDraft): string {
  const { h, m } = parseClock(d.time);
  switch (d.preset) {
    case "daily":
      return `${m} ${h} * * *`;
    case "weekdays":
      return `${m} ${h} * * 1-5`;
    case "weekly":
      return `${m} ${h} * * ${Math.min(6, Math.max(0, d.weekday))}`;
    case "hourly":
      return `${Math.min(59, Math.max(0, d.minute))} * * * *`;
    case "custom":
      return d.cron.trim().split(/\s+/).join(" ");
  }
}

/** Read a cron expression back into the editor's preset (custom when it isn't one of them). */
export function cronToDraft(cron: string, timezone: string): ScheduleDraft {
  const base: ScheduleDraft = { preset: "custom", time: "09:00", weekday: 1, minute: 0, cron: cron.trim(), timezone };
  const f = cron.trim().split(/\s+/);
  if (f.length !== 5) return base;
  const [min, hour, dom, mon, dow] = f as [string, string, string, string, string];
  const isNum = (s: string, lo: number, hi: number) => /^\d+$/.test(s) && Number(s) >= lo && Number(s) <= hi;
  if (dom !== "*" || mon !== "*") return base;
  if (isNum(min, 0, 59) && hour === "*" && dow === "*") return { ...base, preset: "hourly", minute: Number(min) };
  if (!isNum(min, 0, 59) || !isNum(hour, 0, 23)) return base;
  const time = `${pad2(Number(hour))}:${pad2(Number(min))}`;
  if (dow === "*") return { ...base, preset: "daily", time };
  if (dow === "1-5") return { ...base, preset: "weekdays", time };
  if (isNum(dow, 0, 7)) return { ...base, preset: "weekly", time, weekday: Number(dow) % 7 };
  return base;
}

/** "9:00 AM" from "09:00". */
export function clockLabel(time: string): string {
  const { h, m } = parseClock(time);
  const suffix = h >= 12 ? "PM" : "AM";
  const hh = h % 12 === 0 ? 12 : h % 12;
  return `${hh}:${pad2(m)} ${suffix}`;
}

/** Plain-language form of a draft, matching the server's summaries. */
export function describeDraft(d: ScheduleDraft): string {
  const zone = d.timezone || "UTC";
  switch (d.preset) {
    case "daily":
      return `Daily at ${clockLabel(d.time)} ${zone}`;
    case "weekdays":
      return `Weekdays at ${clockLabel(d.time)} ${zone}`;
    case "weekly":
      return `Every ${WEEKDAY_LABELS[d.weekday] ?? "Monday"} at ${clockLabel(d.time)} ${zone}`;
    case "hourly":
      return `Hourly at :${pad2(d.minute)}`;
    case "custom":
      return d.cron.trim() ? `Cron ${d.cron.trim()} ${zone}` : "Custom schedule";
  }
}

/** Minimal client-side check of a custom cron (the server validates fully, incl. the 5-min floor). */
export function cronProblem(cron: string): string | null {
  const f = cron.trim().split(/\s+/).filter(Boolean);
  if (f.length === 0) return "Enter a cron expression";
  if (f.length !== 5) return "Use 5 fields: minute hour day month weekday";
  const min = f[0]!;
  if (min === "*" || /^\*\/[1-4]$/.test(min)) return "Runs at most once every 5 minutes";
  return null;
}

/* -------------------------------------------------------------------------- */
/* Triggers                                                                   */
/* -------------------------------------------------------------------------- */

export function triggerToInput(t: AutomationTrigger): AutomationTriggerInput {
  return { kind: t.kind, cron: t.cron, timezone: t.timezone, runAt: t.runAt };
}

export function sameTriggers(a: readonly AutomationTriggerInput[], b: readonly AutomationTriggerInput[]): boolean {
  if (a.length !== b.length) return false;
  return a.every((t, i) => {
    const o = b[i]!;
    return t.kind === o.kind && (t.cron ?? "") === (o.cron ?? "") && (t.timezone ?? "UTC") === (o.timezone ?? "UTC") && (t.runAt ?? "") === (o.runAt ?? "");
  });
}

/* -------------------------------------------------------------------------- */
/* Labels                                                                     */
/* -------------------------------------------------------------------------- */

export function threadModeLabel(mode: Automation["threadMode"]): string {
  return mode === "single" ? "One standing thread" : "New thread each run";
}

/** The list row's state word. */
export function automationStateLabel(a: Pick<Automation, "enabled" | "approval" | "disabledReason">): string {
  if (a.approval === "pending") return "Needs approval";
  if (a.approval === "rejected") return "Declined";
  if (!a.enabled) return a.disabledReason ? "Turned off" : "Off";
  return "Active";
}

export function runStatusLabel(run: Pick<AutomationRun, "status" | "triggerKind" | "retryAt">): string {
  switch (run.status) {
    case "queued":
      return "Starting";
    case "running":
      return "Running";
    case "done":
      return run.triggerKind === "test" ? "Test ran" : "Ran";
    case "failed":
      return run.retryAt ? "Retrying" : "Failed";
    case "skipped":
      return "Skipped";
  }
}

export function triggerKindLabel(kind: string): string {
  switch (kind) {
    case "schedule":
      return "Scheduled";
    case "once":
      return "One-time";
    case "manual":
      return "Run now";
    case "retry":
      return "Retry";
    case "test":
      return "Test";
    default:
      return kind;
  }
}

/** "$0", "$0.42", "$12.30", "$1.2k". */
export function formatUsd(v: number): string {
  if (!Number.isFinite(v) || v <= 0) return "$0";
  if (v < 0.01) return "<$0.01";
  if (v >= 1000) return `$${(v / 1000).toFixed(1)}k`;
  return `$${v.toFixed(2)}`;
}

/** "in 3h 20m", "in 2d 4h", "in 45s". */
export function formatUntil(iso: string | undefined, now = Date.now()): string {
  if (!iso) return "";
  const ms = Date.parse(iso) - now;
  if (!Number.isFinite(ms)) return "";
  if (ms <= 0) return "now";
  const s = Math.floor(ms / 1000);
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `in ${d}d ${h}h`;
  if (h > 0) return `in ${h}h ${m}m`;
  if (m > 0) return `in ${m}m`;
  return `in ${s}s`;
}

/** Local "Dec 16, 9:00 AM" (with the year when it differs). */
export function formatWhen(iso: string | undefined, now = new Date()): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const opts: Intl.DateTimeFormatOptions = { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" };
  if (d.getFullYear() !== now.getFullYear()) opts.year = "numeric";
  return d.toLocaleString(undefined, opts);
}
