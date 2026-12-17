import type {
  Outcome,
  OutcomeDefinition,
  OutcomeDefinitionInput,
  OutcomeDetail,
  OutcomeEvent,
  OutcomeReading,
  OutcomeStatus,
  ReadingWindowInput,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { withApiHints } from '../cli/api-errors';
import { writeJson, writeLine } from '../cli/ai-output';
import { optInt, optList, optString } from '../cli/args';
import { SilentError } from '../errors';
import { resolveCaptainRef, type GlobalCliOptions, type TonCommandRuntime } from '../runtime';
import { formatRelativeTime, truncate } from '../ui/format';

export type OutcomesCommandOptions = GlobalCliOptions & {
  metric?: string;
  unit?: string;
  direction?: string;
  kind?: string;
  baseline?: string | number;
  target?: string | number;
  goal?: string;
  title?: string;
  cadence?: string;
  budget?: string;
  oneTime?: string | number;
  recurring?: string | number;
  period?: string;
  amount?: string | number;
  reason?: string;
  note?: string;
  source?: string;
  at?: string;
  task?: string | string[];
  after?: string | string[];
  summary?: string;
  report?: string;
  evidence?: string | string[];
  thread?: string | number;
  issue?: string | number;
  unlink?: boolean;
  status?: string;
  mine?: boolean;
  others?: boolean;
  range?: string;
  edit?: string;
  delete?: string;
  limit?: number | string;
  stat?: string;
  window?: string;
  population?: string;
  command?: string;
  minN?: number | string;
  days?: number | string;
  windowStart?: string;
  windowEnd?: string;
  n?: number | string;
  under?: number | string;
  approve?: boolean;
  decline?: boolean;
};

const USAGE = `outcomes <command> [options]

An outcome is one measurable goal a captain owns: a metric with a baseline and a target,
readings it records on its own cadence, a USD budget and a task plan. One-time goals are reached
once, then completed; ongoing goals are reached, then held. The owner decides on cards in the
captain's chat: Track goal, then the goal and budget. Nothing is created or spent before those
clicks.

Commands (the captain's sequence):
  propose --metric '<name>' --unit <u> --direction lower|higher [--baseline N] [--target N]
          [--kind one-time|ongoing] [--cadence daily] [--budget 240+8/mo]   Track goal / Dismiss card
          How it's measured (the owner approves it with Track goal):
          --stat p90 --window 14d --population '<what is counted>' --source '<where from>'
          [--command '<reproducible command>'] [--min-n 100]   (baseline window: --days 14 --n 339)
  measure <OC-n> <value> --days 14 | --window-start <t> --window-end <t>  --n <sample> [--note '...'] [--at <time>]
          Record a reading. One measured differently from the definition is kept but OFF-DEFINITION:
          off the chart, never moves the status. If you can't measure it as defined, say so instead.
  set-goal <OC-n> --target N                      Set or move the target
  set-tasks <OC-n> --task 'key:Title:effect:cost' ... [--after key=dep,dep]   The plan (a flow; crew join
          with --flow --step). Mark only real dependencies; independent tasks run in parallel.
  propose-budget <OC-n> --one-time 240 [--recurring 8 --period monthly] [--reason '...']
  request-budget <OC-n> --amount N --reason '...'   More budget (paused, or running low)
  complete <OC-n> --report '...' [--evidence <url|path> ...]   Acceptance report (the owner confirms)
  readings <OC-n> [--edit <id> <value>] [--delete <id>]
  link <OC-n> --thread <TH-n> | --issue <code> [--unlink]
  update <OC-n> [--title] [--unit] [--kind] [--cadence] [--summary '<plan change>']
  update <OC-n> --stat … --window … [--population …] [--source …] --reason '...'   Change how it's
          measured: a card the owner approves; then re-measure the baseline under the new version

Read:
  list [--captain <id|me>] [--status <s>] [--mine|--others]
  show <OC-n> [--range 7d|30d|90d|all]

People (cards do the same in the UI):
  track | dismiss | pause | resume | stop <OC-n>
  decide-definition <OC-n> --approve | --decline [--note '...']`;

const STATUSES = ['proposed', 'scoping', 'awaiting_approval', 'running', 'met_monitoring', 'paused_budget', 'paused', 'completed', 'stopped', 'open', 'closed', 'all'];

const STATUS_LABEL: Record<string, string> = {
  proposed: 'proposed',
  scoping: 'scoping',
  awaiting_approval: 'awaiting approval',
  running: 'running',
  met_monitoring: 'target met · monitoring',
  paused_budget: 'paused · budget',
  paused: 'paused',
  completed: 'completed',
  stopped: 'stopped',
  dismissed: 'dismissed',
};

/* -------------------------------------------------------------------------- */
/* Parsing                                                                    */
/* -------------------------------------------------------------------------- */

/** `--kind one-time|ongoing` (also one_time, once, keep, hold) → the protocol value. */
export const parseKind = (raw: string | undefined): 'one_time' | 'ongoing' | undefined => {
  const text = raw?.trim().toLowerCase();
  if (!text) return undefined;
  if (['one-time', 'one_time', 'onetime', 'once', 'one'].includes(text)) return 'one_time';
  if (['ongoing', 'keep', 'hold', 'continuous'].includes(text)) return 'ongoing';
  throw new SilentError(`--kind is one-time or ongoing (got "${raw}")`);
};

const KIND_LABEL: Record<string, string> = { one_time: 'one-time', ongoing: 'ongoing' };

export const parseNumber = (raw: string | number | undefined, flag: string): number | undefined => {
  if (raw === undefined || raw === '') return undefined;
  const n = typeof raw === 'number' ? raw : Number(String(raw).replace(/[$,\s]/g, ''));
  if (!Number.isFinite(n)) throw new SilentError(`${flag} must be a number (got "${raw}")`);
  return n;
};

const STATS = ['p50', 'p90', 'p95', 'p99', 'mean', 'count', 'sum', 'rate', 'value', 'median', 'average', 'avg'];

/** The definition flags (`--stat --window --population --source --command --min-n`), or undefined. */
export const parseDefinition = (options: OutcomesCommandOptions): OutcomeDefinitionInput | undefined => {
  const stat = optString(options.stat);
  const window = optString(options.window);
  const population = optString(options.population);
  const source = optString(options.source);
  const command = optString(options.command);
  const minSample = optInt(options.minN, '--min-n', 0);
  if (!stat && !window && !population && !command && minSample === undefined) return undefined;
  if (!stat) throw new SilentError(`--stat is required with a definition (${STATS.slice(0, 9).join(', ')})`);
  if (!STATS.includes(stat.toLowerCase())) throw new SilentError(`--stat ${stat}: use ${STATS.slice(0, 9).join(', ')}`);
  if (!window) throw new SilentError('--window is required with a definition: a rolling window (14d), a calendar period (week, month) or point');
  if (!population && !source && !command) {
    throw new SilentError("Say what is counted (--population '...') or where it comes from (--source '...' / --command '...')");
  }
  return { statistic: stat.toLowerCase(), window, population, source, command, minSample };
};

/** The window and sample of a reading: `--days N` or `--window-start/--window-end`, and `--n`. */
export const parseReadingWindow = (options: OutcomesCommandOptions): ReadingWindowInput => {
  const days = optInt(options.days, '--days', 1, 3650);
  const windowStart = optString(options.windowStart);
  const windowEnd = optString(options.windowEnd);
  if (days !== undefined && windowStart) throw new SilentError('Give the window as --days or as --window-start/--window-end, not both');
  if (windowEnd && !windowStart) throw new SilentError('--window-end needs --window-start');
  const sampleSize = optInt(options.n, '--n', 0);
  const out: ReadingWindowInput = {};
  if (days !== undefined) out.windowDays = days;
  if (windowStart) out.windowStart = windowStart;
  if (windowEnd) out.windowEnd = windowEnd;
  if (sampleSize !== undefined) out.sampleSize = sampleSize;
  return out;
};

const WINDOW_LABEL = (d: OutcomeDefinition): string => {
  const w = d.window;
  if (w.kind === 'rolling') return `rolling ${w.days} ${w.days === 1 ? 'day' : 'days'}`;
  if (w.kind === 'calendar') return `calendar ${w.period}`;
  return 'point in time';
};

/** The definition on one line: "p90 · rolling 14 days · merged MRs · n ≥ 100 · source: GitLab CI". */
export const formatDefinition = (d: OutcomeDefinition | null | undefined): string => {
  if (!d) return 'not set';
  const parts: string[] = [d.statistic, WINDOW_LABEL(d)];
  if (d.population) parts.push(d.population);
  if (d.minSample) parts.push(`n ≥ ${d.minSample}`);
  if (d.source) parts.push(`source: ${d.source}`);
  return parts.join(' · ');
};

/** "Dec 3 → Dec 17 · n=360" for a reading's window and sample ("window not recorded" before TON-192). */
export const formatReadingWindow = (r: OutcomeReading): string => {
  const day = (iso: string) => iso.slice(0, 10);
  const parts: string[] = [];
  if (r.windowStart && r.windowEnd) parts.push(`${day(r.windowStart)}→${day(r.windowEnd)}`);
  if (r.sampleSize != null) parts.push(`n=${r.sampleSize}`);
  if (parts.length === 0) return r.conformance === 'unknown' ? 'window not recorded' : '';
  return parts.join(' ');
};

/** `--budget 240`, `240+8/mo`, `240+20/wk`, `8/mo` → amounts. */
export const parseBudget = (
  raw: string | undefined
): { oneTimeUsd: number; recurringUsd?: number; recurringPeriod?: 'weekly' | 'monthly' } | undefined => {
  const text = raw?.trim();
  if (!text) return undefined;
  const parts = text.split('+').map((p) => p.trim()).filter(Boolean);
  let oneTime = 0;
  let recurring: number | undefined;
  let period: 'weekly' | 'monthly' | undefined;
  for (const part of parts) {
    const m = /^\$?([\d.,]+)\s*(?:\/\s*(mo|month|monthly|m|wk|week|weekly|w))?$/i.exec(part);
    if (!m) throw new SilentError(`--budget "${raw}": use 240, 240+8/mo or 240+20/wk`);
    const value = Number(m[1]!.replace(/,/g, ''));
    if (!Number.isFinite(value)) throw new SilentError(`--budget "${raw}": ${m[1]} is not a number`);
    if (m[2]) {
      recurring = value;
      period = /^w/i.test(m[2]) ? 'weekly' : 'monthly';
    } else {
      oneTime += value;
    }
  }
  return { oneTimeUsd: oneTime, recurringUsd: recurring, recurringPeriod: period };
};

/**
 * `--task 'key:Title:effect:cost'` (key, effect and cost optional; `|` separates too). A key may
 * name what it waits on like a flow step: `'shard-e2e<cache-deps,drop-checks:Shard e2e:-1 min:25'`.
 */
export const parseTaskSpec = (
  raw: string
): { key?: string; title: string; effect?: string; costUsd?: number; after?: string[] } => {
  let text = raw.trim();
  if (!text) throw new SilentError('Empty --task');
  // `key<pred,pred:...`: dependencies in the key, as in `ton flows create --step`.
  let after: string[] | undefined;
  const dep = /^([a-z0-9][a-z0-9_-]{0,31})<([a-z0-9_,\s-]+?)([:|])/i.exec(text);
  if (dep) {
    after = dep[2]!.split(',').map((k) => k.trim().toLowerCase()).filter(Boolean);
    text = `${dep[1]}${dep[3]}${text.slice(dep[0].length)}`;
  }
  const sep = text.includes('|') ? '|' : ':';
  const parts = text.split(sep).map((p) => p.trim());
  let key: string | undefined;
  if (parts.length > 1 && /^[a-z0-9][a-z0-9_-]{0,31}$/i.test(parts[0]!) && sep === ':') {
    key = parts.shift()!.toLowerCase();
  } else if (sep === '|' && parts.length === 4) {
    key = parts.shift()!.toLowerCase() || undefined;
  }
  const [title = '', effect, cost] = parts;
  if (!title) throw new SilentError(`--task "${raw}": the title is empty`);
  const costUsd = cost ? parseNumber(cost, '--task cost') : undefined;
  if (after?.length && !key) throw new SilentError(`--task "${raw}": a task with dependencies needs a key ('key<dep:Title')`);
  return after?.length ? { key, title, effect: effect || undefined, costUsd, after } : { key, title, effect: effect || undefined, costUsd };
};

/** `--after shard-e2e=cache-deps,drop-checks` (repeatable): dependencies by task key. */
export const parseAfterSpecs = (raw: readonly string[]): Map<string, string[]> => {
  const out = new Map<string, string[]>();
  for (const spec of raw) {
    const m = /^\s*([a-z0-9][a-z0-9_-]{0,31})\s*=\s*([a-z0-9_,\s-]+)$/i.exec(spec);
    if (!m) throw new SilentError(`--after "${spec}": use <task-key>=<key>[,<key>]`);
    const deps = m[2]!.split(',').map((k) => k.trim().toLowerCase()).filter(Boolean);
    out.set(m[1]!.toLowerCase(), [...(out.get(m[1]!.toLowerCase()) ?? []), ...deps]);
  }
  return out;
};

const outcomeRef = (raw: string | undefined, usage: string): string => {
  const ref = raw?.trim();
  if (!ref) throw new SilentError(`Usage: ton outcomes ${usage}`);
  return /^\d+$/.test(ref) ? `OC-${ref}` : ref;
};

/* -------------------------------------------------------------------------- */
/* Formatting                                                                 */
/* -------------------------------------------------------------------------- */

const fmtNum = (v: number | null | undefined): string => {
  if (v === null || v === undefined || !Number.isFinite(v)) return '–';
  if (Number.isInteger(v) || Math.abs(v) >= 100) return String(Math.round(v));
  return String(Math.round(v * 100) / 100);
};

export const fmtValue = (v: number | null | undefined, unit?: string): string => {
  const n = fmtNum(v);
  if (n === '–') return n;
  const u = (unit ?? '').trim();
  if (!u) return n;
  if (u === '%') return `${n}%`;
  return `${n} ${u}`;
};

const fmtUsd = (v: number | undefined): string => {
  if (v === undefined || !Number.isFinite(v)) return '$0';
  return v < 10 && !Number.isInteger(v) ? `$${v.toFixed(2)}` : `$${Math.round(v)}`;
};

const towards = (change: number, direction: string) => (direction === 'higher' ? change > 0 : change < 0);

export const formatOutcomeLine = (o: Outcome, colorize: boolean): string => {
  const p = pc.createColors(colorize);
  const status = STATUS_LABEL[o.status] ?? o.status;
  const value = o.current != null ? fmtValue(o.current, o.unit) : 'no readings';
  const target = o.target != null ? ` → ${fmtValue(o.target, o.unit)}` : '';
  let change = '';
  if (o.weekChange) {
    const arrow = o.weekChange < 0 ? '↓' : '↑';
    const text = `${arrow}${fmtNum(Math.abs(o.weekChange))} wk`;
    change = ` ${towards(o.weekChange, o.direction) ? p.green(text) : p.dim(text)}`;
  }
  const budget = o.budget.approved
    ? `spent ${fmtUsd(o.budget.spentUsd)} of ${fmtUsd(o.budget.totalUsd)}`
    : o.budget.pendingRequest
      ? `budget ${fmtUsd(o.budget.pendingRequest.oneTimeUsd)} requested`
      : 'no budget';
  const captain = o.captain?.title ? p.dim(` · ${o.captain.title}`) : '';
  return `${p.bold(o.code.padEnd(6))} ${truncate(o.metric, 34).padEnd(34)} ${value}${target}${change}  ${p.dim(status)} · ${budget}${captain}`;
};

export const formatOutcomeList = (list: readonly Outcome[], colorize: boolean): string => {
  if (list.length === 0) return 'No outcomes. Propose one with `ton outcomes propose --metric ... --unit ... --direction lower|higher`.';
  return list.map((o) => formatOutcomeLine(o, colorize)).join('\n');
};

/** Readings inside a range (`7d`, `30d`, `90d`, `all`). */
export const readingsInRange = (readings: readonly OutcomeReading[], range: string | undefined, now: Date): OutcomeReading[] => {
  const r = (range ?? '30d').toLowerCase();
  if (r === 'all') return [...readings];
  const days = Number(/^(\d+)d$/.exec(r)?.[1]);
  if (!Number.isFinite(days) || days <= 0) throw new SilentError(`--range must be 7d, 30d, 90d or all (got "${range}")`);
  const from = now.getTime() - days * 86400000;
  return readings.filter((x) => Date.parse(x.measuredAt) >= from);
};

/** A reading counts (chart, change, status) when it conforms and is under the current version. */
export const countsReading = (r: OutcomeReading, version: number): boolean =>
  r.conformance !== 'off' && (r.definitionVersion == null || r.definitionVersion === version);

/** A one-line ascii sparkline (8 levels) for the terminal. */
export const sparkline = (values: readonly number[]): string => {
  if (values.length === 0) return '';
  const bars = '▁▂▃▄▅▆▇█';
  const min = Math.min(...values);
  const max = Math.max(...values);
  const span = max - min || 1;
  return values.map((v) => bars[Math.min(7, Math.floor(((v - min) / span) * 7.999))]).join('');
};

export const formatOutcomeShow = (d: OutcomeDetail, now: Date, colorize: boolean, range?: string): string => {
  const p = pc.createColors(colorize);
  const o = d.outcome;
  const lines: string[] = [];
  lines.push(`${p.bold(o.title)}  ${p.dim(o.code)}`);
  lines.push(
    `${STATUS_LABEL[o.status] ?? o.status} · ${KIND_LABEL[o.kind] ?? 'one-time'}${o.captain?.title ? ` · ${o.captain.title}` : ''}${o.cadence ? ` · checks ${o.cadence}` : ''}`
  );
  lines.push('');
  const version = o.definitionVersion ?? 1;
  const inRange = readingsInRange(d.readings, range, now).filter((r) => countsReading(r, version));
  lines.push(
    `${o.metric}: ${p.bold(fmtValue(o.current, o.unit))}  baseline ${fmtValue(o.baseline, o.unit)} · target ${fmtValue(o.target, o.unit)} (${o.direction} is better)` +
      (o.progress != null ? ` · ${Math.round(o.progress * 100)}% of the way` : '')
  );
  if (o.definition) {
    lines.push(
      `Measured as (v${o.definitionVersion ?? 1}): ${formatDefinition(o.definition)}` +
        (o.definition.derived ? p.dim(' · guessed from the title, confirm with `ton outcomes update --stat … --window …`') : '')
    );
    if (o.definition.command) lines.push(p.dim(`  ${o.definition.command}`));
  }
  if (o.pendingDefinition) {
    lines.push(p.yellow(`  Definition change waiting for the owner: ${formatDefinition(o.pendingDefinition.definition)}${o.pendingDefinition.reason ? ` · ${o.pendingDefinition.reason}` : ''}`));
  }
  const offCount = d.readings.filter((r) => r.conformance === 'off').length;
  if (offCount > 0) lines.push(p.dim(`  ${offCount} off-definition reading${offCount === 1 ? '' : 's'} kept off the chart (\`ton outcomes readings ${o.code}\`)`));
  if (inRange.length > 0) {
    const first = inRange[0]!;
    const delta = (inRange[inRange.length - 1]!.value - first.value);
    lines.push(
      `${sparkline(inRange.map((r) => r.value))}  ${inRange.length} readings in ${range ?? '30d'}` +
        (inRange.length > 1 ? ` · ${delta < 0 ? '↓' : '↑'}${fmtNum(Math.abs(delta))} since ${first.measuredAt.slice(0, 10)}` : '')
    );
  }
  const b = o.budget;
  lines.push(
    b.approved
      ? `Budget: spent ${fmtUsd(b.spentUsd)} of ${fmtUsd(b.totalUsd)}` +
          (b.recurringUsd ? ` · +${fmtUsd(b.recurringUsd)}/${b.recurringPeriod === 'weekly' ? 'wk' : 'mo'}` : '') +
          (b.nextResetAt ? ` · resets ${b.nextResetAt.slice(0, 10)}` : '')
      : 'Budget: none approved (measure and plan only)'
  );
  if (b.pendingRequest) {
    lines.push(
      p.yellow(`  Waiting for the owner: ${fmtUsd(b.pendingRequest.oneTimeUsd)}${b.pendingRequest.recurringUsd ? ` + ${fmtUsd(b.pendingRequest.recurringUsd)}/${b.pendingRequest.recurringPeriod === 'weekly' ? 'wk' : 'mo'}` : ''}${b.pendingRequest.reason ? ` · ${b.pendingRequest.reason}` : ''}`)
    );
  }
  if (o.pendingCompletion) lines.push(p.yellow(`  Completion proposed: ${o.pendingCompletion.summary}`));
  if (o.tasks.length > 0) {
    lines.push('', 'Plan:');
    for (const t of o.tasks) {
      const mark = t.status === 'done' ? '●' : t.status === 'in_progress' ? '◐' : t.status === 'cancelled' ? '⊘' : '○';
      lines.push(`  ${mark} ${t.title}${t.effect ? p.dim(`  ${t.effect}`) : ''}${t.costUsd ? p.dim(`  ~${fmtUsd(t.costUsd)}`) : ''}  ${p.dim(`[${t.key}]`)}`);
    }
  }
  if (o.links.length > 0) {
    lines.push('', 'Work:');
    for (const l of o.links) {
      if (l.kind === 'thread') {
        lines.push(`  ${l.code ?? l.id.slice(0, 8)} ${truncate(l.title ?? '', 48)} ${p.dim(l.status)}${l.costUsd ? p.dim(` · ${fmtUsd(l.costUsd)}`) : ''}`);
      } else {
        lines.push(`  ${l.code} ${truncate(l.title, 48)} ${p.dim(l.status)}`);
      }
    }
  }
  if (d.events.length > 0) {
    lines.push('', 'Activity:');
    for (const ev of d.events.slice(-8).reverse()) {
      lines.push(`  ${p.dim(formatRelativeTime(ev.createdAt, now).padEnd(8))} ${describeOutcomeEvent(ev, o.unit)}`);
    }
  }
  return lines.join('\n');
};

export const describeOutcomeEvent = (ev: OutcomeEvent, unit?: string): string => {
  const who = ev.actorName || ev.actorKind;
  const n = (k: string) => (typeof ev.data?.[k] === 'number' ? (ev.data[k] as number) : undefined);
  switch (ev.kind) {
    case 'reading':
      return ev.data?.conformance === 'off'
        ? `${who} recorded ${fmtValue(n('value'), unit)} OFF-DEFINITION (${String(ev.data.offReason ?? '')})${ev.summary ? ` · ${ev.summary}` : ''}`
        : `${who} recorded ${fmtValue(n('value'), unit)}${ev.summary ? ` · ${ev.summary}` : ''}`;
    case 'definition_requested':
      return `${who} proposed measuring it as ${String(ev.data?.definition ?? '')}${ev.summary ? ` · ${ev.summary}` : ''}`;
    case 'definition_changed':
      return `${who} approved definition v${n('version') ?? '?'}: ${String(ev.data?.definition ?? '')}`;
    case 'definition_confirmed':
      return `${who} confirmed the definition: ${String(ev.data?.definition ?? '')}`;
    case 'definition_declined':
      return `${who} kept the current definition${ev.summary ? ` · “${ev.summary}”` : ''}`;
    case 'budget_requested':
      return `${who} asked for ${fmtUsd(n('oneTimeUsd'))}${ev.summary ? ` · ${ev.summary}` : ''}`;
    case 'budget_approved':
      return `${who} approved ${fmtUsd(n('oneTimeUsd'))}`;
    case 'budget_rejected':
      return `${who} declined the budget`;
    case 'goal_set':
      return n('target') === undefined && n('baseline') !== undefined
        ? `${who} set the baseline to ${fmtValue(n('baseline'), unit)}${n('version') ? ` (v${n('version')})` : ''}`
        : `${who} set the target to ${fmtValue(n('target'), unit)}`;
    default:
      return `${who} ${String(ev.kind).replace(/_/g, ' ')}${ev.summary ? ` · ${ev.summary}` : ''}`;
  }
};

/* -------------------------------------------------------------------------- */
/* Command                                                                    */
/* -------------------------------------------------------------------------- */

const hints = (ref?: string) => ({ feature: 'outcomes', noun: 'outcome', ref, listCommand: 'ton outcomes list' });

export const runOutcomesCommand = async (
  args: string[],
  options: OutcomesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();

  const print = (o: Outcome, verb: string): number => {
    if (isJsonMode(options)) {
      writeJson(runtime, o);
      return 0;
    }
    writeLine(runtime, `${verb} ${o.code}`);
    writeLine(runtime, formatOutcomeLine(o, colorize));
    return 0;
  };

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const captainRaw = optString(options.captain);
      const captainId = captainRaw ? await resolveCaptainRef(client, captainRaw, runtime, options) : undefined;
      let status = optString(options.status);
      if (status === 'budget') status = 'paused_budget';
      if (status && !STATUSES.includes(status)) throw new SilentError(`--status must be one of ${STATUSES.join(', ')}`);
      const list = await withApiHints(hints(), () =>
        client.listOutcomes({
          captainId,
          status: status as never,
          startedBy: options.mine ? 'mine' : options.others ? 'others' : undefined,
          limit: optInt(options.limit, '--limit', 1, 200),
        })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, list);
        return 0;
      }
      writeLine(runtime, formatOutcomeList(list, colorize));
      return 0;
    }

    case 'show':
    case 'get': {
      const ref = outcomeRef(rest[0], 'show <OC-n>');
      const detail = await withApiHints(hints(ref), () => client.getOutcome(ref));
      if (isJsonMode(options)) {
        writeJson(runtime, detail);
        return 0;
      }
      writeLine(runtime, formatOutcomeShow(detail, now, colorize, optString(options.range)));
      return 0;
    }

    case 'propose':
    case 'track-metric':
    case 'create': {
      const metric = optString(options.metric) ?? (rest.join(' ').trim() || undefined);
      if (!metric) throw new SilentError("Usage: ton outcomes propose --metric '<name>' --unit <u> --direction lower|higher [--baseline N]");
      const direction = optString(options.direction) ?? 'lower';
      if (!['lower', 'higher', 'down', 'up'].includes(direction)) throw new SilentError('--direction is lower or higher');
      const budget = parseBudget(optString(options.budget));
      const definition = parseDefinition(options);
      const baselineWindow = parseReadingWindow(options);
      const captainRaw = optString(options.captain);
      const captainId = captainRaw ? await resolveCaptainRef(client, captainRaw, runtime, options) : undefined;
      const created = await withApiHints(hints(), () =>
        client.createOutcome({
          captainId,
          metric,
          unit: optString(options.unit),
          direction: (direction === 'up' ? 'higher' : direction === 'down' ? 'lower' : direction) as 'lower' | 'higher',
          kind: parseKind(optString(options.kind)),
          baseline: parseNumber(options.baseline, '--baseline') ?? null,
          target: parseNumber(options.target, '--target') ?? null,
          cadence: optString(options.cadence) as never,
          title: optString(options.title),
          goal: optString(options.goal),
          budgetOneTimeUsd: budget?.oneTimeUsd,
          budgetRecurringUsd: budget?.recurringUsd,
          budgetRecurringPeriod: budget?.recurringPeriod,
          ...(definition ? { definition } : {}),
          ...(Object.keys(baselineWindow).length > 0 ? { baselineWindow } : {}),
        })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, created);
        return 0;
      }
      writeLine(
        runtime,
        created.status === 'proposed'
          ? `Proposed ${created.code}: a Track goal / Dismiss card is in the chat. Nothing is tracked until the owner clicks Track goal.`
          : `Tracking ${created.code}.`
      );
      if (created.definition) writeLine(runtime, `Measured as: ${formatDefinition(created.definition)}`);
      writeLine(runtime, formatOutcomeLine(created, colorize));
      return 0;
    }

    case 'measure':
    case 'record': {
      const ref = outcomeRef(rest[0], 'measure <OC-n> <value> [--note ...]');
      const value = parseNumber(rest[1], '<value>');
      if (value === undefined) throw new SilentError('Usage: ton outcomes measure <OC-n> <value> [--note ...]');
      const version = optInt(options.under, '--under', 1);
      const reading = await withApiHints(hints(ref), () =>
        client.recordOutcomeReading(ref, {
          value,
          note: optString(options.note),
          source: optString(options.source),
          measuredAt: optString(options.at),
          ...parseReadingWindow(options),
          ...(version !== undefined ? { definitionVersion: version } : {}),
        })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, reading);
        return 0;
      }
      if (reading.conformance === 'off') {
        // The server kept it, flagged: say why so the captain re-measures (or proposes a new definition).
        writeLine(runtime, `Recorded ${fmtNum(reading.value)} on ${ref} as OFF-DEFINITION: ${reading.offReason ?? 'measured differently'}.`);
        writeLine(
          runtime,
          `It stays in Activity but off the chart and the weekly change, and it doesn't move the status. Measure as the definition says (\`ton outcomes show ${ref}\`) and record it again, or propose a new definition with \`ton outcomes update ${ref} --stat … --window … --reason '...'\`.`
        );
        return 0;
      }
      const details = [formatReadingWindow(reading), reading.note ?? ''].filter(Boolean);
      writeLine(runtime, `Recorded ${fmtNum(reading.value)} on ${ref}${details.length ? ` (${details.join(' · ')})` : ''}`);
      return 0;
    }

    case 'readings': {
      const ref = outcomeRef(rest[0], 'readings <OC-n> [--edit <id> <value>] [--delete <id>]');
      const editId = optString(options.edit);
      const delId = optString(options.delete);
      if (editId || delId) {
        const id = (editId ?? delId)!;
        const detail = await withApiHints(hints(ref), () => client.getOutcome(ref));
        const match = detail.readings.find((r) => r.id === id || r.id.startsWith(id));
        if (!match) throw new SilentError(`No reading ${id} on ${ref}`);
        if (delId) {
          await client.editOutcomeReading(detail.outcome.id, match.id, { delete: true });
          writeLine(runtime, `Deleted reading ${match.id.slice(0, 8)}`);
          return 0;
        }
        const value = parseNumber(rest[1], '<value>');
        const edited = await client.editOutcomeReading(detail.outcome.id, match.id, { value, note: optString(options.note), ...parseReadingWindow(options) });
        const off = edited && edited.conformance === 'off' ? ` · OFF-DEFINITION: ${edited.offReason ?? ''}` : '';
        writeLine(runtime, `Edited reading ${match.id.slice(0, 8)}${off}`);
        return 0;
      }
      const detail = await withApiHints(hints(ref), () => client.getOutcome(ref));
      const list = readingsInRange(detail.readings, optString(options.range) ?? 'all', now);
      if (isJsonMode(options)) {
        writeJson(runtime, list);
        return 0;
      }
      if (list.length === 0) {
        writeLine(runtime, `No readings on ${ref} yet.`);
        return 0;
      }
      const p = pc.createColors(colorize);
      const current = detail.outcome.definitionVersion ?? 1;
      for (const r of list) {
        const tags: string[] = [];
        if ((r.definitionVersion ?? 1) !== current) tags.push(`v${r.definitionVersion ?? 1}`);
        if (r.conformance === 'off') tags.push(`OFF-DEFINITION: ${r.offReason ?? ''}`);
        const window = formatReadingWindow(r);
        writeLine(
          runtime,
          `${r.id.slice(0, 8)}  ${r.measuredAt.slice(0, 16).replace('T', ' ')}  ${fmtValue(r.value, detail.outcome.unit).padEnd(12)} ` +
            `${p.dim(window.padEnd(26))} ${r.note ?? ''}${tags.length ? p.yellow(`  [${tags.join(' · ')}]`) : ''}`
        );
      }
      return 0;
    }

    case 'set-goal':
    case 'goal': {
      const ref = outcomeRef(rest[0], 'set-goal <OC-n> --target N');
      const target = parseNumber(options.target ?? rest[1], '--target');
      if (target === undefined) throw new SilentError('Usage: ton outcomes set-goal <OC-n> --target N');
      return print(await withApiHints(hints(ref), () => client.updateOutcome(ref, { target })), 'Target set on');
    }

    case 'set-tasks':
    case 'tasks':
    case 'plan': {
      const ref = outcomeRef(rest[0], "set-tasks <OC-n> --task 'key:Title:effect:cost' ...");
      const specs = optList(options.task);
      if (specs.length === 0) throw new SilentError("Usage: ton outcomes set-tasks <OC-n> --task 'key:Title:effect:cost' ...");
      const tasks = specs.map(parseTaskSpec);
      const afterByKey = parseAfterSpecs(optList(options.after));
      for (const [key, deps] of afterByKey) {
        const task = tasks.find((t) => t.key === key);
        if (!task) throw new SilentError(`--after ${key}=…: no task has the key "${key}"`);
        task.after = [...(task.after ?? []), ...deps];
      }
      const o = await withApiHints(hints(ref), () => client.setOutcomeTasks(ref, { tasks }));
      return print(o, `Plan (${tasks.length} tasks) set on`);
    }

    case 'propose-budget':
    case 'request-budget':
    case 'budget': {
      let args2 = rest;
      if (subcommand === 'budget' && rest[1] === 'request') args2 = [rest[0]!, ...rest.slice(2)];
      const ref = outcomeRef(args2[0], 'propose-budget <OC-n> --one-time N [--recurring N --period monthly|weekly] [--reason ...]');
      const oneTime = parseNumber(options.oneTime ?? options.amount ?? args2[1], '--one-time') ?? 0;
      const recurring = parseNumber(options.recurring, '--recurring');
      if (oneTime <= 0 && !recurring) throw new SilentError('Give --one-time <usd> and/or --recurring <usd>');
      const period = optString(options.period) ?? (recurring ? 'monthly' : undefined);
      if (period && !['monthly', 'weekly'].includes(period)) throw new SilentError('--period is monthly or weekly');
      const o = await withApiHints(hints(ref), () =>
        client.requestOutcomeBudget(ref, {
          oneTimeUsd: oneTime,
          recurringUsd: recurring,
          recurringPeriod: period as never,
          reason: optString(options.reason),
        })
      );
      if (!isJsonMode(options)) {
        writeLine(runtime, `Budget card sent for ${o.code}; the owner approves it in the chat. No crew work for it until then.`);
      }
      return print(o, 'Waiting on');
    }

    case 'complete': {
      const ref = outcomeRef(rest[0], "complete <OC-n> --report '<acceptance report>' [--evidence ...]");
      const summary = optString(options.report) ?? optString(options.summary);
      if (!summary) throw new SilentError("Usage: ton outcomes complete <OC-n> --report '<acceptance report>'");
      const o = await withApiHints(hints(ref), () =>
        client.completeOutcome(ref, { summary, evidence: optList(options.evidence) })
      );
      if (!isJsonMode(options) && o.status !== 'completed') {
        writeLine(runtime, `Completion card sent for ${o.code}; the owner confirms it. Monitoring continues until then.`);
      }
      return print(o, o.status === 'completed' ? 'Completed' : 'Proposed completing');
    }

    case 'link':
    case 'unlink': {
      const ref = outcomeRef(rest[0], 'link <OC-n> --thread <TH-n> | --issue <code>');
      const thread = optString(options.thread);
      const issue = optString(options.issue);
      if (!thread && !issue) throw new SilentError('Give --thread <TH-n> or --issue <code>');
      const o = await withApiHints(hints(ref), () =>
        client.linkOutcome(ref, { thread, issue, unlink: subcommand === 'unlink' || Boolean(options.unlink) })
      );
      return print(o, subcommand === 'unlink' || options.unlink ? 'Unlinked from' : 'Linked to');
    }

    case 'update':
    case 'adjust': {
      const ref = outcomeRef(rest[0], 'update <OC-n> [--title] [--metric] [--unit] [--kind] [--cadence] [--target] [--baseline]');
      const patch = {
        title: optString(options.title),
        metric: optString(options.metric),
        unit: optString(options.unit),
        direction: optString(options.direction) as never,
        kind: parseKind(optString(options.kind)),
        cadence: optString(options.cadence) as never,
        target: parseNumber(options.target, '--target'),
        baseline: parseNumber(options.baseline, '--baseline'),
        goal: optString(options.goal),
        definition: parseDefinition(options),
        definitionReason: optString(options.reason),
      };
      const clean = Object.fromEntries(Object.entries(patch).filter(([, v]) => v !== undefined));
      if (Object.keys(clean).length === 0 && !optString(options.summary)) {
        throw new SilentError('Nothing to change. Pass --title, --unit, --kind, --cadence, --target, --stat/--window… (plan changes: set-tasks --summary)');
      }
      const updated = await withApiHints(hints(ref), () => client.updateOutcome(ref, clean));
      if (!isJsonMode(options) && patch.definition && updated.pendingDefinition) {
        writeLine(runtime, `Definition change sent for ${updated.code}; the owner approves it on a card. Keep measuring as v${updated.definitionVersion ?? 1} says until then.`);
      }
      return print(updated, 'Updated');
    }

    case 'track':
    case 'dismiss':
    case 'pause':
    case 'resume':
    case 'stop': {
      const ref = outcomeRef(rest[0], `${subcommand} <OC-n>`);
      const o = await withApiHints(hints(ref), () =>
        client.outcomeAction(ref, subcommand, optString(options.reason) ? { reason: optString(options.reason) } : undefined)
      );
      const verbs: Record<string, string> = { track: 'Tracking', dismiss: 'Dismissed', pause: 'Paused', resume: 'Resumed', stop: 'Stopped' };
      return print(o, verbs[subcommand]!);
    }

    case 'decide-definition': {
      const ref = outcomeRef(rest[0], 'decide-definition <OC-n> --approve | --decline [--note ...]');
      if (Boolean(options.approve) === Boolean(options.decline)) throw new SilentError('Pass --approve or --decline');
      const o = await withApiHints(hints(ref), () =>
        client.decideOutcomeDefinition(ref, { approve: Boolean(options.approve), note: optString(options.note) })
      );
      return print(o, options.approve ? `Definition v${o.definitionVersion ?? 1} approved on` : 'Kept the current definition on');
    }

    case 'events':
    case 'activity': {
      const ref = outcomeRef(rest[0], 'events <OC-n>');
      const detail = await withApiHints(hints(ref), () => client.getOutcome(ref));
      if (isJsonMode(options)) {
        writeJson(runtime, detail.events);
        return 0;
      }
      const p = pc.createColors(colorize);
      for (const ev of [...detail.events].reverse()) {
        writeLine(runtime, `${p.dim(formatRelativeTime(ev.createdAt, now).padEnd(8))} ${describeOutcomeEvent(ev, detail.outcome.unit)}`);
      }
      return 0;
    }

    default:
      throw new SilentError(`Unknown outcomes subcommand "${subcommand}". Run \`ton outcomes -h\`.`);
  }
};

