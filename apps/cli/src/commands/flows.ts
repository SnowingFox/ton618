import type {
  CreateFlowInput,
  Flow,
  FlowDetail,
  FlowEvent,
  FlowStep,
  FlowStepSpec,
  FlowStepStatus,
  UpdateFlowStepInput,
} from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { withApiHints } from '../cli/api-errors';
import { writeJson, writeLine } from '../cli/ai-output';
import { optInt, optList, optString } from '../cli/args';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  type GlobalCliOptions,
  type GalaxiaCommandRuntime,
} from '../runtime';
import { formatRelativeTime, truncate, visibleLength } from '../ui/format';
import { readTextFile } from './captains';

export type FlowsCommandOptions = GlobalCliOptions & {
  step?: string | string[];
  after?: string | string[];
  before?: string | string[];
  request?: string;
  requestThread?: string;
  summary?: string;
  title?: string;
  status?: string;
  note?: string;
  issue?: string | number;
  thread?: string | number;
  state?: string;
  all?: boolean;
  prune?: boolean;
  cancel?: boolean;
  reopen?: boolean;
  limit?: number | string;
  detail?: string;
  kind?: string;
  spec?: string;
};

const USAGE = `flows <command> [options]

A flow is the plan for one request your owner sees at the top of your Overview: steps, what
waits on what, who is on each step. Status follows the linked issues and crew threads.

Commands:
  list                                 Active flows (--all for finished too)
  show <FL-n>                          Lane graph of a flow
  create '<title>' --step ...          Draw a flow (quotes your owner's latest message)
  apply <FL-n> <spec.json|->           Upsert steps from JSON ({"steps":[{"key","title","after",...}]})
  step add <FL-n> <key>:'<title>'      Add a step (--after a,b  --before c)
  step set <FL-n> <key>                Change a step (--status --note --issue --thread --title --after)
  step rm <FL-n> <key>                 Remove a step (its successors inherit its predecessors)
  step note <FL-n> <key> '<line>'      Progress note on a step (crew: their own step)
  propose <FL-n> '<what>' [--detail]   Crew: ask the captain to change the plan
  accept|decline <FL-n> <proposal>     Captain: apply or reject a proposal
  note <FL-n> '<one line>'             Replace the flow's summary line
  close <FL-n> [--cancel|--reopen]     Close as done (or cancelled / reopen)
  events <FL-n>                        Timeline

Step specs (create, repeatable): --step '<key>[<pred,pred]:<title>'
  --step repro:'Reproduce in Safari 18' --step 'fix<repro:Restore return URL' \\
  --step 'cookies<repro:Compare cookies' --step 'land<fix,cookies:Review & land'`;

/** Step status names accepted by --status (auto clears the manual override). */
/** Step statuses are issue statuses (auto clears the manual override). */
const STEP_STATUSES = ['auto', 'needs_you', 'todo', 'in_progress', 'in_review', 'done', 'cancelled'];

/* -------------------------------------------------------------------------- */
/* Parsing                                                                    */
/* -------------------------------------------------------------------------- */

/**
 * Parse one `--step` spec: `key:title`, `key<pred,pred:title`, or just a title (key derived).
 * The first `:` separates the key part from the title, so titles may contain colons.
 */
export const parseStepSpec = (raw: string): FlowStepSpec => {
  const text = raw.trim();
  if (!text) throw new SilentError('Empty --step');
  const colon = text.indexOf(':');
  let head = colon === -1 ? '' : text.slice(0, colon).trim();
  let title = colon === -1 ? text : text.slice(colon + 1).trim();
  // "Fix: the thing" with a non-key head is a title, not key:title.
  if (head && !/^[A-Za-z0-9_-]+(<[A-Za-z0-9_,\s-]*)?$/.test(head)) {
    head = '';
    title = text;
  }
  let key = head;
  let after: string[] | undefined;
  const lt = head.indexOf('<');
  if (lt !== -1) {
    key = head.slice(0, lt).trim();
    after = head
      .slice(lt + 1)
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
  }
  if (!key) key = slugKey(title);
  if (!key) throw new SilentError(`--step "${raw}": give it a key (key:'Title')`);
  if (!title) throw new SilentError(`--step "${raw}": the title is empty`);
  return { key: key.toLowerCase(), title, after };
};

