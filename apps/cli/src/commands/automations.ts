import type {
  Automation,
  AutomationDetail,
  AutomationRun,
  AutomationTriggerInput,
  CreateAutomationInput,
  ThreadWakeup,
  UpdateAutomationInput,
} from '@galaxia/core/protocol';
import { createHash } from 'node:crypto';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { withApiHints } from '../cli/api-errors';
import { writeJson, writeLine } from '../cli/ai-output';
import { optInt, optString } from '../cli/args';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  resolveThreadId,
  type GlobalCliOptions,
  type GalaxiaCommandRuntime,
} from '../runtime';
import { formatRelativeTime, truncate } from '../ui/format';
import { readTextFile } from './captains';

/* -------------------------------------------------------------------------- */
/* Schedule flags                                                             */
/* -------------------------------------------------------------------------- */

const WEEKDAYS = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat'];

/** The caller's IANA zone (the default for new triggers). */
export const localZone = (runtime: GalaxiaCommandRuntime): string => {
  const env = runtime.env.TZ?.trim();
  if (env && env.includes('/')) return env;
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
};

const parseClock = (raw: string | undefined, flag: string): { h: number; m: number } => {
  const v = (raw ?? '09:00').trim();
  const m = /^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$/i.exec(v);
  if (!m) throw new SilentError(`${flag} must be HH:MM (e.g. 09:00 or 9:30pm)`);
  let h = Number(m[1]);
  const min = m[2] ? Number(m[2]) : 0;
  const ap = m[3]?.toLowerCase();
  if (ap === 'pm' && h < 12) h += 12;
  if (ap === 'am' && h === 12) h = 0;
  if (h > 23 || min > 59) throw new SilentError(`${flag} must be a time of day (00:00–23:59)`);
  return { h, m: min };
};

/**
 * `--every weekday|day|week[:mon]|hour --at HH:MM` → a 5-field cron. `--every week` uses
 * `--on <day>` (default Monday); `--every hour` uses the minute of `--at` (default :00).
 */
export const everyToCron = (every: string, at: string | undefined, on: string | undefined): string => {
  const e = every.trim().toLowerCase().replace(/s$/, '');
  if (e === 'hour' || e === 'hourly') {
    // `--at :15`, `--at 15` or `--at 09:15` all mean a quarter past the hour.
    const raw = at?.trim();
    const minute = raw ? Number((/(\d{1,2})$/.exec(raw) ?? [])[1] ?? NaN) : 0;
    if (!Number.isInteger(minute) || minute < 0 || minute > 59) throw new SilentError('--at for --every hour is the minute past the hour (0-59)');
    return `${minute} * * * *`;
  }
  const { h, m } = parseClock(at, '--at');
  switch (e) {
    case 'day':
    case 'daily':
      return `${m} ${h} * * *`;
    case 'weekday':
    case 'workday':
      return `${m} ${h} * * 1-5`;
    case 'weekend':
      return `${m} ${h} * * 0,6`;
    case 'week':
    case 'weekly': {
      const day = (on ?? 'mon').trim().toLowerCase().slice(0, 3);
      const idx = WEEKDAYS.indexOf(day);
      if (idx < 0) throw new SilentError('--on must be a weekday (mon, tue, …)');
      return `${m} ${h} * * ${idx}`;
    }
  }
  throw new SilentError('--every must be weekday, day, week, weekend or hour');
};

/** Trigger list from schedule flags; undefined when none were given. */
export const triggersFromFlags = (
  options: AutomationsCommandOptions,
  runtime: GalaxiaCommandRuntime
): AutomationTriggerInput[] | undefined => {
  const tz = optString(options.tz) ?? localZone(runtime);
  const cron = optString(options.cron);
  const every = optString(options.every);
  const once = optString(options.once);
  const out: AutomationTriggerInput[] = [];
  if (cron && every) throw new SilentError('Use --cron or --every, not both.');
  if (cron) out.push({ kind: 'schedule', cron, timezone: tz });
  if (every) out.push({ kind: 'schedule', cron: everyToCron(every, optString(options.at), optString(options.on)), timezone: tz });
  if (once) {
    const at = parseWhen(once, tz, runtime.now());
    out.push({ kind: 'once', runAt: at.toISOString().replace(/\.\d+Z$/, 'Z'), timezone: tz });
  }
  if (options.manualOnly) return [];
  return out.length > 0 ? out : undefined;
};