export const registerOutcomesCommand = (cli: CAC, runtime: TonCommandRuntime): void => {
  cli
    .command('outcomes [...args]', "Outcomes: a captain's measurable goal (metric, readings, budget, plan)")
    .alias('outcome')
    .alias('oc')
    .usage(USAGE)
    .option('--metric <name>', 'Metric name (propose, update)')
    .option('--unit <unit>', 'Unit: min, ms, %, $, tests… (counts: leave empty)')
    .option('--direction <dir>', 'lower | higher (is better)')
    .option('--kind <kind>', 'one-time (reach it, then complete; default) | ongoing (reach it, then hold it) (propose, update)')
    .option('--baseline <n>', 'Current value (propose: the baseline you measured)')
    .option('--target <n>', 'Target value (propose, set-goal, update)')
    .option('--goal <text>', "The owner's goal in their words (propose)")
    .option('--title <text>', 'Short title (propose, update)')
    .option('--cadence <c>', 'Check cadence: hourly | daily | weekly')
    .option('--budget <spec>', 'Suggested budget on the proposal: 240, 240+8/mo, 240+20/wk')
    .option('--one-time <usd>', 'One-time amount (propose-budget)')
    .option('--recurring <usd>', 'Recurring amount per period (propose-budget)')
    .option('--period <p>', 'monthly | weekly (propose-budget)')
    .option('--amount <usd>', 'Amount (request-budget)')
    .option('--reason <text>', 'Why (budget requests, definition change, pause, stop)')
    .option('--note <text>', 'How you measured it (measure)')
    .option('--source <text>', 'Where the numbers come from: CI system, query, script (propose/update definition; measure)')
    .option('--stat <s>', 'Statistic: p50|p90|p95|p99|mean|count|sum|rate|value (propose, update)')
    .option('--window <w>', 'Window: 14d (rolling), week|month (calendar), point (propose, update)')
    .option('--population <text>', 'What is counted ("merged MRs that ran typecheck, main") (propose, update)')
    .option('--command <cmd>', 'Reproducible command that measures it (propose, update)')
    .option('--min-n <n>', 'Minimum sample size a reading may use (propose, update)')
    .option('--days <n>', 'The reading covers the last N days (measure, readings --edit; propose: the baseline)')
    .option('--window-start <t>', 'Start of the period measured: RFC3339 or YYYY-MM-DD (measure, readings --edit)')
    .option('--window-end <t>', 'End of the period measured (measure, readings --edit)')
    .option('--n <n>', 'Sample size behind the value (measure, readings --edit; propose: the baseline)')
    .option('--under <v>', 'Definition version it was measured under, for a backfill (measure; default the current one)')
    .option('--approve', 'Approve the definition change (decide-definition)')
    .option('--decline', 'Keep the current definition (decide-definition)')
    .option('--at <time>', 'When it was measured: RFC3339 or YYYY-MM-DD (measure)')
    .option('--task <spec>', "Plan task, repeatable: 'key:Title:effect:cost', or 'key<dep:Title:...' when it waits on another task (set-tasks)")
    .option('--after <spec>', 'Dependency, repeatable: <task-key>=<key>[,<key>] (set-tasks)')
    .option('--summary <text>', 'Plan change summary / report (set-tasks, complete)')
    .option('--report <text>', 'Acceptance report (complete)')
    .option('--evidence <ref>', 'Evidence link or screenshot path, repeatable (complete)')
    .option('--thread <id>', 'Thread TH-n / id (link)')
    .option('--issue <code>', 'Issue code (link)')
    .option('--unlink', 'Remove the link (link)')
    .option('--status <s>', `Filter: ${STATUSES.join('|')} (list)`)
    .option('--mine', 'Only outcomes started by you (list)')
    .option('--others', 'Only outcomes started by others (list)')
    .option('--range <r>', '7d | 30d | 90d | all (show, readings)')
    .option('--edit <readingId>', 'Edit a reading (readings)')
    .option('--delete <readingId>', 'Delete a reading (readings)')
    .option('--limit <n>', 'Max outcomes (list)')
    .action((args: string[] | undefined, options: OutcomesCommandOptions) =>
      runOutcomesCommand((args ?? []).map(String), options, runtime)
    );
};