export const slugKey = (title: string): string =>
  title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 32)
    .replace(/-+$/g, '');

const asList = (v: string | string[] | undefined): string[] =>
  v === undefined ? [] : (Array.isArray(v) ? v : [v]).map(String);

const normalizeStatus = (raw: string | undefined): string | undefined => {
  const v = raw?.trim().toLowerCase().replace(/-/g, '_');
  if (!v) return undefined;
  const alias: Record<string, string> = {
    working: 'in_progress', running: 'in_progress', review: 'in_review', blocked: 'needs_you', failed: 'needs_you',
    skipped: 'cancelled', canceled: 'cancelled', needsyou: 'needs_you',
  };
  const s = alias[v] ?? v;
  if (!STEP_STATUSES.includes(s)) {
    throw new SilentError(`--status must be one of ${STEP_STATUSES.join('|')}`);
  }
  return s;
};

/** A flow ref: FL-n, an id, or a bare number (FL-<n>). */
const flowRef = (raw: string | undefined, usage: string): string => {
  const v = raw?.trim();
  if (!v) throw new SilentError(`Usage: galaxia flows ${usage}`);
  return /^\d+$/.test(v) ? `FL-${v}` : v;
};

/* -------------------------------------------------------------------------- */
/* Rendering                                                                  */
/* -------------------------------------------------------------------------- */

type Paint = (s: string) => string;
type Palette = { dim: Paint; bold: Paint; red: Paint; green: Paint; yellow: Paint; magenta: Paint; cyan: Paint };

const palette = (colorize: boolean): Palette =>
  colorize
    ? { dim: pc.dim, bold: pc.bold, red: pc.red, green: pc.green, yellow: pc.yellow, magenta: pc.magenta, cyan: pc.cyan }
    : { dim: (s) => s, bold: (s) => s, red: (s) => s, green: (s) => s, yellow: (s) => s, magenta: (s) => s, cyan: (s) => s };

/** Same glyph family as `galaxia issues` (issue status rings). */
const GLYPH: Record<FlowStepStatus, string> = {
  needs_you: '!',
  todo: '○',
  in_progress: '◐',
  in_review: '◕',
  done: '●',
  cancelled: '⊘',
};

const LABEL: Record<FlowStepStatus, string> = {
  needs_you: 'needs you',
  todo: 'todo',
  in_progress: 'in progress',
  in_review: 'in review',
  done: 'done',
  cancelled: 'cancelled',
};

const tone = (p: Palette, status: FlowStepStatus): Paint => {
  switch (status) {
    case 'done':
      return p.magenta;
    case 'in_review':
      return p.green;
    case 'in_progress':
      return p.yellow;
    case 'needs_you':
      return p.red;
    default:
      return p.dim;
  }
};

/** Topological order, ties by position (mirrors the web lane graph). */
export const orderSteps = (steps: readonly FlowStep[]): FlowStep[] => {
  const byKey = new Map(steps.map((s) => [s.key, s]));
  const indeg = new Map(steps.map((s) => [s.key, 0]));
  const next = new Map(steps.map((s) => [s.key, [] as string[]]));
  for (const s of steps) {
    for (const a of s.after) {
      if (!byKey.has(a) || a === s.key) continue;
      indeg.set(s.key, (indeg.get(s.key) ?? 0) + 1);
      next.get(a)!.push(s.key);
    }
  }
  const cmp = (a: string, b: string) => byKey.get(a)!.position - byKey.get(b)!.position || a.localeCompare(b);
  const ready = steps.filter((s) => indeg.get(s.key) === 0).map((s) => s.key);
  const out: FlowStep[] = [];
  while (ready.length) {
    ready.sort(cmp);
    const k = ready.shift()!;
    out.push(byKey.get(k)!);
    for (const n of next.get(k) ?? []) {
      indeg.set(n, (indeg.get(n) ?? 0) - 1);
      if (indeg.get(n) === 0) ready.push(n);
    }
  }
  for (const s of steps) if (!out.includes(s)) out.push(s);
  return out;
};