/* -------------------------------------------------------------------------- */
/* Wake times                                                                 */
/* -------------------------------------------------------------------------- */

const UNIT_MS: Record<string, number> = { s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000, w: 604_800_000 };

/** `2h`, `30m`, `1d`, `1h30m`, `90s` → milliseconds. */
export const parseDuration = (raw: string): number => {
  const v = raw.trim().toLowerCase().replace(/\s+/g, '');
  if (!v) throw new SilentError('Give a duration like 2h, 30m or 1d.');
  let total = 0;
  let rest = v;
  // Longest unit names first, so `30min`, `2hours`, `1day` and `90secs` don't stop at m/h/d/s.
  const re = /^(\d+(?:\.\d+)?)(seconds|second|secs|sec|s|minutes|minute|mins|min|m|hours|hour|hrs|hr|h|days|day|d|weeks|week|w)(?![a-z])/;
  while (rest) {
    const m = re.exec(rest);
    if (!m) throw new SilentError(`"${raw}" is not a duration (use 2h, 30m, 1d, 1h30m)`);
    const unit = m[2]!.startsWith('mi') || m[2] === 'm' ? 'm' : m[2]![0]!;
    total += Number(m[1]) * UNIT_MS[unit]!;
    rest = rest.slice(m[0].length);
  }
  return Math.round(total);
};

/** Offset (ms) of `zone` at instant `at`: local wall time minus UTC. */
const zoneOffsetMs = (at: Date, zone: string): number => {
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone: zone,
    hourCycle: 'h23',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  }).formatToParts(at);
  const get = (t: string) => Number(parts.find((p) => p.type === t)?.value ?? 0);
  const asUTC = Date.UTC(get('year'), get('month') - 1, get('day'), get('hour') % 24, get('minute'), get('second'));
  return asUTC - at.getTime();
};

/**
 * `HH:MM` (the next such time in `zone`, today or tomorrow), or an RFC3339 timestamp, or a
 * date-time without an offset (read in `zone`).
 */
export const parseWhen = (raw: string, zone: string, now: Date): Date => {
  const v = raw.trim();
  if (/^\d{1,2}(:\d{2})?\s*(am|pm)?$/i.test(v)) {
    const { h, m } = parseClock(v, 'at');
    const off = zoneOffsetMs(now, zone);
    const local = new Date(now.getTime() + off);
    let target = Date.UTC(local.getUTCFullYear(), local.getUTCMonth(), local.getUTCDate(), h, m) - off;
    if (target <= now.getTime()) target += 86_400_000;
    // Re-read the offset at the target (a DST change in between).
    const off2 = zoneOffsetMs(new Date(target), zone);
    return new Date(target + off - off2);
  }
  if (/[zZ]$|[+-]\d{2}:?\d{2}$/.test(v)) {
    const d = new Date(v);
    if (Number.isNaN(d.getTime())) throw new SilentError(`"${raw}" is not a time (use HH:MM or RFC3339)`);
    return d;
  }
  const m = /^(\d{4})-(\d{2})-(\d{2})[T ](\d{1,2}):(\d{2})(?::(\d{2}))?$/.exec(v);
  if (m) {
    const naive = Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4]), Number(m[5]), Number(m[6] ?? 0));
    const off = zoneOffsetMs(new Date(naive), zone);
    return new Date(naive - off);
  }
  throw new SilentError(`"${raw}" is not a time (use HH:MM, 2026-12-20T09:00 or RFC3339)`);
};

/* -------------------------------------------------------------------------- */
/* Rendering                                                                  */
/* -------------------------------------------------------------------------- */

