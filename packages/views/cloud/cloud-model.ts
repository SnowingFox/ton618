import type {
  CloudConfig,
  CloudSandbox,
  CloudSandboxDisplay,
  CloudSandboxEvent,
  CloudSandboxStateFilter,
  CloudSize,
  CloudThreadUsage,
  CloudUsage,
} from "@ton618/core";
import { formatDuration } from "@ton618/ui";

/**
 * Pure view model for Cloud (TON-204): sandbox state chips, live run time, cost, the lifecycle
 * timeline wording and the history filters. The user-facing name is "Cloud"; "sandbox" appears
 * only where the record itself is meant (history rows, setup steps).
 */

// ---------------------------------------------------------------------------
// State
// ---------------------------------------------------------------------------

/** What a row or chip says: the display group, plus "working" while a turn holds it. */
export type CloudStateTone = "working" | CloudSandboxDisplay;

export interface CloudStateMeta {
  tone: CloudStateTone;
  label: string;
  /** Pixel loader instead of a dot (starting, working). */
  live: boolean;
  /** Dot colour (muted; never saturated). */
  dotClass: string;
}

const STATE_META: Record<CloudStateTone, Omit<CloudStateMeta, "tone">> = {
  starting: { label: "Starting", live: true, dotClass: "bg-muted-foreground-2" },
  working: { label: "Working", live: true, dotClass: "bg-success/70" },
  running: { label: "Running", live: false, dotClass: "bg-success/70" },
  paused: { label: "Paused", live: false, dotClass: "bg-muted-foreground-2" },
  unavailable: { label: "Unavailable", live: false, dotClass: "bg-warning-fg/60" },
  ended: { label: "Ended", live: false, dotClass: "bg-muted-foreground-3" },
  failed: { label: "Failed", live: false, dotClass: "bg-destructive/60" },
};

/** The sandbox's chip: Starting · Working · Running · Paused · Unavailable · Ended · Failed. */
export function cloudStateMeta(
  sandbox: Pick<CloudSandbox, "display" | "busy" | "unavailable"> & { state?: CloudSandbox["state"] },
): CloudStateMeta {
  let tone: CloudStateTone = sandbox.display;
  if (sandbox.unavailable && tone !== "ended" && tone !== "failed") tone = "unavailable";
  else if (tone === "running" && sandbox.busy) tone = "working";
  const meta = { tone, ...STATE_META[tone] };
  // Same group, more exact word for a paused sandbox coming back.
  if (tone === "starting" && sandbox.state === "resuming") meta.label = "Resuming";
  return meta;
}

/** A sandbox still holds (or is about to hold) provider resources. */
export function isCloudSandboxLive(sandbox: Pick<CloudSandbox, "state">): boolean {
  return sandbox.state !== "killed" && sandbox.state !== "failed";
}

/** It is running now (run time and cost tick). */
export function isCloudSandboxTicking(sandbox: Pick<CloudSandbox, "state">): boolean {
  return sandbox.state === "running" || sandbox.state === "pausing";
}

// ---------------------------------------------------------------------------
// Time and money
// ---------------------------------------------------------------------------

function parseMs(iso: string | undefined): number | undefined {
  if (!iso) return undefined;
  const ms = Date.parse(iso);
  return Number.isFinite(ms) ? ms : undefined;
}

/**
 * Metered running time in ms. While running it keeps counting from the last meter tick
 * (`meteredAt`, else the start of the current run) so the slot ticks live between ticks.
 */
export function cloudRunMs(
  sandbox: Pick<CloudSandbox, "state" | "runSeconds" | "meteredAt" | "lastRunningAt">,
  now: number,
): number {
  const base = Math.max(0, sandbox.runSeconds || 0) * 1000;
  if (!isCloudSandboxTicking(sandbox)) return base;
  const from = parseMs(sandbox.meteredAt) ?? parseMs(sandbox.lastRunningAt);
  if (from === undefined) return base;
  return base + Math.max(0, now - from);
}

/** "$0.03"; "<$0.01" for a cent fraction; "—" before the first meter tick. */
export function formatCloudCost(micros: number | undefined | null): string {
  const m = Math.round(micros ?? 0);
  if (m <= 0) return "—";
  if (m < 10_000) return "<$0.01";
  const cents = Math.round(m / 10_000);
  return `$${Math.floor(cents / 100)}.${String(cents % 100).padStart(2, "0")}`;
}

/** Run time once settled ("12m 4s"); "—" when it never ran. */
export function formatCloudRunTime(ms: number): string {
  return ms >= 1000 ? formatDuration(ms) : "—";
}