/**
 * Lane graph in the terminal, the same shape as the Overview: one row per step, a rail column
 * per open branch, `├─╮` where a step forks and `├─╯` where branches join.
 */
export const formatFlowLanes = (flow: Flow, colorize: boolean, now: Date = new Date()): string[] => {
  const p = palette(colorize);
  const steps = orderSteps(flow.steps);
  const succ = new Map(steps.map((s) => [s.key, [] as string[]]));
  for (const s of steps) for (const a of s.after) succ.get(a)?.push(s.key);
  const pos = new Map(steps.map((s, i) => [s.key, i]));
  for (const list of succ.values()) list.sort((a, b) => pos.get(a)! - pos.get(b)!);

  const lanes: (Set<string> | null)[] = [];
  const free = () => {
    const i = lanes.findIndex((l) => l === null);
    if (i !== -1) return i;
    lanes.push(null);
    return lanes.length - 1;
  };
  const lines: string[] = [];
  const rail = (open: Set<number>, width: number, mark?: { lane: number; glyph: string }) => {
    let out = '';
    for (let i = 0; i < width; i++) {
      if (mark && i === mark.lane) out += mark.glyph;
      else out += open.has(i) ? p.dim('│') : ' ';
      out += ' ';
    }
    return out;
  };

  for (const st of steps) {
    const incoming: number[] = [];
    lanes.forEach((t, i) => {
      if (t?.has(st.key)) incoming.push(i);
    });
    const lane = incoming.length ? Math.min(...incoming) : free();
    const joins = incoming.filter((l) => l !== lane);
    for (const l of incoming) {
      lanes[l]!.delete(st.key);
      if (lanes[l]!.size === 0) lanes[l] = null;
    }
    // Join line above the node: ├─╯ for each lane folding into this one.
    if (joins.length) {
      const open = new Set<number>();
      lanes.forEach((t, i) => t && open.add(i));
      const width = Math.max(lane, ...joins) + 1;
      let out = '';
      for (let i = 0; i < width; i++) {
        if (i === lane) out += p.dim('├');
        else if (joins.includes(i)) out += p.dim(i === Math.max(...joins) ? '╯' : '┴');
        else if (i > lane && i < Math.max(...joins)) out += p.dim(open.has(i) ? '┼' : '─');
        else out += open.has(i) ? p.dim('│') : ' ';
        out += i < width - 1 ? (i >= lane && i < Math.max(...joins) ? p.dim('─') : ' ') : '';
      }
      lines.push(out);
    }
    const s = succ.get(st.key) ?? [];
    const forks: number[] = [];
    if (s.length) {
      const cont = lanes[lane] ?? new Set<string>();
      cont.add(s[0]!);
      lanes[lane] = cont;
      for (const k of s.slice(1)) {
        if (lanes.some((t, i) => i !== lane && t?.has(k))) continue;
        const l = free();
        lanes[l] = new Set([k]);
        forks.push(l);
      }
    }
    while (lanes.length && lanes[lanes.length - 1] === null) lanes.pop();
    const openNow = new Set<number>();
    lanes.forEach((t, i) => t && openNow.add(i));
    const width = Math.max(lane + 1, lanes.length, 1);
    const paint = tone(p, st.status);
    const glyph = paint(GLYPH[st.status] ?? '○');
    const title = st.status === 'needs_you' || st.status === 'in_progress' ? p.bold(st.title) : st.waiting ? p.dim(st.title) : st.title;
    const gutter = rail(new Set([...openNow].filter((l) => !forks.includes(l))), width, { lane, glyph });
    const status = st.waiting ? p.dim('waiting') : paint(LABEL[st.status] ?? st.status);
    lines.push(`${gutter}${title}  ${status}`);
    const meta: string[] = [];
    if (st.thread?.code) meta.push(st.thread.code + (st.thread.archived ? ' (archived)' : ''));
    if (st.issue) {
      const sub = st.issue.subIssueCount ? ` ${st.issue.subIssueDoneCount ?? 0}/${st.issue.subIssueCount}` : '';
      meta.push(`${st.issue.code}${sub}`);
    }
    if (st.prs?.length) meta.push(st.prs.map((pr) => (pr.number ? `#${pr.number}` : pr.url)).join(' '));
    if (st.note) meta.push(st.note);
    else if (st.waiting && st.after.length) meta.push(`after ${st.after.join(', ')}`);
    // TON-205: nothing moved on it for the idle window (or its crew was released).
    if (st.idle) meta.push(`idle ${formatRelativeTime(st.idle.since, now).replace(/ ago$/, '')}${st.idle.released ? ', crew released' : ''}`);
    const keyTag = p.dim(`[${st.key}]`);
    // Lanes forked by this step start on the fork line below, not beside its meta line.
    const metaGutter = rail(new Set([...openNow].filter((l) => !forks.includes(l))), width);
    lines.push(`${metaGutter}${keyTag}${meta.length ? ' ' + p.dim(meta.join(' · ')) : ''}`);
    // Fork line below: ├─╮ out to each new lane.
    if (forks.length) {
      const maxF = Math.max(...forks);
      let out = '';
      const w = Math.max(width, maxF + 1);
      for (let i = 0; i < w; i++) {
        if (i === lane) out += p.dim('├');
        else if (forks.includes(i)) out += p.dim(i === maxF ? '╮' : '┬');
        else if (i > lane && i < maxF) out += p.dim(openNow.has(i) ? '┼' : '─');
        else out += openNow.has(i) ? p.dim('│') : ' ';
        out += i < w - 1 ? (i >= lane && i < maxF ? p.dim('─') : ' ') : '';
      }
      lines.push(out);
    }
  }
  return lines;
};