type Paint = (s: string) => string;
const palette = (c: boolean) =>
  c
    ? { dim: pc.dim, bold: pc.bold, red: pc.red, green: pc.green, yellow: pc.yellow }
    : { dim: (s: string) => s, bold: (s: string) => s, red: (s: string) => s, green: (s: string) => s, yellow: (s: string) => s };

const stateWord = (a: Automation): string => {
  if (a.approval === 'pending') return 'needs approval';
  if (a.approval === 'rejected') return 'declined';
  return a.enabled ? 'on' : 'off';
};

const runGlyph = (status: AutomationRun['status']): string =>
  ({ queued: '◌', running: '◐', done: '●', failed: '✕', skipped: '○' })[status] ?? '·';

const untilLabel = (iso: string | undefined, now: Date): string => {
  if (!iso) return '';
  const ms = Date.parse(iso) - now.getTime();
  if (!Number.isFinite(ms)) return '';
  if (ms <= 0) return 'now';
  const m = Math.round(ms / 60_000);
  if (m < 60) return `in ${m}m`;
  const h = Math.floor(m / 60);
  if (h < 48) return `in ${h}h ${m % 60}m`;
  return `in ${Math.floor(h / 24)}d ${h % 24}h`;
};

const usd = (v: number): string => (v > 0 ? `$${v.toFixed(2)}` : '$0');

export const formatAutomationList = (list: readonly Automation[], now: Date, colorize: boolean): string => {
  const p = palette(colorize);
  if (list.length === 0) return 'No automations. Create one with `galaxia automations create --name ... --instructions ... --every weekday --at 09:00`.';
  return list
    .map((a) => {
      const state = stateWord(a);
      const tone: Paint = state === 'on' ? p.green : state === 'needs approval' ? p.yellow : p.dim;
      const where = a.captainTitle ? `@${a.captainTitle}` : a.projectName ? `project ${a.projectName}` : '';
      const next = a.enabled && a.nextRunAt ? `next ${untilLabel(a.nextRunAt, now)}` : '';
      const head = `${a.id.slice(0, 8)}  ${p.bold(truncate(a.name, 40))}  ${tone(state)}`;
      const meta = [a.whenSummary || 'On demand', where, next, a.runs30d ? `${a.runs30d} runs/30d ${usd(a.costUsd30d)}` : '']
        .filter(Boolean)
        .join(' · ');
      const reason = a.disabledReason ? `\n          ${p.dim(`turned off: ${a.disabledReason}`)}` : '';
      return `${head}\n          ${p.dim(meta)}${reason}`;
    })
    .join('\n');
};

export const formatRunLine = (r: AutomationRun, now: Date, colorize: boolean): string => {
  const p = palette(colorize);
  const tone: Paint = r.status === 'failed' ? p.red : r.status === 'skipped' ? p.dim : r.status === 'done' ? p.green : p.yellow;
  const when = formatRelativeTime(r.scheduledFor || r.createdAt, now).padEnd(8);
  const bits = [r.triggerKind];
  if ((r.folded ?? 1) > 1) bits.push(`${r.folded} missed runs folded`);
  if (r.threadCode || r.threadId) bits.push(r.threadCode || r.threadId!.slice(0, 8));
  if (r.costUsd > 0) bits.push(usd(r.costUsd));
  const reason = r.reason ? ` — ${r.reason}` : '';
  return `${p.dim(when)} ${tone(`${runGlyph(r.status)} ${r.status}`)}  ${bits.join(' · ')}${reason}`;
};