/** "Large · 4 vCPU · 8 GB" (any part may be missing). */
export function formatCloudSize(
  sandbox: Pick<CloudSandbox, "size" | "vcpu" | "memoryMb">,
  sizes: readonly CloudSize[] = [],
  opts: { withLabel?: boolean } = {},
): string {
  const rung = sizes.find((s) => s.id === sandbox.size);
  const label = rung?.label ?? (sandbox.size ? capitalize(sandbox.size) : "");
  const vcpu = sandbox.vcpu || rung?.vcpu;
  const mem = sandbox.memoryMb || rung?.memoryMb;
  const parts = [
    opts.withLabel === false ? "" : label,
    vcpu ? `${vcpu} vCPU` : "",
    mem ? `${formatMiB(mem)}` : "",
  ].filter(Boolean);
  return parts.join(" · ");
}

/** The size label alone ("Large"), for list cells. */
export function cloudSizeLabel(
  sandbox: Pick<CloudSandbox, "size">,
  sizes: readonly CloudSize[] = [],
): string {
  const rung = sizes.find((s) => s.id === sandbox.size);
  return rung?.label ?? (sandbox.size ? capitalize(sandbox.size) : "—");
}

/** "4 vCPU · 8 GB RAM · 40 GB disk" for a size rung. */
export function formatCloudSizeSpec(size: CloudSize): string {
  return [
    size.vcpu ? `${size.vcpu} vCPU` : "",
    size.memoryMb ? `${formatMiB(size.memoryMb)} RAM` : "",
    size.diskMb ? `${formatMiB(size.diskMb)} disk` : "",
  ]
    .filter(Boolean)
    .join(" · ");
}

export function formatMiB(mib: number): string {
  if (mib >= 1024) {
    const gb = mib / 1024;
    return `${Number.isInteger(gb) ? gb : gb.toFixed(1)} GB`;
  }
  return `${mib} MB`;
}

/** "E2B · default" (provider label and service name); just the provider without a service. */
export function cloudServiceLabel(
  sandbox: Pick<CloudSandbox, "provider" | "providerLabel" | "serviceName">,
): string {
  const provider = sandbox.providerLabel || providerLabel(sandbox.provider);
  return sandbox.serviceName ? `${provider} · ${sandbox.serviceName}` : provider;
}

export function providerLabel(id: string | undefined): string {
  switch (id) {
    case "e2b":
      return "E2B";
    case "fake":
      return "Local test sandbox";
    case "":
    case undefined:
      return "Cloud";
    default:
      return capitalize(id);
  }
}

function capitalize(s: string): string {
  return s ? s.charAt(0).toUpperCase() + s.slice(1) : s;
}