const progressBar = (flow: Flow, colorize: boolean, width = 14): string => {
  const p = palette(colorize);
  const total = Math.max(1, flow.progress.total);
  const done = flow.progress.done + (flow.progress.cancelled ?? 0);
  const filled = Math.round((done / total) * width);
  return p.magenta('▰'.repeat(filled)) + p.dim('▱'.repeat(width - filled));
};

const countsLine = (flow: Flow): string => {
  const pr = flow.progress;
  const parts: string[] = [];
  if (pr.needsYou) parts.push(`${pr.needsYou} needs you`);
  if (pr.inProgress) parts.push(`${pr.inProgress} in progress`);
  if (pr.inReview) parts.push(`${pr.inReview} in review`);
  return parts.join(' · ');
};

export const formatFlowShow = (flow: Flow, now: Date, colorize: boolean): string => {
  const p = palette(colorize);
  const head = `${p.bold(flow.title)}  ${p.dim(`${flow.code} · ${flow.state === 'active' ? formatRelativeTime(flow.lastActivityAt, now) : flow.state}`)}`;
  const lines = [head];
  if (flow.request.text) {
    const by = flow.request.integration && flow.request.threadTitle ? `via ${flow.request.threadTitle}` : 'owner';
    lines.push(p.dim(`“${truncate(flow.request.text, 160)}” — ${by}`));
  }
  if (flow.summary) lines.push(flow.summary);
  const counts = countsLine(flow);
  lines.push(`${progressBar(flow, colorize)}  ${flow.progress.done + (flow.progress.cancelled ?? 0)}/${flow.progress.total}${counts ? '  ' + counts : ''}`);
  lines.push('');
  lines.push(...formatFlowLanes(flow, colorize, now));
  const pending = flow.proposals ?? [];
  if (pending.length) {
    lines.push('');
    lines.push(p.bold(`Proposals waiting for the captain (${pending.length})`));
    for (const pr of pending) {
      const from = pr.fromThreadCode || pr.fromName || pr.fromKind;
      lines.push(`  ${p.dim(pr.id.slice(0, 8))}  ${pr.summary}  ${p.dim(`— ${from}`)}`);
      if (pr.detail) lines.push(`            ${p.dim(truncate(pr.detail, 120))}`);
    }
  }
  return lines.join('\n');
};