export const formatAutomationShow = (d: AutomationDetail, now: Date, colorize: boolean): string => {
  const p = palette(colorize);
  const a = d.automation;
  const lines = [
    `${p.bold(a.name)}  ${p.dim(a.id)}`,
    `${stateWord(a)}${a.disabledReason ? ` (${a.disabledReason})` : ''} · ${a.whenSummary || 'On demand'}${a.enabled && a.nextRunAt ? ` · next ${untilLabel(a.nextRunAt, now)}` : ''}`,
    `Runs in: ${a.captainTitle ? `captain ${a.captainTitle}` : `project ${a.projectName ?? a.projectId}`} · ${a.threadMode === 'single' ? 'one standing thread' : 'a new thread each run'}`,
    `Runs as: ${a.runAs.name || a.runAs.userId} · model: ${a.modelKey || "the thread's current model"}${a.maxRunsPerDay ? ` · at most ${a.maxRunsPerDay}/day` : ''}`,
  ];
  if (a.preflight) lines.push(`Run only when: ${a.preflight}`);
  if (a.notifyOnFailure) lines.push('Tells its captain when a run fails');
  lines.push('', p.dim('Instructions'), a.instructions, '', p.dim(`Runs (${a.runs30d} in 30 days, ${usd(a.costUsd30d)})`));
  if (d.runs.length === 0) lines.push('No runs yet.');
  for (const r of d.runs.slice(0, 10)) lines.push(formatRunLine(r, now, colorize));
  if (d.runs.length > 10) lines.push(p.dim(`… ${d.runs.length - 10} more (galaxia automations runs ${a.id.slice(0, 8)})`));
  return lines.join('\n');
};

export const formatWakeupList = (list: readonly ThreadWakeup[], now: Date): string => {
  if (list.length === 0) return 'No pending wake-ups.';
  return list
    .map((w) => {
      const where = w.threadCode || w.threadId.slice(0, 8);
      const label = w.source === 'timer' ? 'reminder' : w.source === 'outcome' ? `outcome check ${w.metric ?? ''}`.trim() : 'scheduled';
      return `${w.id.slice(0, 8)}  ${where}  ${untilLabel(w.fireAt, now).padEnd(10)} ${new Date(w.fireAt).toISOString().slice(0, 16).replace('T', ' ')}Z  ${label}  ${truncate(w.message.replace(/\s+/g, ' '), 60)}`;
    })
    .join('\n');
};

/* -------------------------------------------------------------------------- */
/* Commands                                                                   */
/* -------------------------------------------------------------------------- */

export type AutomationsCommandOptions = GlobalCliOptions & {
  name?: string;
  instructions?: string;
  instructionsFile?: string;
  description?: string;
  project?: string;
  cron?: string;
  every?: string;
  at?: string;
  on?: string;
  once?: string;
  tz?: string;
  mode?: string;
  model?: string;
  route?: string;
  harness?: string;
  maxPerDay?: number | string;
  runWhen?: string;
  notifyOnFailure?: boolean;
  manualOnly?: boolean;
  all?: boolean;
  mine?: boolean;
  limit?: number | string;
  yes?: boolean;
  enabled?: string;
};

const hints = (ref?: string) => ({ feature: 'automations', noun: 'automation', ref, listCommand: 'galaxia automations list' });

/** An automation ref: a full id or an unambiguous id prefix / exact name. */
const resolveAutomationRef = async (
  client: ReturnType<GalaxiaCommandRuntime['createClient']>,
  raw: string | undefined,
  usage: string
): Promise<string> => {
  const v = raw?.trim();
  if (!v) throw new SilentError(`Usage: galaxia automations ${usage}`);
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-/i.test(v) && v.length >= 36) return v;
  const list = await client.listAutomations({ limit: 500 });
  const lower = v.toLowerCase();
  const byPrefix = list.filter((a) => a.id.toLowerCase().startsWith(lower));
  if (byPrefix.length === 1) return byPrefix[0]!.id;
  if (byPrefix.length > 1) throw new SilentError(`"${v}" matches ${byPrefix.length} automations; use more of the id.`);
  const byName = list.filter((a) => a.name.trim().toLowerCase() === lower);
  if (byName.length === 1) return byName[0]!.id;
  return v;
};

const modeOf = (raw: string | undefined): 'new' | 'single' | undefined => {
  const v = raw?.trim().toLowerCase();
  if (!v) return undefined;
  if (v === 'new' || v === 'fresh') return 'new';
  if (v === 'single' || v === 'standing' || v === 'one') return 'single';
  throw new SilentError('--mode must be new (a thread per run) or single (one standing thread)');
};