/** "14:02" today, "Yesterday 14:02", else "Dec 16, 14:02". */
export function formatCloudStarted(iso: string | undefined, now: number): string {
  const ms = parseMs(iso);
  if (ms === undefined) return "—";
  const d = new Date(ms);
  const today = new Date(now);
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
  if (sameDay(d, today)) return time;
  const yesterday = new Date(now - 86_400_000);
  if (sameDay(d, yesterday)) return "Yesterday";
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

/** "14:02:11" for timeline rows. */
export function formatClock(iso: string | undefined): string {
  const ms = parseMs(iso);
  if (ms === undefined) return "";
  return new Date(ms).toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

/** A day heading for the timeline when events span days ("Dec 16"). */
export function formatDayHeading(iso: string): string {
  const ms = parseMs(iso);
  if (ms === undefined) return "";
  return new Date(ms).toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric" });
}

/** Compact "in 4m" / "4m ago" relative to now, for "Pauses 14:19 (in 4m)". */
export function formatUntil(iso: string | undefined, now: number): string {
  const ms = parseMs(iso);
  if (ms === undefined) return "";
  const diff = ms - now;
  const abs = Math.abs(diff);
  const mins = Math.round(abs / 60_000);
  const text =
    abs < 60_000
      ? "less than a minute"
      : mins < 60
        ? `${mins}m`
        : mins < 48 * 60
          ? `${Math.round(mins / 60)}h`
          : `${Math.round(mins / 1440)}d`;
  return diff >= 0 ? `in ${text}` : `${text} ago`;
}

/** "5m idle", "1h idle" from seconds. */
export function formatIdleAfter(seconds: number | undefined): string {
  if (!seconds || seconds <= 0) return "";
  if (seconds < 3600) return `${Math.round(seconds / 60)}m idle`;
  const h = seconds / 3600;
  return `${Number.isInteger(h) ? h : h.toFixed(1)}h idle`;
}

/** "7 days" from seconds. */
export function formatRetention(seconds: number | undefined): string {
  if (!seconds || seconds <= 0) return "";
  const days = Math.round(seconds / 86_400);
  if (days >= 1) return `${days} ${days === 1 ? "day" : "days"}`;
  const hours = Math.round(seconds / 3600);
  return `${hours} ${hours === 1 ? "hour" : "hours"}`;
}

// ---------------------------------------------------------------------------
// End reasons
// ---------------------------------------------------------------------------

const END_REASON: Record<string, string> = {
  request: "Ended by you",
  retention: "Deleted after its paused retention",
  idle: "Idle timeout",
  max_run: "Reached the longest run",
  thread_deleted: "Thread deleted",
  moved: "Thread moved",
  template_outdated: "Agent version outdated",
  lost: "Lost by the provider",
  orphan: "Cleaned up",
  create_failed: "Couldn't start",
  out_of_credits: "Out of credits",
  limit_reached: "Too many running sandboxes",
  provider_unavailable: "Cloud unavailable",
  admin: "Ended by an admin",
  provider_error: "Ended by the provider",
  prebuild_done: "Snapshot saved",
  broken_snapshot: "Project snapshot unavailable",
};

/** One short phrase for why a sandbox ended or failed. */
export function cloudEndReasonLabel(reason: string | undefined, actorName?: string): string {
  if (!reason) return "";
  if (reason === "request" && actorName) return `Ended by ${actorName}`;
  return END_REASON[reason] ?? capitalize(reason.replace(/_/g, " "));
}

// ---------------------------------------------------------------------------
// Lifecycle timeline
// ---------------------------------------------------------------------------

export type TimelineTone = "default" | "muted" | "error" | "live";

export interface TimelineRow {
  id: string;
  at: string;
  /** "Created", "Paused", "Turn 2 started". */
  label: string;
  /** Muted detail ("E2B · default · ton618-agent:0.3.0 · 0.9s"). */
  detail?: string;
  tone: TimelineTone;
  requestId?: string;
  providerRequestId?: string;
  /** Set on the first row of a new day when events span days. */
  dayHeading?: string;
}

function dataString(data: Record<string, unknown> | undefined, ...keys: string[]): string | undefined {
  if (!data) return undefined;
  for (const k of keys) {
    const v = data[k];
    if (typeof v === "string" && v.trim()) return v.trim();
    if (typeof v === "number" && Number.isFinite(v)) return String(v);
  }
  return undefined;
}

function dataNumber(data: Record<string, unknown> | undefined, ...keys: string[]): number | undefined {
  if (!data) return undefined;
  for (const k of keys) {
    const v = data[k];
    if (typeof v === "number" && Number.isFinite(v)) return v;
    if (typeof v === "string" && v.trim() && Number.isFinite(Number(v))) return Number(v);
  }
  return undefined;
}

function secs(ms: number | undefined): string | undefined {
  if (ms === undefined || ms <= 0) return undefined;
  if (ms < 10_000) return `${(Math.max(100, ms) / 1000).toFixed(1)}s`;
  return formatDuration(ms);
}

function actorPhrase(e: CloudSandboxEvent): string | undefined {
  if (e.actorKind === "user") return e.actorName ? `by ${e.actorName}` : "by a person";
  if (e.actorKind === "policy") return undefined;
  return undefined;
}

/** A turn index ("turn 2") from the turn ids in order of first appearance. */
function turnIndexer(): (turnId: string | undefined) => number | undefined {
  const seen = new Map<string, number>();
  return (turnId) => {
    if (!turnId) return undefined;
    if (!seen.has(turnId)) seen.set(turnId, seen.size + 1);
    return seen.get(turnId);
  };
}

const QUIET_TYPES = new Set(["creating", "pausing", "resuming", "killing", "agent_disconnected"]);

/**
 * The lifecycle timeline (E2B-style events, oldest first). Transitional rows the terminal row
 * already says ("pausing" before "paused") fold away; failures keep the error tone; a live
 * turn's start row is marked live.
 */
export function cloudTimeline(
  events: readonly CloudSandboxEvent[],
  sandbox?: Pick<CloudSandbox, "busy" | "state"> & Partial<CloudSandbox>,
  opts: { me?: string } = {},
): TimelineRow[] {
  const source = events.length > 0 || !sandbox ? events : recordEvents(sandbox);
  const sorted = [...source].sort((a, b) => Date.parse(a.at) - Date.parse(b.at) || a.id - b.id);
  const turnNo = turnIndexer();
  const rows: TimelineRow[] = [];
  const types = new Set(sorted.map((e) => e.type));
  const openTurns = new Set<string>();
  let lastDay = "";
  const multiDay =
    sorted.length > 1 &&
    new Date(Date.parse(sorted[0]!.at)).toDateString() !==
      new Date(Date.parse(sorted[sorted.length - 1]!.at)).toDateString();

  for (const e of sorted) {
    // Transitional rows only show while nothing settled them.
    if (QUIET_TYPES.has(e.type)) {
      const settled =
        (e.type === "creating" && (types.has("created") || types.has("create_failed"))) ||
        (e.type === "pausing" && types.has("paused")) ||
        (e.type === "resuming" && types.has("resumed")) ||
        (e.type === "killing" && types.has("killed")) ||
        e.type === "agent_disconnected";
      if (settled) continue;
    }
    const d = e.data;
    const n = turnNo(e.turnId);
    const turnLabel = n ? `turn ${n}` : undefined;
    let label = "";
    let detail: string | undefined;
    let tone: TimelineTone = "default";
    const who = actorPhrase(e);
    const byYou = e.actorKind === "user" && opts.me && e.actorId === opts.me ? "by you" : who;

    switch (e.type) {
      case "requested":
        label = "Requested";
        detail = join(byYou, turnLabel);
        break;
      case "admission_refused":
        label = "Not started";
        detail = cloudEndReasonLabel(e.reason) || dataString(d, "error");
        tone = "error";
        break;
      case "creating":
        label = "Creating";
        tone = "live";
        break;
      case "create_attempt_failed":
        label = "Service failed, trying the next";
        detail = join(dataString(d, "service", "serviceName"), dataString(d, "error"));
        tone = "muted";
        break;
      case "created": {
        label = "Created";
        const from = dataString(d, "started_from", "startedFrom");
        detail = join(
          dataString(d, "service", "serviceName"),
          from === "snapshot" ? "from project snapshot" : from === "template" ? "from scratch" : undefined,
          dataString(d, "template"),
          secs(dataNumber(d, "duration_ms", "durationMs")),
        );
        break;
      }
      case "create_failed":
        label = "Couldn't start";
        // The reason only when it adds something ("Couldn't start · Couldn't start" says nothing).
        detail = dataString(d, "error") ?? (e.reason && e.reason !== "create_failed" ? cloudEndReasonLabel(e.reason) : undefined);
        tone = "error";
        break;
      case "agent_connected":
        label = "Agent connected";
        break;
      case "agent_disconnected":
        label = "Agent disconnected";
        tone = "muted";
        break;
      case "updated": {
        const t = dataNumber(d, "set_timeout", "timeout_seconds");
        label = "Timeout updated";
        detail = t ? `${formatDuration(t * 1000)} from then` : undefined;
        tone = "muted";
        break;
      }
      case "extended": {
        const minutes = dataNumber(d, "minutes");
        label = "Extended";
        detail = join(byYou, minutes ? `+${minutes >= 60 && minutes % 60 === 0 ? `${minutes / 60}h` : `${minutes}m`}` : undefined);
        break;
      }
      case "pausing":
        label = "Pausing";
        tone = "live";
        break;
      case "paused": {
        label = "Paused";
        const mode = dataString(d, "pause_mode", "pauseMode");
        const ran = secs(dataNumber(d, "run_ms", "runMs"));
        detail = join(
          e.reason === "idle" ? "idle" : e.actorKind === "user" ? byYou : e.reason ? humanize(e.reason) : undefined,
          mode === "full" ? "memory kept" : mode === "filesystem" ? "files kept" : undefined,
          ran ? `ran ${ran}` : undefined,
        );
        break;
      }
      case "pause_refused":
        label = "Pause refused, still running";
        tone = "muted";
        break;
      case "resuming":
        label = "Resuming";
        tone = "live";
        break;
      case "resumed": {
        label = "Resumed";
        const mode = dataString(d, "resume_mode", "resumeMode");
        detail = join(
          turnLabel ?? byYou,
          mode === "restore" ? "restored" : mode === "reboot" ? "restarted" : undefined,
          secs(dataNumber(d, "duration_ms", "durationMs")),
        );
        break;
      }
      case "killing":
        label = "Ending";
        tone = "live";
        break;
      case "killed": {
        label = "Ended";
        const reason = e.reason || dataString(d, "end_reason");
        const ran = secs(dataNumber(d, "run_ms", "runMs"));
        detail = join(
          reason === "request" && byYou ? byYou : cloudEndReasonLabel(reason),
          ran ? `ran ${ran}` : undefined,
        );
        break;
      }
      case "turn_started":
        label = n ? `Turn ${n} started` : "Turn started";
        if (e.turnId) openTurns.add(e.turnId);
        break;
      case "turn_ended": {
        label = n ? `Turn ${n} ended` : "Turn ended";
        if (e.turnId) openTurns.delete(e.turnId);
        detail = secs(dataNumber(d, "duration_ms", "durationMs"));
        tone = "muted";
        break;
      }
      case "shell_opened": {
        label = "Shell opened";
        const readOnly = d?.read_only === true || d?.readOnly === true;
        const reattached = d?.reattached === true;
        detail = join(
          byYou,
          dataString(d, "cwd"),
          readOnly ? "read-only" : undefined,
          reattached ? "reconnected" : undefined,
        );
        break;
      }
      case "shell_closed": {
        label = "Shell closed";
        const dur = secs(dataNumber(d, "duration_ms", "durationMs"));
        const exitCode = dataNumber(d, "exit_code", "exitCode");
        detail = join(
          byYou,
          dur,
          exitCode !== undefined && exitCode !== 0 ? `exit ${exitCode}` : undefined,
        );
        tone = "muted";
        break;
      }
      case "desktop_opened": {
        label = "Desktop opened";
        const readOnly = d?.read_only === true || d?.readOnly === true;
        detail = join(byYou, readOnly ? "view-only" : undefined);
        break;
      }
      case "desktop_closed": {
        label = "Desktop closed";
        detail = join(byYou, secs(dataNumber(d, "duration_ms", "durationMs")));
        tone = "muted";
        break;
      }
      case "service_unavailable":
        label = "Service unavailable";
        detail = dataString(d, "error", "problem");
        tone = "muted";
        break;
      case "service_available":
        label = "Service back";
        tone = "muted";
        break;
      case "setup_started":
        label = "Setup started";
        break;
      case "setup_finished": {
        const ok = d?.ok !== false;
        const warnings = dataNumber(d, "warnings");
        label = ok ? "Setup finished" : "Setup failed";
        detail = warnings ? `${warnings} ${warnings === 1 ? "warning" : "warnings"}` : undefined;
        tone = ok ? "default" : "error";
        break;
      }
      case "snapshot_saved": {
        label = "Snapshot saved";
        const bytes = dataNumber(d, "size_bytes", "sizeBytes");
        detail = bytes ? formatBytes(bytes) : undefined;
        break;
      }
      case "wip_pushed":
      case "work_saved": {
        const branch = dataString(d, "branch");
        const commit = dataString(d, "commit");
        label = "Saved work";
        detail = join(branch && commit ? `${branch} @ ${commit.slice(0, 7)}` : branch || commit);
        break;
      }
      case "wip_failed":
        label = "Couldn't save work";
        detail = join(dataString(d, "branch"), dataString(d, "error"));
        tone = "error";
        break;
      case "snapshot_failed":
        label = "Snapshot failed";
        detail = dataString(d, "error");
        tone = "error";
        break;
      default:
        label = humanize(e.type);
        tone = "muted";
    }

    const day = new Date(Date.parse(e.at)).toDateString();
    const row: TimelineRow = {
      id: String(e.id),
      at: e.at,
      label,
      detail: detail || undefined,
      tone,
      requestId: e.requestId || undefined,
      providerRequestId: e.providerRequestId || undefined,
    };
    if (multiDay && day !== lastDay) row.dayHeading = formatDayHeading(e.at);
    lastDay = day;
    rows.push(row);
  }

  // The turn still running is the live row (the sandbox is busy with it).
  if (sandbox?.busy && sandbox.state === "running" && openTurns.size > 0) {
    for (let i = rows.length - 1; i >= 0; i -= 1) {
      if (rows[i]!.label.endsWith("started") && rows[i]!.label.startsWith("Turn")) {
        rows[i] = { ...rows[i]!, tone: "live" };
        break;
      }
    }
  }
  return rows;
}

/**
 * A timeline from the record itself when no events came back (pruned data, an older server):
 * a sandbox that ran always shows at least requested → created → (paused) → ended.
 */
export function recordEvents(sb: Partial<CloudSandbox> & Pick<CloudSandbox, "state">): CloudSandboxEvent[] {
  const id = sb.id ?? "";
  const out: CloudSandboxEvent[] = [];
  let n = -1;
  const push = (type: string, at: string | undefined, extra: Partial<CloudSandboxEvent> = {}) => {
    if (at) out.push({ id: n--, sandboxId: id, type, at, ...extra });
  };
  push("requested", sb.requestedAt, { requestId: sb.requestId });
  if (sb.startedAt) {
    push("created", sb.startedAt, {
      data: { started_from: sb.startedFrom, service: sb.serviceName },
      requestId: sb.requestId,
    });
  }
  if (sb.pausedAt) push("paused", sb.pausedAt, { data: { pause_mode: sb.pauseMode } });
  if (sb.state === "failed") push("create_failed", sb.endedAt ?? sb.requestedAt, { reason: sb.endReason, data: { error: sb.error } });
  else if (sb.state === "killed" || sb.state === "killing") {
    push("killed", sb.endedAt, { reason: sb.endReason, data: { run_ms: (sb.runSeconds ?? 0) * 1000 } });
  }
  return out;
}

function join(...parts: (string | undefined | false | null)[]): string | undefined {
  const shown = parts.filter((p): p is string => Boolean(p && p.trim()));
  return shown.length ? shown.join(" · ") : undefined;
}

function humanize(s: string): string {
  const t = s.replace(/[_.]+/g, " ").trim();
  return t ? t.charAt(0).toUpperCase() + t.slice(1) : s;
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = bytes;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i += 1;
  }
  return `${v >= 10 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

// ---------------------------------------------------------------------------
// Turns (from the timeline's turn_started / turn_ended pairs)
// ---------------------------------------------------------------------------

export interface CloudTurnRow {
  turnId: string;
  index: number;
  startedAt: string;
  endedAt?: string;
  /** Settled duration; undefined while running. */
  durationMs?: number;
  running: boolean;
}

/** The turns this sandbox ran, newest first. */
export function cloudTurns(events: readonly CloudSandboxEvent[]): CloudTurnRow[] {
  const sorted = [...events].sort((a, b) => Date.parse(a.at) - Date.parse(b.at) || a.id - b.id);
  const byId = new Map<string, CloudTurnRow>();
  let index = 0;
  for (const e of sorted) {
    if (!e.turnId) continue;
    if (e.type === "turn_started" && !byId.has(e.turnId)) {
      index += 1;
      byId.set(e.turnId, { turnId: e.turnId, index, startedAt: e.at, running: true });
    } else if (e.type === "turn_ended") {
      const row = byId.get(e.turnId);
      if (row) {
        row.endedAt = e.at;
        row.running = false;
        row.durationMs =
          dataNumber(e.data, "duration_ms", "durationMs") ?? Math.max(0, Date.parse(e.at) - Date.parse(row.startedAt));
      }
    }
  }
  return [...byId.values()].reverse();
}

// ---------------------------------------------------------------------------
// History filters
// ---------------------------------------------------------------------------

export type CloudDateRange = "24h" | "7d" | "30d" | "all";

export const CLOUD_DATE_RANGES: readonly { id: CloudDateRange; label: string }[] = [
  { id: "24h", label: "Last 24 hours" },
  { id: "7d", label: "Last 7 days" },
  { id: "30d", label: "Last 30 days" },
  { id: "all", label: "All time" },
];

export const CLOUD_STATE_FILTERS: readonly { id: CloudSandboxStateFilter; label: string }[] = [
  { id: "running", label: "Running" },
  { id: "starting", label: "Starting" },
  { id: "paused", label: "Paused" },
  { id: "unavailable", label: "Unavailable" },
  { id: "ended", label: "Ended" },
  { id: "failed", label: "Failed" },
];

export interface CloudHistoryFilters {
  states: CloudSandboxStateFilter[];
  range: CloudDateRange;
  projectId?: string;
}

export const DEFAULT_CLOUD_FILTERS: CloudHistoryFilters = { states: [], range: "7d" };

/** RFC3339 lower bound for a range ("all" = none). */
export function cloudRangeFrom(range: CloudDateRange, now: number): string | undefined {
  const day = 86_400_000;
  switch (range) {
    case "24h":
      return new Date(now - day).toISOString();
    case "7d":
      return new Date(now - 7 * day).toISOString();
    case "30d":
      return new Date(now - 30 * day).toISOString();
    case "all":
      return undefined;
  }
}

/** "Running, Paused" for the State chip value. */
export function stateFilterLabel(states: readonly CloudSandboxStateFilter[]): string {
  if (states.length === 0) return "Any";
  return states
    .map((s) => CLOUD_STATE_FILTERS.find((f) => f.id === s)?.label ?? humanize(s))
    .join(", ");
}

/** Read filters from the URL (`?state=running,paused&range=24h&project=…`). */
export function parseCloudFilters(search: URLSearchParams): CloudHistoryFilters {
  const known = new Set(CLOUD_STATE_FILTERS.map((f) => f.id));
  const states = (search.get("state") ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter((s): s is CloudSandboxStateFilter => known.has(s as CloudSandboxStateFilter));
  const rawRange = search.get("range");
  const range = CLOUD_DATE_RANGES.some((r) => r.id === rawRange) ? (rawRange as CloudDateRange) : DEFAULT_CLOUD_FILTERS.range;
  const projectId = search.get("project") || undefined;
  return { states, range, projectId };
}

export function serializeCloudFilters(filters: CloudHistoryFilters): Record<string, string> {
  const out: Record<string, string> = {};
  if (filters.states.length) out.state = filters.states.join(",");
  if (filters.range !== DEFAULT_CLOUD_FILTERS.range) out.range = filters.range;
  if (filters.projectId) out.project = filters.projectId;
  return out;
}

// ---------------------------------------------------------------------------
// Devices row and footer copy
// ---------------------------------------------------------------------------

export interface CloudDevicesRowView {
  /** "E2B" or "E2B · 2 running" (no zero counts). */
  summary: string;
  enabled: boolean;
  /** Admin-facing problem ("API key rejected"), shown muted. */
  problem?: string;
}

/** The one quiet Cloud row on Devices. */
export function cloudDevicesRow(config: CloudConfig | undefined): CloudDevicesRowView {
  if (!config || !config.enabled) return { summary: "Not set up", enabled: false };
  const provider = config.provider?.label || providerLabel(config.provider?.id);
  const running = config.running > 0 ? `${config.running} running` : "";
  const problem = config.provider && !config.provider.available ? config.provider.problem || "Unavailable" : undefined;
  return { summary: [provider, running].filter(Boolean).join(" · "), enabled: true, problem };
}

/** A request id short enough for one line ("req_z4k8m2…h0t4"); copy always gives the full id. */
export function shortRequestId(id: string): string {
  return id.length > 16 ? `${id.slice(0, 10)}…${id.slice(-4)}` : id;
}

/** The sandbox's short id for breadcrumbs and meta lines ("sbx_7Q2M4K"). */
export function shortSandboxId(id: string): string {
  return id.length > 12 ? `${id.slice(0, 10)}…` : id;
}

/**
 * The composer footer chip after "Cloud": Starting… / Working / Running / Paused / Unavailable;
 * nothing when the thread has no live sandbox (the next message starts one).
 */
export function cloudFooterState(
  sandbox: Pick<CloudSandbox, "display" | "busy" | "unavailable" | "state"> | null | undefined,
  turnStage?: string,
): { label: string; live: boolean; dotClass: string } | null {
  if (turnStage === "requesting" || turnStage === "starting" || turnStage === "connecting") {
    return { label: "Starting…", live: true, dotClass: STATE_META.starting.dotClass };
  }
  if (turnStage === "resuming") return { label: "Resuming…", live: true, dotClass: STATE_META.starting.dotClass };
  if (!sandbox || !isCloudSandboxLive(sandbox)) return null;
  const meta = cloudStateMeta(sandbox);
  if (meta.tone === "starting") {
    return { label: sandbox.state === "resuming" ? "Resuming…" : "Starting…", live: true, dotClass: meta.dotClass };
  }
  if (meta.tone === "ended" || meta.tone === "failed") return null;
  return { label: meta.label, live: false, dotClass: meta.dotClass };
}

// ---------------------------------------------------------------------------
// Usage
// ---------------------------------------------------------------------------

/** The Usage "Cloud" tile: "3h 12m 4s" over "14 sandboxes · $0.54" (no zero counts). */
export function cloudUsageView(cloud: CloudUsage | undefined): { value: string; sub: string } {
  if (!cloud) return { value: "—", sub: "Cloud isn't set up here" };
  if (cloud.seconds <= 0 && cloud.sandboxes <= 0) return { value: "—", sub: "No sandboxes in this range" };
  const sub = [
    cloud.sandboxes > 0 ? `${cloud.sandboxes} ${cloud.sandboxes === 1 ? "sandbox" : "sandboxes"}` : "",
    cloud.micros > 0 ? formatCloudCost(cloud.micros) : "",
  ]
    .filter(Boolean)
    .join(" · ");
  return { value: cloud.seconds > 0 ? formatDuration(cloud.seconds * 1000) : "—", sub };
}

/** Included cloud hours ("12 h") from seconds; one decimal under 10 h. */
export function formatCloudHours(seconds: number): string {
  const h = Math.max(0, seconds) / 3600;
  if (h === 0) return "0 h";
  return `${h < 10 && !Number.isInteger(h) ? h.toFixed(1) : Math.round(h).toLocaleString("en-US")} h`;
}

/** Per-day Cloud points (local day keys) from the summary's buckets and series. */
export function cloudDailyPoints(
  buckets: readonly { start: string }[],
  cloud: CloudUsage | undefined,
): { day: string; seconds: number; micros: number }[] {
  if (!cloud) return [];
  return buckets.map((b, i) => {
    const d = new Date(Date.parse(b.start));
    const day = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
    return { day, seconds: cloud.secondsSeries[i] ?? 0, micros: cloud.microsSeries[i] ?? 0 };
  });
}

// ---------------------------------------------------------------------------
// Runtime switches (Continue in cloud / on a device)
// ---------------------------------------------------------------------------

/**
 * A refused runtime switch, worded for a quiet inline note. 409 means a turn is still running
 * (the switch is never forced); Cloud off and turn tokens get their own line; anything else keeps
 * the server's message.
 */
export function runtimeSwitchError(err: unknown): { quiet: boolean; message: string } {
  const e = err as { status?: number; code?: string; message?: string } | null;
  const code = e?.code ?? "";
  if (e?.status === 409 || code === "thread_running" || code === "turn_already_active") {
    return { quiet: true, message: "Wait for the current turn to finish, then switch." };
  }
  if (code === "cloud_unavailable" || e?.status === 503) {
    return { quiet: true, message: "Cloud isn't available on this server right now." };
  }
  if (e?.status === 403) return { quiet: true, message: "Only people who can edit this thread can move it." };
  return { quiet: false, message: e?.message || "Couldn't switch where this thread runs." };
}

// ---------------------------------------------------------------------------
// Composer footer popover (TON-209: it follows the thread's current sandbox)
// ---------------------------------------------------------------------------

export interface CloudFooterRow {
  key: string;
  label: string;
  /** "duration" rows render a ticking DurationRoll of `ms`; the rest are text. */
  kind: "text" | "duration";
  text?: string;
  ms?: number;
}

/**
 * The popover's rows for the thread's current sandbox (live) or, after it ended, its newest one:
 * "Running for" (ticking), "Ends in" (moves with the keep-alive), "Ended · idle timeout · the next
 * message starts a new one", "This sandbox · 1 run · $0.03" and "This thread · 3 sandboxes ·
 * $0.09" (TON-209: the popover used to keep showing a cached first sandbox).
 */
export function cloudFooterRows(input: {
  live: CloudSandbox | null;
  latest?: CloudSandbox | null;
  usage?: Pick<CloudThreadUsage, "sandboxes" | "costMicros" | "showsCost"> | null;
  idleAction?: "pause" | "kill";
  idleAfterSeconds?: number;
  pausedRetentionSeconds?: number;
  starting?: boolean;
  now: number;
}): CloudFooterRow[] {
  const { live, latest, usage, now } = input;
  const pauses = input.idleAction === "pause";
  const idle = formatIdleAfter(input.idleAfterSeconds);
  const retention = formatRetention(input.pausedRetentionSeconds);
  const rows: CloudFooterRow[] = [];
  const text = (key: string, label: string, value: string) => {
    if (value) rows.push({ key, label, kind: "text", text: value });
  };
  if (live && isCloudSandboxTicking(live)) {
    rows.push({ key: "running", label: "Running for", kind: "duration", ms: cloudRunMs(live, now) });
    if (live.busy) text("ends", pauses ? "Pauses" : "Ends", idle ? `${idle} after this turn` : "after this turn");
    else if (live.expiresAt) text("ends", pauses ? "Pauses" : "Ends", formatUntil(live.expiresAt, now));
    else if (idle) text("ends", pauses ? "Pauses after" : "Ends after", idle);
  } else if (live && live.display === "paused") {
    text("resumes", "Resumes", "on your next message");
    if (live.expiresAt) text("deleted", "Deleted", formatUntil(live.expiresAt, now));
  } else if (live?.unavailable) {
    text("service", "Service", live.serviceProblem || "unreachable");
  } else if (live && live.display === "starting") {
    text("starting", "Starting", live.state === "resuming" ? "resuming the sandbox" : "a new sandbox");
  } else if (!live && !input.starting) {
    const ended = latest && !isCloudSandboxLive(latest) ? latest : null;
    if (ended) {
      const why = cloudEndReasonLabel(ended.endReason).toLowerCase();
      const at = ended.endedAt ? formatUntil(ended.endedAt, now) : "";
      text("ended", "Ended", [why, at].filter(Boolean).join(" · "));
      text("next", "Next message", "starts a new one");
    } else {
      text("next", "Next message", "starts a sandbox");
      if (idle) text("ends", pauses ? "Pauses after" : "Ends after", idle);
    }
  }
  const sb = live ?? (latest && !isCloudSandboxLive(latest) ? latest : null);
  if (sb && (sb.runs > 0 || sb.costMicros > 0)) {
    text(
      "sandbox",
      "This sandbox",
      [sb.runs > 0 ? `${sb.runs} ${sb.runs === 1 ? "run" : "runs"}` : "", sb.costMicros > 0 ? formatCloudCost(sb.costMicros) : ""]
        .filter(Boolean)
        .join(" · "),
    );
  }
  if (usage && usage.sandboxes > 1) {
    text(
      "thread",
      "This thread",
      [`${usage.sandboxes} sandboxes`, usage.showsCost && usage.costMicros > 0 ? formatCloudCost(usage.costMicros) : ""]
        .filter(Boolean)
        .join(" · "),
    );
  }
  if (!live && pauses && retention && !rows.some((r) => r.key === "ended")) text("kept", "Kept paused", retention);
  return rows;
}