export const formatFlowList = (flows: Flow[], now: Date, colorize: boolean): string => {
  const p = palette(colorize);
  if (flows.length === 0) return 'No flows.';
  const codeW = Math.max(...flows.map((f) => f.code.length));
  return flows
    .map((f) => {
      const done = `${f.progress.done + (f.progress.cancelled ?? 0)}/${f.progress.total}`;
      const counts = countsLine(f);
      const state = f.state === 'active' ? formatRelativeTime(f.lastActivityAt, now) : f.state;
      const code = f.code + ' '.repeat(Math.max(0, codeW - visibleLength(f.code)));
      return `${p.dim(code)}  ${progressBar(f, colorize, 10)} ${done.padStart(5)}  ${f.title}${counts ? p.dim('  · ' + counts) : ''}  ${p.dim(state)}`;
    })
    .join('\n');
};

const describeEvent = (ev: FlowEvent): string => {
  const step = ev.stepKey ? `[${ev.stepKey}]` : '';
  switch (ev.kind) {
    case 'created':
      return `drew the flow "${ev.to ?? ''}"`;
    case 'renamed':
      return `renamed it to "${ev.to ?? ''}"`;
    case 'summary':
      return `noted: ${ev.to ?? ''}`;
    case 'state_changed':
      return `${ev.from ?? ''} → ${ev.to ?? ''}`;
    case 'step_added':
      return `added ${step} ${ev.to ?? ''}`;
    case 'step_removed':
      return `removed ${step} ${ev.from ?? ''}`;
    case 'step_renamed':
      return `renamed ${step} to "${ev.to ?? ''}"`;
    case 'step_status':
      return `${step} ${ev.from || 'auto'} → ${ev.to ?? ''}`;
    case 'step_note':
      return `${step} ${ev.to ?? ''}`;
    case 'step_linked':
      return ev.to ? `linked ${step} to ${ev.to}` : `unlinked ${ev.from ?? ''} from ${step}`;
    case 'step_deps':
      return `${step} after ${ev.to || '(nothing)'}`;
    case 'step_idle':
      return `${step} idle: nudged the captain`;
    default:
      return `${ev.kind} ${step}`;
  }
};

/* -------------------------------------------------------------------------- */
/* Command                                                                    */
/* -------------------------------------------------------------------------- */

const hints = (ref?: string) => ({ feature: 'flows', noun: 'flow', ref, listCommand: 'galaxia flows list' });

/** The captain to scope to: --captain, $GALAXIA_BOT_ID / $GALAXIA_CAPTAIN_ID; crew fall back to the server. */
const defaultCaptain = (runtime: GalaxiaCommandRuntime, options: FlowsCommandOptions): string | undefined =>
  options.captain?.trim() || runtime.env.GALAXIA_BOT_ID?.trim() || runtime.env.GALAXIA_CAPTAIN_ID?.trim() || undefined;