const instructionsOf = (options: AutomationsCommandOptions, runtime: GalaxiaCommandRuntime): string | undefined => {
  const file = optString(options.instructionsFile);
  if (file) return readTextFile(file, runtime).trim();
  return optString(options.instructions);
};

const defaultCaptain = (runtime: GalaxiaCommandRuntime, options: AutomationsCommandOptions): string | undefined =>
  options.captain?.trim() || runtime.env.GALAXIA_BOT_ID?.trim() || runtime.env.GALAXIA_CAPTAIN_ID?.trim() || undefined;

export const runAutomationsCommand = async (
  args: string[],
  options: AutomationsCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();

  const print = (a: Automation, verb: string): number => {
    if (isJsonMode(options)) {
      writeJson(runtime, a);
      return 0;
    }
    const state = a.approval === 'pending' ? 'waits for your owner to approve it in galaxia (it stays off until then)' : stateWord(a);
    writeLine(runtime, `${verb} ${a.name} (${a.id.slice(0, 8)}): ${a.whenSummary || 'On demand'} · ${state}`);
    if (a.enabled && a.nextRunAt) writeLine(runtime, `Next run ${untilLabel(a.nextRunAt, now)} (${a.nextRunAt}).`);
    return 0;
  };

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const captainRaw = options.all ? undefined : defaultCaptain(runtime, options);
      const captainId = captainRaw ? await resolveCaptainRef(client, captainRaw, runtime, options) : undefined;
      const list = await withApiHints(hints(), () =>
        client.listAutomations({
          captainId,
          projectId: optString(options.project),
          mine: Boolean(options.mine),
          limit: optInt(options.limit, '--limit', 1, 500),
        })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, list);
        return 0;
      }
      writeLine(runtime, formatAutomationList(list, now, colorize));
      return 0;
    }

    case 'show':
    case 'get': {
      const id = await resolveAutomationRef(client, rest[0], 'show <id>');
      const detail = await withApiHints(hints(id), () => client.getAutomation(id));
      if (isJsonMode(options)) {
        writeJson(runtime, detail);
        return 0;
      }
      writeLine(runtime, formatAutomationShow(detail, now, colorize));
      return 0;
    }

    case 'create':
    case 'new':
    case 'add': {
      const name = optString(options.name) ?? (rest.join(' ').trim() || undefined);
      const instructions = instructionsOf(options, runtime);
      if (!name || !instructions) {
        throw new SilentError(
          "Usage: galaxia automations create --name '...' --instructions '...' [--captain <id|me> | --project <id>] [--every weekday --at 09:00 | --cron '0 9 * * 1-5' | --once <time>] [--tz <IANA>]"
        );
      }
      const projectRaw = optString(options.project);
      const input: CreateAutomationInput = {
        name,
        instructions,
        description: optString(options.description),
        threadMode: modeOf(options.mode),
        modelKey: optString(options.model),
        routeId: optString(options.route),
        harness: optString(options.harness) as CreateAutomationInput['harness'],
        maxRunsPerDay: optInt(options.maxPerDay, '--max-per-day', 0, 288),
        preflight: optString(options.runWhen),
        notifyOnFailure: options.notifyOnFailure ? true : undefined,
        triggers: triggersFromFlags(options, runtime) ?? [],
      };
      if (projectRaw) {
        input.targetKind = 'project';
        input.projectId = projectRaw;
      } else {
        const captainRaw = defaultCaptain(runtime, options);
        if (captainRaw) {
          input.targetKind = 'captain';
          input.captainId = await resolveCaptainRef(client, captainRaw, runtime, options);
        } else if (!resolveCurrentThreadId(runtime)) {
          throw new SilentError('Pick where it runs: --captain <id|me> or --project <id>.');
        }
      }
      if (input.triggers.length === 0 && !options.manualOnly) {
        throw new SilentError('Add a schedule (--every weekday --at 09:00, --cron, or --once), or pass --manual-only for Run now only.');
      }
      // One key per distinct request: a retried identical create returns the same automation,
      // anything that differs (name, target, instructions, schedule, settings) is a new one.
      const requestId = `cli-${createHash('sha256').update(JSON.stringify(input)).digest('hex')}`;
      const created = await withApiHints(hints(), () => client.createAutomation(input, requestId));
      return print(created, 'Created');
    }

    case 'update':
    case 'set':
    case 'edit': {
      const id = await resolveAutomationRef(client, rest[0], 'update <id> [flags]');
      const patch: UpdateAutomationInput = {};
      const name = optString(options.name);
      if (name) patch.name = name;
      const instructions = instructionsOf(options, runtime);
      if (instructions) patch.instructions = instructions;
      if (options.description !== undefined) patch.description = String(options.description);
      const mode = modeOf(options.mode);
      if (mode) patch.threadMode = mode;
      if (options.model !== undefined) {
        const m = String(options.model);
        patch.modelKey = m === 'default' || m === 'none' ? '' : m;
        patch.routeId = optString(options.route) ?? '';
        if (options.harness) patch.harness = String(options.harness) as UpdateAutomationInput['harness'];
      }
      if (options.maxPerDay !== undefined) patch.maxRunsPerDay = optInt(options.maxPerDay, '--max-per-day', 0, 288);
      if (options.runWhen !== undefined) patch.preflight = String(options.runWhen) === 'none' ? '' : String(options.runWhen);
      if (options.notifyOnFailure !== undefined) patch.notifyOnFailure = Boolean(options.notifyOnFailure);
      const triggers = triggersFromFlags(options, runtime);
      if (triggers) patch.triggers = triggers;
      if (options.captain) {
        patch.targetKind = 'captain';
        patch.captainId = await resolveCaptainRef(client, options.captain, runtime, options);
      } else if (options.project) {
        patch.targetKind = 'project';
        patch.projectId = String(options.project);
      }
      if (Object.keys(patch).length === 0) {
        throw new SilentError('Nothing to change: pass --name, --instructions, a schedule flag, --mode, --model, --max-per-day or --run-when.');
      }
      const updated = await withApiHints(hints(id), () => client.updateAutomation(id, patch));
      return print(updated, 'Updated');
    }

    case 'enable':
    case 'disable':
    case 'restore': {
      const id = await resolveAutomationRef(client, rest[0], `${subcommand} <id>`);
      const updated = await withApiHints(hints(id), () => client.updateAutomation(id, { enabled: subcommand !== 'disable' }));
      return print(updated, subcommand === 'disable' ? 'Turned off' : 'Turned on');
    }

    case 'run':
    case 'test': {
      const id = await resolveAutomationRef(client, rest[0], `${subcommand} <id>`);
      const run = await withApiHints(hints(id), () => client.runAutomation(id, subcommand === 'test'));
      if (isJsonMode(options)) {
        writeJson(runtime, run);
        return 0;
      }
      if (run.status === 'skipped') writeLine(runtime, `Skipped: ${run.reason ?? ''}`);
      else if (run.status === 'failed') {
        writeLine(runtime, `Failed: ${run.reason ?? 'the run could not start'}`);
        return 1;
      } else writeLine(runtime, `${subcommand === 'test' ? 'Test run' : 'Run'} started${run.threadCode || run.threadId ? ` in ${run.threadCode || run.threadId}` : ''} (run ${run.id.slice(0, 8)}).`);
      return 0;
    }

    case 'runs':
    case 'history':
    case 'events': {
      const id = await resolveAutomationRef(client, rest[0], 'runs <id> [--limit N]');
      const runs = await withApiHints(hints(id), () => client.listAutomationRuns(id, optInt(options.limit, '--limit', 1, 500)));
      if (isJsonMode(options)) {
        writeJson(runtime, runs);
        return 0;
      }
      writeLine(runtime, runs.length === 0 ? 'No runs yet.' : runs.map((r) => formatRunLine(r, now, colorize)).join('\n'));
      return 0;
    }

    case 'approve':
    case 'reject': {
      const id = await resolveAutomationRef(client, rest[0], `${subcommand} <id>`);
      const a = await withApiHints(hints(id), () => client.decideAutomation(id, subcommand === 'approve'));
      return print(a, subcommand === 'approve' ? 'Approved' : 'Declined');
    }

    case 'delete':
    case 'rm': {
      const id = await resolveAutomationRef(client, rest[0], 'delete <id>');
      if (!options.yes && runtime.isTTY && !isJsonMode(options) && !options.ai) {
        const ok = await runtime.confirm(`Delete automation ${id.slice(0, 8)} and its run history?`);
        if (!ok) return 1;
      }
      await withApiHints(hints(id), () => client.deleteAutomation(id));
      if (isJsonMode(options)) writeJson(runtime, { deleted: id });
      else writeLine(runtime, `Deleted ${id.slice(0, 8)}.`);
      return 0;
    }

    default:
      throw new SilentError(`Unknown automations subcommand "${subcommand}". Run \`galaxia automations -h\`.`);
  }
};

