import type {
  AdminOverview,
  AdminRun,
  AdminStability,
  AdminTrace,
  AuditLogEntry,
  GatewayRequestLog,
  Percentiles,
  TelemetryEvent,
  TraceSpan,
} from '@ton618/core/protocol';
import type { AdminRange } from '@ton618/core/api';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { oneOf, optInt, optString } from '../cli/args';
import { resolveMachineId } from '../cli/resolve';
import { SilentError } from '../errors';
import { runTurnHoldCommand } from './admin-turn-hold';
import {
  resolveThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import {
  formatMachineStatusCounts,
  formatSeverity,
  paint,
  summarizeEventData,
} from '../ui/cloud';
import {
  formatBytes,
  formatCount,
  formatLatencyMs,
  formatMicros,
  formatPercent,
  formatRelativeTime,
  formatTokens,
  padVisible,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type AdminCommandOptions = GlobalCliOptions & {
  range?: string;
  status?: string;
  limit?: number | string;
  type?: string;
  machine?: string | number;
  thread?: string | number;
  severity?: string;
  action?: string;
  apiKey?: string | number;
  minutes?: number | string;
};

const USAGE = 'ton admin <overview|runs|trace|events|stability|gateway|audit|hold|resume|status> [...args]';
const RANGES: readonly AdminRange[] = ['24h', '7d', '30d'];
const SEVERITIES = ['info', 'warn', 'error'] as const;

const pct = (p: Percentiles | undefined): string =>
  p && p.count > 0
    ? `p50 ${formatLatencyMs(p.p50)}  p95 ${formatLatencyMs(p.p95)}  p99 ${formatLatencyMs(p.p99)}  (n=${formatCount(p.count)})`
    : 'no samples';

// ── overview ─────────────────────────────────────────────────────────────

export const formatAdminOverviewText = (o: AdminOverview, colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const label = (s: string) => bold(s.padEnd(13));
  const m = o.machines;
  const r = o.runs;
  const lines = [
    bold(`Admin overview (${o.range})`),
    `${label('Machines:')}${m.total} total${m.total > 0 ? ` | ${formatMachineStatusCounts(m.byStatus, colorize)}` : ''}  awake memory ${m.awakeMemoryGb}/${m.memoryCapGb} GB`,
    `${label('Runs:')}${formatCount(r.total)} total | ${formatCount(r.completed)} completed | ${paint(`${formatCount(r.failed)} failed`, r.failed > 0 ? 'bad' : 'plain', colorize)} | ${formatCount(r.cancelled)} cancelled | success ${formatPercent(r.successRate)}`,
    `${label('Run time:')}${pct(r.durationMs)}`,
    `${label('Cold start:')}${pct(o.coldStartMs)}`,
    `${label('Wake:')}${pct(o.wakeMs)}`,
    `${label('Checkpoints:')}${formatCount(o.checkpoint.count)} (${o.checkpoint.failed} failed)  restore success ${formatPercent(o.checkpoint.restoreSuccessRate)}  avg ${formatBytes(o.checkpoint.avgSizeBytes)}`,
    `${label('Prebuilds:')}hit rate ${formatPercent(o.prebuild.hitRate)}  ${o.prebuild.ready} ready  ${o.prebuild.failed} failed`,
    `${label('Gateway:')}${formatCount(o.gateway.requests)} requests  errors ${formatPercent(o.gateway.errorRate)}  latency ${pct(o.gateway.latencyMs)}  cost ${formatMicros(o.gateway.costMicros)}`,
    `${label('Billing:')}${formatCount(o.billing.machineMinutes)} machine min (${formatMicros(o.billing.machineMicros)})  model ${formatMicros(o.billing.modelMicros)}  total ${formatMicros(o.billing.machineMicros + o.billing.modelMicros)}`,
  ];
  const errors = o.errors ?? [];
  if (errors.length > 0) {
    lines.push('');
    lines.push(bold(`Recent errors (${errors.length}):`));
    for (const e of errors.slice(0, 10)) {
      lines.push(
        `  ${formatRelativeTime(e.time, now).padEnd(8)}  ${e.type}${e.machineId ? `  machine ${shortId(e.machineId)}` : ''}${e.threadId ? `  thread ${shortId(e.threadId)}` : ''}  ${summarizeEventData(e, 70)}`
      );
    }
  }
  return lines.join('\n');
};

// ── runs ─────────────────────────────────────────────────────────────────

const runTone = (status: string) =>
  status === 'completed' ? 'good' : status === 'failed' || status === 'error' ? 'bad' : status === 'running' ? 'warn' : 'muted';

export const formatAdminRunsText = (runs: AdminRun[], colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (runs.length === 0) return `${bold('Runs (0):')}\n  (no runs in this window)`;
  return [
    bold(`Runs (${runs.length}):`),
    renderTable(
      ['TURN', 'THREAD', 'STATUS', 'TARGET', 'HARNESS', 'MODEL', 'STARTED', 'DURATION', 'WAKE', 'COST', 'ERROR'],
      runs.map((r) => [
        r.turnId,
        truncate(r.threadTitle || shortId(r.threadId), 24),
        paint(r.status, runTone(r.status), colorize),
        r.machineId ? `machine ${shortId(r.machineId)}` : r.targetKind,
        r.harness,
        truncate(r.model, 22),
        formatRelativeTime(r.startedAt, now),
        formatLatencyMs(r.durationMs),
        r.wakeMs ? formatLatencyMs(r.wakeMs) : '-',
        r.costMicros ? formatMicros(r.costMicros) : '-',
        truncate(r.errorCode ?? '', 20),
      ]),
      colorize
    ),
    'Trace a run with `ton admin trace <turnId>`.',
  ].join('\n');
};

// ── trace waterfall ──────────────────────────────────────────────────────

type SpanNode = { span: TraceSpan; startMs: number; endMs: number; children: SpanNode[] };

/** Build the span forest: children under their parent, roots are spans whose parent is absent. */
export const buildSpanTree = (spans: TraceSpan[]): SpanNode[] => {
  const nodes = new Map<string, SpanNode>();
  for (const span of spans) {
    const startMs = Date.parse(span.start);
    const endRaw = Date.parse(span.end);
    nodes.set(span.spanId, {
      span,
      startMs,
      endMs: Number.isNaN(endRaw) ? startMs : Math.max(endRaw, startMs),
      children: [],
    });
  }
  const roots: SpanNode[] = [];
  for (const node of nodes.values()) {
    const parent = node.span.parentSpanId ? nodes.get(node.span.parentSpanId) : undefined;
    if (parent && parent !== node) parent.children.push(node);
    else roots.push(node);
  }
  const byStart = (a: SpanNode, b: SpanNode) => a.startMs - b.startMs || a.span.name.localeCompare(b.span.name);
  const sortTree = (list: SpanNode[]) => {
    list.sort(byStart);
    for (const n of list) sortTree(n.children);
  };
  sortTree(roots);
  return roots;
};

const BAR_WIDTH = 24;

/**
 * Text waterfall: one row per span, indented by depth, with its offset from the trace
 * start, its duration, and a bar positioned on a shared timeline.
 */
export const formatTraceWaterfall = (trace: AdminTrace, colorize: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const spans = trace.spans ?? [];
  const header = `${bold(`Trace ${trace.traceId}`)}  turn ${trace.turnId}`;
  if (spans.length === 0) return `${header}\n  (no spans recorded for this run)`;

  const roots = buildSpanTree(spans);
  const all: SpanNode[] = [];
  const walk = (list: SpanNode[]) => {
    for (const n of list) {
      all.push(n);
      walk(n.children);
    }
  };
  walk(roots);
  const t0 = Math.min(...all.map((n) => n.startMs));
  const t1 = Math.max(...all.map((n) => n.endMs));
  const total = Math.max(1, t1 - t0);

  const rows: string[][] = [];
  const visit = (list: SpanNode[], prefix: string, depth: number) => {
    list.forEach((node, i) => {
      const last = i === list.length - 1;
      const branch = depth === 0 ? '' : last ? '└─ ' : '├─ ';
      const s = node.span;
      const offset = node.startMs - t0;
      const dur = node.endMs - node.startMs;
      const from = Math.min(BAR_WIDTH - 1, Math.floor((offset / total) * BAR_WIDTH));
      const width = Math.max(1, Math.round((dur / total) * BAR_WIDTH));
      const bar = `${' '.repeat(from)}${'█'.repeat(Math.min(width, BAR_WIDTH - from))}`.padEnd(BAR_WIDTH);
      const failed = s.status === 'error';
      const where = s.machineId ? ` ${dim(`machine ${shortId(s.machineId)}`)}` : '';
      rows.push([
        `${prefix}${branch}${s.name}${where}`,
        `+${offset}ms`,
        `${dur}ms`,
        paint(bar, failed ? 'bad' : 'good', colorize),
        failed ? paint(`error${s.statusMessage ? `: ${truncate(s.statusMessage, 40)}` : ''}`, 'bad', colorize) : 'ok',
      ]);
      const childPrefix = depth === 0 ? '' : `${prefix}${last ? '   ' : '│  '}`;
      visit(node.children, childPrefix, depth + 1);
    });
  };
  visit(roots, '', 0);

  const lines = [
    `${header}  total ${total}ms (${formatLatencyMs(total)})  spans ${spans.length}`,
    renderTable(['SPAN', 'OFFSET', 'DURATION', 'TIMELINE', 'STATUS'], rows, colorize),
  ];
  const events = trace.events ?? [];
  if (events.length > 0) {
    lines.push('');
    lines.push(bold(`Events (${events.length}):`));
    for (const e of [...events].sort((a, b) => Date.parse(a.time) - Date.parse(b.time))) {
      const at = Date.parse(e.time) - t0;
      lines.push(
        `  ${`+${Number.isNaN(at) ? '?' : at}ms`.padEnd(10)} ${padVisible(formatSeverity(e.severity, colorize), 5)} ${e.type}  ${summarizeEventData(e, 70)}`
      );
    }
  }
  return lines.join('\n');
};

// ── events / stability / gateway / audit ─────────────────────────────────

export const formatAdminEventsText = (events: TelemetryEvent[], colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (events.length === 0) return `${bold('Events (0):')}\n  (no matching events)`;
  return [
    bold(`Events (${events.length}):`),
    renderTable(
      ['TIME', 'SEVERITY', 'TYPE', 'SOURCE', 'MACHINE', 'THREAD', 'DETAIL'],
      events.map((e) => [
        formatRelativeTime(e.time, now),
        formatSeverity(e.severity, colorize),
        e.type,
        e.source,
        e.machineId ? shortId(e.machineId) : '-',
        e.threadId ? shortId(e.threadId) : '-',
        summarizeEventData(e, 50),
      ]),
      colorize
    ),
  ].join('\n');
};

export const formatAdminStabilityText = (s: AdminStability, colorize: boolean): string => {
  const bold = (x: string) => (colorize ? pc.bold(x) : x);
  const lines = [
    bold(`Stability (${s.range})`),
    `OOM kills: ${formatCount(s.oomKills)}   daemon disconnects: ${formatCount(s.daemonDisconnects)}   reconciler repairs: ${formatCount(s.reconcilerRepairs)}`,
  ];
  lines.push('');
  if (s.lifecycle.length === 0) {
    lines.push(`${bold('Lifecycle (0):')} none`);
  } else {
    lines.push(bold('Lifecycle:'));
    lines.push(
      renderTable(
        ['TRANSITION', 'COUNT', 'FAILED', 'FAIL %', 'P95'],
        s.lifecycle.map((l) => [
          l.type,
          formatCount(l.count),
          paint(formatCount(l.failed), l.failed > 0 ? 'bad' : 'plain', colorize),
          l.count > 0 ? formatPercent(l.failed / l.count) : '-',
          formatLatencyMs(l.p95Ms),
        ]),
        colorize
      )
    );
  }
  lines.push('');
  if (s.failureCodes.length === 0) {
    lines.push(`${bold('Failure codes (0):')} none`);
  } else {
    lines.push(bold('Failure codes:'));
    lines.push(renderTable(['CODE', 'COUNT'], s.failureCodes.map((f) => [f.code, formatCount(f.count)]), colorize));
  }
  lines.push('');
  if (s.machineErrors.length === 0) {
    lines.push(`${bold('Machines with errors (0):')} none`);
  } else {
    lines.push(bold(`Machines with errors (${s.machineErrors.length}):`));
    lines.push(
      renderTable(
        ['MACHINE', 'NAME', 'ERRORS', 'LAST ERROR'],
        s.machineErrors.map((m) => [shortId(m.machineId), truncate(m.name, 24), formatCount(m.errors), truncate(m.lastError ?? '', 60)]),
        colorize
      )
    );
  }
  return lines.join('\n');
};

export const formatGatewayLogText = (logs: GatewayRequestLog[], colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (logs.length === 0) return `${bold('Gateway requests (0):')}\n  (no requests)`;
  return [
    bold(`Gateway requests (${logs.length}):`),
    renderTable(
      ['TIME', 'STATUS', 'ROUTE', 'ENDPOINT', 'MODEL', 'PRINCIPAL', 'LATENCY', 'TTFB', 'IN', 'OUT', 'COST', 'ERROR'],
      logs.map((g) => [
        formatRelativeTime(g.time, now),
        paint(String(g.status), g.status >= 500 ? 'bad' : g.status >= 400 ? 'warn' : 'good', colorize),
        truncate(g.route, 18),
        truncate(g.endpoint, 22),
        truncate(g.model, 22),
        g.apiKeyId ? `key ${shortId(g.apiKeyId)}` : g.turnId ? `turn ${shortId(g.turnId)}` : g.principalKind,
        formatLatencyMs(g.latencyMs),
        g.stream ? formatLatencyMs(g.ttfbMs) : '-',
        formatTokens(g.inputTokens),
        formatTokens(g.outputTokens),
        formatMicros(g.costMicros),
        truncate(g.error ?? '', 30),
      ]),
      colorize
    ),
  ].join('\n');
};

export const formatAuditLogText = (entries: AuditLogEntry[], colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (entries.length === 0) return `${bold('Audit log (0):')}\n  (no entries)`;
  return [
    bold(`Audit log (${entries.length}):`),
    renderTable(
      ['TIME', 'ACTOR', 'ACTION', 'RESOURCE', 'OUTCOME', 'DETAIL'],
      entries.map((a) => [
        formatRelativeTime(a.time, now),
        truncate(`${a.actorKind}:${a.actorId}`, 28),
        a.action,
        truncate(a.resource, 36),
        paint(a.outcome, a.outcome === 'allowed' ? 'good' : a.outcome === 'denied' ? 'warn' : 'bad', colorize),
        truncate(a.detail ? JSON.stringify(a.detail) : '', 40),
      ]),
      colorize
    ),
  ].join('\n');
};

// ── Command ──────────────────────────────────────────────────────────────

export const runAdminCommand = async (
  args: string[],
  options: AdminCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const range = () => oneOf(optString(options.range), RANGES, '--range');
  const limit = () => optInt(options.limit, '--limit', 1, 1000) ?? 50;

  return withApiHints({ feature: 'admin observability' }, async () => {
    switch (subcommand) {
      case undefined:
      case 'overview': {
        const overview = await client.getAdminOverview(range());
        if (json) {
          writeJson(runtime, overview);
          return 0;
        }
        writeLine(runtime, formatAdminOverviewText(overview, colorize, now));
        return 0;
      }

      case 'runs': {
        const runs = await client.listAdminRuns({ status: optString(options.status), limit: limit() });
        if (json) {
          writeJson(runtime, runs);
          return 0;
        }
        writeLine(runtime, formatAdminRunsText(runs, colorize, now));
        return 0;
      }

      case 'trace': {
        const turnId = optString(rest[0]);
        if (!turnId) throw new SilentError('Usage: ton admin trace <turnId>');
        const trace = await withApiHints(
          { feature: 'admin observability', noun: 'run', ref: turnId, listCommand: 'ton admin runs' },
          () => client.getAdminTrace(turnId)
        );
        if (json) {
          writeJson(runtime, trace);
          return 0;
        }
        writeLine(runtime, formatTraceWaterfall(trace, colorize));
        return 0;
      }

      case 'events': {
        const machine = optString(options.machine);
        const thread = optString(options.thread);
        const events = await client.listAdminEvents({
          type: optString(options.type),
          machineId: machine ? await resolveMachineId(client, machine, false) : undefined,
          threadId: thread ? await resolveThreadId(client, thread, runtime, options) : undefined,
          severity: oneOf(optString(options.severity), SEVERITIES, '--severity'),
          limit: limit(),
        });
        if (json) {
          writeJson(runtime, events);
          return 0;
        }
        writeLine(runtime, formatAdminEventsText(events, colorize, now));
        return 0;
      }

      case 'stability': {
        const stability = await client.getAdminStability(range());
        if (json) {
          writeJson(runtime, stability);
          return 0;
        }
        writeLine(runtime, formatAdminStabilityText(stability, colorize));
        return 0;
      }

      case 'gateway': {
        const logs = await client.listGatewayRequests({
          limit: limit(),
          apiKeyId: optString(options.apiKey),
        });
        if (json) {
          writeJson(runtime, logs);
          return 0;
        }
        writeLine(runtime, formatGatewayLogText(logs, colorize, now));
        return 0;
      }

      case 'audit': {
        const entries = await client.listAuditLog({ limit: limit(), action: optString(options.action) });
        if (json) {
          writeJson(runtime, entries);
          return 0;
        }
        writeLine(runtime, formatAuditLogText(entries, colorize, now));
        return 0;
      }

      case 'hold':
      case 'resume':
      case 'status':
        return runTurnHoldCommand(subcommand, options, runtime);

      default:
        throw new SilentError(`Unknown admin subcommand "${subcommand}". Usage: ${USAGE}`);
    }
  });
};

export const registerAdminCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('admin [...args]', 'Workspace observability: overview, runs, traces, events, audit. Hold new turns for an update')
    .usage(USAGE)
    .option('--range <range>', '24h | 7d | 30d (overview, stability)')
    .option('--status <status>', 'Run status filter (runs)')
    .option('--limit <n>', 'Max rows (runs, events, gateway, audit; default 50)')
    .option('--type <type>', 'Event type filter (events)')
    .option('--machine <id>', 'Machine ID or prefix (events)')
    .option('--thread <id>', 'Thread ID or prefix (events)')
    .option('--severity <level>', 'info | warn | error (events)')
    .option('--action <action>', 'Audit action filter (audit)')
    .option('--api-key <id>', 'API key ID filter (gateway)')
    .option('--minutes <n>', 'How long new turns are held (hold; default 15, max 60)')
    .option('--change-end', 'Move the end of the hold that is on (hold)')
    .action((args: string[] | undefined, options: AdminCommandOptions) =>
      runAdminCommand((args ?? []).map(String), options, runtime)
    );
};