export const runFlowsCommand = async (
  args: string[],
  options: FlowsCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();

  const printFlow = (flow: Flow, verb?: string): number => {
    if (isJsonMode(options)) {
      writeJson(runtime, flow);
      return 0;
    }
    if (verb) writeLine(runtime, `${verb} ${flow.code}`);
    writeLine(runtime, formatFlowShow(flow, now, colorize));
    return 0;
  };

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const captainRaw = defaultCaptain(runtime, options);
      const captainId = captainRaw ? await resolveCaptainRef(client, captainRaw, runtime, options) : undefined;
      const state = options.all ? 'all' : (optString(options.state) as 'active' | undefined) ?? 'active';
      const flows = await withApiHints(hints(), () =>
        client.listFlows({ captainId, state: state as never, limit: optInt(options.limit, '--limit', 1, 200) })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, flows);
        return 0;
      }
      writeLine(runtime, formatFlowList(flows, now, colorize));
      return 0;
    }

    case 'show':
    case 'get': {
      const ref = flowRef(rest[0], 'show <FL-n>');
      const detail: FlowDetail = await withApiHints(hints(ref), () => client.getFlow(ref));
      if (isJsonMode(options)) {
        writeJson(runtime, detail);
        return 0;
      }
      writeLine(runtime, formatFlowShow(detail.flow, now, colorize));
      return 0;
    }

    case 'create':
    case 'new': {
      const title = rest.join(' ').trim() || optString(options.title);
      if (!title) throw new SilentError("Usage: galaxia flows create '<title>' --step key:'Title' [--step 'next<key:Title']");
      const steps = asList(options.step).map(parseStepSpec);
      const seen = new Set<string>();
      for (const s of steps) {
        if (seen.has(s.key)) throw new SilentError(`--step key "${s.key}" is used twice`);
        seen.add(s.key);
      }
      // A bare --after applies to every step without its own predecessors except the first.
      const after = optList(options.after);
      if (after.length) {
        for (const s of steps.slice(1)) if (!s.after) s.after = after;
      }
      const captainRaw = defaultCaptain(runtime, options);
      const input: CreateFlowInput = {
        title,
        summary: optString(options.summary),
        request: optString(options.request),
        requestThread: optString(options.requestThread),
        steps,
      };
      if (captainRaw) input.captainId = await resolveCaptainRef(client, captainRaw, runtime, options);
      else if (!resolveCurrentThreadId(runtime)) {
        throw new SilentError('Run this inside a captain or crew thread, or pass --captain <id>.');
      }
      const flow = await withApiHints(hints(), () => client.createFlow(input));
      return printFlow(flow, 'Drew');
    }

    case 'apply': {
      const ref = flowRef(rest[0], 'apply <FL-n> <spec.json|->');
      const file = rest[1];
      if (!file) throw new SilentError('Usage: galaxia flows apply <FL-n> <spec.json|->');
      let spec: { title?: string; summary?: string; steps?: FlowStepSpec[]; prune?: boolean };
      try {
        spec = JSON.parse(readTextFile(file, runtime));
      } catch (error) {
        if (error instanceof SilentError) throw error;
        throw new SilentError(`${file} is not valid JSON: ${error instanceof Error ? error.message : String(error)}`);
      }
      if (!Array.isArray(spec.steps)) throw new SilentError('The spec needs a "steps" array.');
      const flow = await withApiHints(hints(ref), () =>
        client.applyFlowSpec(ref, {
          title: spec.title,
          summary: spec.summary,
          steps: spec.steps!,
          prune: Boolean(options.prune || spec.prune),
        })
      );
      return printFlow(flow, 'Applied to');
    }

    case 'step':
    case 'steps': {
      const [action, rawRef, rawKey, ...more] = rest;
      switch (action) {
        case 'add': {
          const ref = flowRef(rawRef, "step add <FL-n> <key>:'<title>' [--after a,b] [--before c]");
          const specText = [rawKey, ...more].filter(Boolean).join(' ');
          if (!specText) throw new SilentError("Usage: galaxia flows step add <FL-n> <key>:'<title>'");
          const spec = parseStepSpec(specText);
          const after = optList(options.after);
          const before = optList(options.before);
          const flow = await withApiHints(hints(ref), () =>
            client.addFlowStep(ref, {
              ...spec,
              after: after.length ? after : spec.after,
              before: before.length ? before : undefined,
              status: normalizeStatus(options.status),
              note: optString(options.note),
              issue: optString(options.issue),
              thread: optString(options.thread),
            })
          );
          return printFlow(flow, `Added [${spec.key}] to`);
        }
        case 'set':
        case 'update': {
          const ref = flowRef(rawRef, 'step set <FL-n> <key> [--status ...] [--note ...]');
          const key = rawKey?.trim().toLowerCase();
          if (!key) throw new SilentError('Usage: galaxia flows step set <FL-n> <key> [--status|--note|--issue|--thread|--title|--after]');
          const patch: UpdateFlowStepInput = {};
          const status = normalizeStatus(options.status);
          if (status) patch.status = status;
          if (options.note !== undefined) patch.note = String(options.note);
          if (options.title !== undefined) patch.title = String(options.title);
          if (options.issue !== undefined) patch.issue = String(options.issue) === 'none' ? '' : String(options.issue);
          if (options.thread !== undefined) {
            const t = String(options.thread);
            patch.thread = t === 'none' ? '' : t === 'me' ? (resolveCurrentThreadId(runtime) ?? '') : t;
          }
          if (options.after !== undefined) patch.after = String(options.after) === 'none' ? [] : optList(options.after);
          if (options.before !== undefined) patch.before = optList(options.before);
          if (Object.keys(patch).length === 0) {
            throw new SilentError('Nothing to change: pass --status, --note, --issue, --thread, --title, --after or --before.');
          }
          const flow = await withApiHints(hints(ref), () => client.updateFlowStep(ref, key, patch));
          return printFlow(flow, `Updated [${key}] in`);
        }
        case 'note': {
          const ref = flowRef(rawRef, "step note <FL-n> <key> '<one line>'");
          const key = rawKey?.trim().toLowerCase();
          const text = more.join(' ').trim();
          if (!key || !text) throw new SilentError("Usage: galaxia flows step note <FL-n> <key> '<one line>'");
          const flow = await withApiHints(hints(ref), () => client.updateFlowStep(ref, key, { note: text }));
          return printFlow(flow, `Noted on [${key}] in`);
        }
        case 'rm':
        case 'remove':
        case 'delete': {
          const ref = flowRef(rawRef, 'step rm <FL-n> <key>');
          const key = rawKey?.trim().toLowerCase();
          if (!key) throw new SilentError('Usage: galaxia flows step rm <FL-n> <key>');
          const flow = await withApiHints(hints(ref), () => client.removeFlowStep(ref, key));
          return printFlow(flow, `Removed [${key}] from`);
        }
        default:
          throw new SilentError('Usage: galaxia flows step add|set|rm <FL-n> <key> ...');
      }
    }

    case 'note':
    case 'summary': {
      const ref = flowRef(rest[0], "note <FL-n> '<one line>'");
      const text = rest.slice(1).join(' ').trim();
      if (!text) throw new SilentError("Usage: galaxia flows note <FL-n> '<one line>'");
      const flow = await withApiHints(hints(ref), () => client.updateFlow(ref, { summary: text }));
      return printFlow(flow, 'Noted on');
    }

    case 'rename': {
      const ref = flowRef(rest[0], "rename <FL-n> '<title>'");
      const text = rest.slice(1).join(' ').trim();
      if (!text) throw new SilentError("Usage: galaxia flows rename <FL-n> '<title>'");
      const flow = await withApiHints(hints(ref), () => client.updateFlow(ref, { title: text }));
      return printFlow(flow, 'Renamed');
    }

    case 'close':
    case 'done': {
      const ref = flowRef(rest[0], 'close <FL-n> [--cancel|--reopen]');
      const state = options.reopen ? 'active' : options.cancel ? 'cancelled' : 'done';
      const flow = await withApiHints(hints(ref), () => client.updateFlow(ref, { state }));
      return printFlow(flow, state === 'active' ? 'Reopened' : state === 'cancelled' ? 'Cancelled' : 'Closed');
    }

    case 'propose': {
      const ref = flowRef(rest[0], "propose <FL-n> '<what>' [--detail '<why>'] [--step <key>] [--kind add|split|reorder|drop]");
      const summary = rest.slice(1).join(' ').trim();
      if (!summary) throw new SilentError("Usage: galaxia flows propose <FL-n> '<what>' [--detail '<why>'] [--step <key>]");
      let spec: { steps: FlowStepSpec[]; prune?: boolean } | undefined;
      const specFile = optString(options.spec);
      if (specFile) {
        try {
          spec = JSON.parse(readTextFile(specFile, runtime));
        } catch (error) {
          if (error instanceof SilentError) throw error;
          throw new SilentError(`${specFile} is not valid JSON: ${error instanceof Error ? error.message : String(error)}`);
        }
      }
      const proposal = await withApiHints(hints(ref), () =>
        client.proposeFlowChange(ref, {
          summary,
          detail: optString(options.detail),
          stepKey: optString(options.step)?.toLowerCase(),
          kind: optString(options.kind),
          spec,
        })
      );
      if (isJsonMode(options)) {
        writeJson(runtime, proposal);
        return 0;
      }
      writeLine(runtime, `Proposed on ${ref} (${proposal.id.slice(0, 8)}): ${proposal.summary}`);
      writeLine(runtime, 'The captain decides with `galaxia flows accept|decline ' + ref + ' ' + proposal.id.slice(0, 8) + '`.');
      return 0;
    }

    case 'accept':
    case 'decline': {
      const ref = flowRef(rest[0], `${subcommand} <FL-n> <proposal-id>`);
      const pid = rest[1]?.trim();
      if (!pid) throw new SilentError(`Usage: galaxia flows ${subcommand} <FL-n> <proposal-id> (see \`galaxia flows show ${ref}\`)`);
      const proposal = await withApiHints(hints(ref), () => client.decideFlowProposal(ref, pid, subcommand === 'accept'));
      if (isJsonMode(options)) {
        writeJson(runtime, proposal);
        return 0;
      }
      writeLine(runtime, `${subcommand === 'accept' ? 'Accepted' : 'Declined'}: ${proposal.summary}`);
      if (subcommand === 'accept' && !proposal.spec) {
        writeLine(runtime, 'It carried no spec: apply the change yourself with `galaxia flows step add|set|rm`.');
      }
      return 0;
    }

    case 'events':
    case 'log': {
      const ref = flowRef(rest[0], 'events <FL-n>');
      const events = await withApiHints(hints(ref), () => client.listFlowEvents(ref));
      if (isJsonMode(options)) {
        writeJson(runtime, events);
        return 0;
      }
      const p = palette(colorize);
      if (events.length === 0) {
        writeLine(runtime, 'No events.');
        return 0;
      }
      for (const ev of events) {
        writeLine(
          runtime,
          `${p.dim(formatRelativeTime(ev.createdAt, now).padEnd(8))} ${p.bold(ev.actorName || ev.actorKind)} ${describeEvent(ev)}`
        );
      }
      return 0;
    }

    default:
      throw new SilentError(`Unknown flows subcommand "${subcommand}". Run \`galaxia flows -h\`.`);
  }
};