/* -------------------------------------------------------------------------- */
/* galaxia wake                                                                   */
/* -------------------------------------------------------------------------- */

export type WakeCommandOptions = GlobalCliOptions & {
  message?: string;
  thread?: string;
  tz?: string;
  all?: boolean;
};

const MAX_WAKE_MS = 7 * 86_400_000;

export const runWakeCommand = async (
  args: string[],
  options: WakeCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const now = runtime.now();
  const wakeHints = (ref?: string) => ({ feature: 'wake-ups', noun: 'wake-up', ref, listCommand: 'galaxia wake list' });

  const threadOf = async (): Promise<string> => {
    const raw = optString(options.thread);
    if (raw) return resolveThreadId(client, raw, runtime, options);
    const self = resolveCurrentThreadId(runtime);
    if (!self) throw new SilentError('Run this inside a galaxia thread, or pass --thread <TH-n|id>.');
    return self;
  };

  switch (subcommand) {
    case 'in':
    case 'at': {
      const when = rest.join(' ').trim();
      const message = optString(options.message);
      if (!when || !message) {
        throw new SilentError(`Usage: galaxia wake ${subcommand} ${subcommand === 'in' ? '<2h|30m|1d>' : '<HH:MM|RFC3339>'} --message '<what to do then>'`);
      }
      const fireAt =
        subcommand === 'in'
          ? new Date(now.getTime() + parseDuration(when))
          : parseWhen(when, optString(options.tz) ?? localZone(runtime), now);
      const ahead = fireAt.getTime() - now.getTime();
      if (ahead < 60_000) throw new SilentError('A wake-up must be at least 1 minute from now.');
      if (ahead > MAX_WAKE_MS) throw new SilentError('A wake-up can be at most 7 days from now.');
      const threadId = await threadOf();
      const w = await withApiHints(wakeHints(), () =>
        client.createThreadWakeup(threadId, { fireAt: fireAt.toISOString().replace(/\.\d+Z$/, 'Z'), message })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, w);
        return 0;
      }
      writeLine(runtime, `Wake-up set for ${w.fireAt} (${untilLabel(w.fireAt, now)}) on ${w.threadCode || w.threadId.slice(0, 8)} (${w.id.slice(0, 8)}). End your turn; this thread will be woken with the message.`);
      return 0;
    }

    case undefined:
    case 'list':
    case 'ls': {
      const threadRaw = optString(options.thread);
      const threadId = threadRaw ? await resolveThreadId(client, threadRaw, runtime, options) : options.all ? undefined : resolveCurrentThreadId(runtime);
      const list = await withApiHints(wakeHints(), () => client.listWakeups(threadId ? { threadId } : undefined));
      if (isJsonMode(options)) {
        writeJson(runtime, list);
        return 0;
      }
      writeLine(runtime, formatWakeupList(list, now));
      return 0;
    }

    case 'cancel':
    case 'rm':
    case 'stop': {
      const ref = rest[0]?.trim();
      if (!ref || ref === 'all') {
        const threadId = await threadOf();
        const res = await withApiHints(wakeHints(), () => client.stopThreadWakeups(threadId));
        if (isJsonMode(options)) writeJson(runtime, res);
        else writeLine(runtime, res.cancelled === 0 ? 'No pending wake-ups.' : `Cancelled ${res.cancelled} wake-up${res.cancelled === 1 ? '' : 's'}.`);
        return 0;
      }
      let id = ref;
      if (ref.length < 36) {
        const threadId = resolveCurrentThreadId(runtime);
        const list = await client.listWakeups(threadId ? { threadId } : undefined);
        const hit = list.filter((w) => w.id.startsWith(ref));
        if (hit.length === 1) id = hit[0]!.id;
        else if (hit.length > 1) throw new SilentError(`"${ref}" matches ${hit.length} wake-ups; use more of the id.`);
      }
      await withApiHints(wakeHints(id), () => client.cancelWakeup(id));
      if (isJsonMode(options)) writeJson(runtime, { cancelled: id });
      else writeLine(runtime, `Cancelled ${id.slice(0, 8)}.`);
      return 0;
    }

    default:
      throw new SilentError(`Unknown wake subcommand "${subcommand}". Use: galaxia wake in|at|list|cancel.`);
  }
};

