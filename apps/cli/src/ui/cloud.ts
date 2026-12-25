import type {
  CloudConfig,
  CloudRunning,
  MachineDetail,
  MachineDisplayStatus,
  TelemetryEvent,
} from '@ton618/core/protocol';
import pc from 'picocolors';
import { formatDuration, formatRelativeTime, formatUntil, truncate } from './format';

/** Fixed order for per-status counts so totals never reorder between runs. */
export const MACHINE_STATUS_ORDER: MachineDisplayStatus[] = [
  'active',
  'idle',
  'starting',
  'waking',
  'saving',
  'sleeping',
  'hibernated',
  'reclaimed',
  'error',
  'deleting',
];

/** Colour a machine display status: awake green/dim, transitions yellow, error red. */
export const formatMachineStatus = (status: string, colorize: boolean): string => {
  if (!colorize) return status;
  switch (status) {
    case 'active':
      return pc.green(status);
    case 'starting':
    case 'waking':
    case 'saving':
    case 'deleting':
      return pc.yellow(status);
    case 'error':
      return pc.red(status);
    case 'idle':
      return pc.cyan(status);
    default:
      return pc.dim(status);
  }
};

/** `1 active | 2 idle | 3 sleeping` in {@link MACHINE_STATUS_ORDER}; unknown statuses last. */
export const formatMachineStatusCounts = (
  counts: Partial<Record<string, number>>,
  colorize: boolean
): string => {
  const known = MACHINE_STATUS_ORDER.filter((s) => (counts[s] ?? 0) > 0);
  const extra = Object.keys(counts)
    .filter((s) => !(MACHINE_STATUS_ORDER as string[]).includes(s) && (counts[s] ?? 0) > 0)
    .sort();
  return [...known, ...extra]
    .map((s) => `${counts[s]} ${formatMachineStatus(s, colorize)}`)
    .join(' | ');
};

/** Count machines by display status. */
export const countMachinesByStatus = (
  machines: MachineDetail[]
): Partial<Record<string, number>> => {
  const counts: Partial<Record<string, number>> = {};
  for (const m of machines) {
    const s = m.displayStatus || m.state;
    counts[s] = (counts[s] ?? 0) + 1;
  }
  return counts;
};

const AWAKE: ReadonlySet<string> = new Set(['active', 'idle']);
const ASLEEP: ReadonlySet<string> = new Set(['sleeping', 'hibernated', 'reclaimed']);

/**
 * The SLEEPS IN / SLEPT cell: idle machines count down to idle sleep, held machines say
 * what holds them, sleeping ones say when they went to sleep.
 */
export const formatSleepCell = (m: MachineDetail, now: Date): string => {
  if (AWAKE.has(m.displayStatus)) {
    if (typeof m.sleepsInSeconds === 'number') {
      return `in ${formatDuration(Math.max(0, m.sleepsInSeconds) * 1000)}`;
    }
    const manual = m.activeLeases?.find((l) => l.kind === 'manual');
    if (manual || m.keepAwakeUntil) {
      return `kept awake ${formatUntil(m.keepAwakeUntil ?? manual?.expiresAt, now)}`;
    }
    return (m.activeLeases?.length ?? 0) > 0 ? 'held by run' : '-';
  }
  if (ASLEEP.has(m.displayStatus)) {
    const at = m.reclaimedAt ?? m.hibernatedAt ?? m.sleptAt;
    return at ? `slept ${formatRelativeTime(m.sleptAt ?? at, now)}` : 'asleep';
  }
  return '-';
};

/**
 * Shortest id prefix (at least `min` chars) that is unique within `ids`, so list output
 * stays short but every shown id resolves back unambiguously.
 */
export const uniquePrefixes = (ids: string[], min = 8): Map<string, string> => {
  const out = new Map<string, string>();
  for (const id of ids) {
    let len = Math.min(min, id.length);
    while (
      len < id.length &&
      ids.some((other) => other !== id && other.startsWith(id.slice(0, len)))
    ) {
      len += 1;
    }
    out.set(id, id.slice(0, len));
  }
  return out;
};

/** One-line summary of a telemetry event's data: message/error first, then key=value pairs. */
export const summarizeEventData = (
  event: Pick<TelemetryEvent, 'data'>,
  maxWidth = 60
): string => {
  const data = event.data ?? {};
  const leadKey = ['message', 'error', 'reason', 'stage'].find((k) => {
    const v = data[k];
    return typeof v === 'string' && v.trim() !== '';
  });
  const lead = leadKey ? String(data[leadKey]) : undefined;
  const rest = Object.entries(data)
    .filter(([k, v]) => k !== leadKey && v !== undefined && v !== null && v !== '')
    .map(([k, v]) => `${k}=${typeof v === 'object' ? JSON.stringify(v) : String(v)}`);
  const text = [lead, ...rest].filter(Boolean).join(' ');
  return truncate(text, maxWidth) || '-';
};

export type Tone = 'good' | 'warn' | 'bad' | 'muted' | 'plain';

/** Colour arbitrary text by tone (green / yellow / red / dim), plain without colour. */
export const paint = (text: string, tone: Tone, colorize: boolean): string => {
  if (!colorize) return text;
  switch (tone) {
    case 'good':
      return pc.green(text);
    case 'warn':
      return pc.yellow(text);
    case 'bad':
      return pc.red(text);
    case 'muted':
      return pc.dim(text);
    default:
      return text;
  }
};

/** Tone for a telemetry severity. */
export const severityTone = (severity: TelemetryEvent['severity']): Tone =>
  severity === 'error' ? 'bad' : severity === 'warn' ? 'warn' : 'muted';

/** Telemetry severity cell (`info` when unset). */
export const formatSeverity = (
  severity: TelemetryEvent['severity'],
  colorize: boolean
): string => paint(severity ?? 'info', severityTone(severity), colorize);

/** "15 of 16 sandboxes running": one person's, over all workspaces. */
export const runningText = (r: CloudRunning): string => `${r.running} of ${r.allowed} sandboxes running`;

/** What runs in the workspace, and of the caller where they have a limit. */
export const runningLines = (cfg: Pick<CloudConfig, 'running' | 'limits' | 'ownRunning'>): string[] => [
  `  running:    ${cfg.running}${cfg.limits.maxRunning > 0 ? ` of ${cfg.limits.maxRunning} per workspace` : ''}`,
  ...(cfg.ownRunning ? [`  yours:      ${runningText(cfg.ownRunning)}, over all workspaces`] : []),
];