export const registerFlowsCommand = (cli: CAC, runtime: GalaxiaCommandRuntime): void => {
  cli
    .command('flows [...args]', 'Flows: the plan graph for a request (steps, who is on each, what waits on what)')
    .alias('flow')
    .alias('fl')
    .usage(USAGE)
    .option('--step <spec>', "Step spec, repeatable: key:'Title' or 'key<pred,pred:Title' (create, step add)")
    .option('--after <keys>', 'Comma-separated steps this one waits on ("none" clears on set)')
    .option('--before <keys>', 'Steps that should wait on this one (step add, step set)')
    .option('--request <text>', "The owner's request to quote (create; default: their latest message)")
    .option('--request-thread <id>', 'Thread the request was said in (create; default: yours)')
    .option('--summary <text>', 'One-line summary (create)')
    .option('--title <title>', 'New step title (step set)')
    .option('--status <status>', `Step status: ${STEP_STATUSES.join('|')} (step add/set)`)
    .option('--note <text>', 'One-line progress note (step add/set)')
    .option('--issue <code>', 'Link an issue to the step ("none" clears)')
    .option('--thread <id>', 'Link a thread TH-n / id / "me" to the step ("none" clears)')
    .option('--state <state>', 'active|done|cancelled|finished|all (list)')
    .option('--all', 'Include finished flows (list)')
    .option('--prune', 'Remove steps missing from the spec (apply)')
    .option('--cancel', 'Close as cancelled (close)')
    .option('--reopen', 'Reopen a closed flow (close)')
    .option('--limit <n>', 'Max flows (list)')
    .option('--detail <text>', 'Why the change is needed (propose)')
    .option('--kind <kind>', 'add | split | reorder | drop (propose)')
    .option('--spec <file|->', 'Steps to apply if the captain accepts, JSON like `apply` (propose)')
    .action((args: string[] | undefined, options: FlowsCommandOptions) =>
      runFlowsCommand((args ?? []).map(String), options, runtime)
    );
};