export const registerAutomationsCommands = (cli: CAC, runtime: GalaxiaCommandRuntime): void => {
  cli
    .command('automations [...args]', 'Automations: stored prompts that run on a schedule or on demand')
    .alias('automation')
    .alias('auto')
    .option('--name <name>', 'Name (create, update)')
    .option('--instructions <text>', 'What it does each run (create, update)')
    .option('--instructions-file <path|->', 'Read the instructions from a file or stdin')
    .option('--description <text>', 'One-line description')
    .option('--project <id>', 'Run in a project (a thread per run) instead of a captain')
    .option('--cron <expr>', "5-field cron, e.g. '0 9 * * 1-5' (at most every 5 minutes)")
    .option('--every <unit>', 'weekday | day | week | weekend | hour')
    .option('--at <HH:MM>', 'Time of day for --every (minute past the hour for --every hour)')
    .option('--on <day>', 'Weekday for --every week (mon … sun)')
    .option('--once <time>', 'Run once at HH:MM or an RFC3339 time')
    .option('--tz <IANA>', 'Timezone of the schedule (default: yours)')
    .option('--mode <mode>', 'new (a thread per run) | single (one standing thread)')
    .option('--model <key>', "Pin a model ('default' = the thread's current model)")
    .option('--route <id>', 'Route of the pinned model')
    .option('--harness <id>', 'Harness of the pinned model')
    .option('--max-per-day <n>', 'Cap runs per day; over it a run is recorded as skipped (0 = no cap)')
    .option('--run-when <text>', "Only run when this holds; the agent checks it first ('none' clears)")
    .option('--notify-on-failure', 'Tell the captain when a run fails')
    .option('--manual-only', 'No schedule: Run now only (create)')
    .option('--all', 'Every automation you can see (list)')
    .option('--mine', 'Only automations you own (list)')
    .option('--limit <n>', 'Max rows (list, runs)')
    .option('--yes', 'Skip the delete confirmation')
    .action((args: string[] | undefined, options: AutomationsCommandOptions) =>
      runAutomationsCommand((args ?? []).map(String), options, runtime)
    );

  cli
    .command('wake [...args]', 'Wake this thread later: a reminder you set for yourself (at most 7 days out)')
    .option('--message <text>', 'What to do when it wakes (in, at)')
    .option('--thread <id>', 'Thread to wake or list (default: the current thread)')
    .option('--tz <IANA>', 'Timezone of an HH:MM time (default: yours)')
    .option('--all', "Every pending wake-up you can see (list)")
    .action((args: string[] | undefined, options: WakeCommandOptions) =>
      runWakeCommand((args ?? []).map(String), options, runtime)
    );
};
