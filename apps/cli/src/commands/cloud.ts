import type {
  CloudConfig,
  CloudProjectSnapshots,
  CloudSandbox,
  CloudSandboxDetail,
  CloudSandboxEvent,
  CloudSandboxLogLine,
  CloudSandboxStateFilter,
  CloudSize,
  CloudSnapshot,
} from '@ton618/core/protocol';
import { CLOUD_END_REASON_LABEL, isCloudSandboxTerminal } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { oneOf, optInt, optList, optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { isFullId, matchByPrefix } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  isThreadCode,
  resolveCurrentThreadId,
  resolveProjectId,
  resolveThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { paint, summarizeEventData, type Tone } from '../ui/cloud';
import {
  formatBytes,
  formatDuration,
  formatMicros,
  formatRelativeTime,
  formatUntil,
  renderTable,
  truncate,
} from '../ui/format';
import { resolveEnvProjectId } from './env';

// `ton cloud` (alias `ton sandbox`): cloud sandboxes (TON-203). Routes: docs/cloud/CONTRACT.md.
// Every line about a sandbox carries its service ("E2B · default") and its request id (req_…),
// the id people quote when something goes wrong.

export type CloudCommandOptions = GlobalCliOptions & {
  state?: string | string[];
  thread?: string | number;
  project?: string | number;
  kind?: string;
  since?: string | number;
  limit?: number | string;
  yes?: boolean;
  minutes?: number | string;
  follow?: boolean;
  level?: string;
  branch?: string | number;
  set?: string | number;
};

type Client = ReturnType<TonCommandRuntime['createClient']>;

export const CLOUD_USAGE =
  'ton cloud [list|show|kill|extend|logs|snapshot|size] [...args]';

const STATE_FILTERS: readonly CloudSandboxStateFilter[] = [
  'starting',
  'running',
  'working',
  'paused',
  'ended',
  'failed',
  'unavailable',
  'live',
];

const LOG_LEVELS = ['debug', 'info', 'warn', 'error'] as const;

/** A sandbox id is `sbx_` + 24 characters; shorter `sbx_…` input is a prefix. */
const SANDBOX_ID_LEN = 28;
const REQUEST_ID_PREFIX = 'req_';
const LOG_POLL_MS = 2000;
const LOG_STATE_CHECK_EVERY = 5;
const LOG_TAIL_LINES = 15;

// ── Small formatters ─────────────────────────────────────────────────────

/** `7d`, `24h`, `5m` for round values, else the seconds-inclusive duration. */
export const formatSecondsShort = (seconds: number | undefined): string => {
  if (seconds === undefined || !Number.isFinite(seconds) || seconds <= 0) return '-';
  if (seconds % 86_400 === 0) return `${seconds / 86_400}d`;
  if (seconds % 3600 === 0) return `${seconds / 3600}h`;
  if (seconds % 60 === 0) return `${seconds / 60}m`;
  return formatDuration(seconds * 1000);
};

const gib = (mb: number | undefined): string => {
  if (!mb) return '-';
  const v = mb / 1024;
  return `${Number.isInteger(v) ? v : v.toFixed(1)} GiB`;
};

export const formatCloudSize = (s: Pick<CloudSize, 'vcpu' | 'memoryMb' | 'diskMb'>): string =>
  `${s.vcpu} vCPU, ${gib(s.memoryMb)}, ${gib(s.diskMb)}`;

/** "E2B · default" (provider label and the service it lives on). */
export const formatServiceLabel = (s: Pick<CloudSandbox, 'providerLabel' | 'provider' | 'serviceName'>): string =>
  [s.providerLabel || s.provider, s.serviceName].filter(Boolean).join(' · ') || '-';

/** "E2B · default · req_…": the line people quote. */
export const formatSandboxWhere = (s: CloudSandbox): string =>
  [formatServiceLabel(s), s.requestId].filter((v) => v && v !== '-').join(' · ');

const displayTone = (s: CloudSandbox): Tone => {
  switch (s.display) {
    case 'running':
      return 'good';
    case 'starting':
    case 'unavailable':
      return 'warn';
    case 'failed':
      return 'bad';
    default:
      return 'muted';
  }
};

/** `running`, `working`, `ended (idle)`, `unavailable`: the list's state cell. */
export const formatSandboxState = (s: CloudSandbox, colorize: boolean): string => {
  let word: string = s.display || s.state;
  if (s.display === 'running' && s.busy) word = 'working';
  if ((s.display === 'ended' || s.display === 'failed') && s.endReason) word = `${word} (${s.endReason})`;
  if (s.busy && s.display === 'running') return colorize ? pc.cyan(word) : word;
  return paint(word, displayTone(s), colorize);
};

/** Metered running seconds, plus the live part since `meteredAt` while it runs. */
export const liveRunSeconds = (s: CloudSandbox, now: Date): number => {
  let secs = s.runSeconds || 0;
  if (s.state === 'running' && s.meteredAt) {
    const at = Date.parse(s.meteredAt);
    if (!Number.isNaN(at) && now.getTime() > at) secs += Math.floor((now.getTime() - at) / 1000);
  }
  return secs;
};

const threadCell = (s: CloudSandbox): string => {
  if (s.kind === 'prebuild') return 'prebuild';
  return s.thread?.code || (s.threadId ? s.threadId.slice(0, 8) : '-');
};

const endReasonLabel = (reason: string | undefined): string =>
  reason ? (CLOUD_END_REASON_LABEL as Record<string, string>)[reason] ?? reason : '';

// ── Availability (`ton cloud`) ───────────────────────────────────────────

export const formatCloudConfigText = (cfg: CloudConfig, colorize: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const services = cfg.services ?? [];
  const primary = services.find((s) => s.available) ?? services[0];
  const label = primary
    ? `${primary.providerLabel || primary.provider} · ${primary.name}`
    : cfg.provider?.label ?? '';
  if (!cfg.enabled) {
    const lines = [`${bold('Cloud:')} ${paint('off', 'muted', colorize)}${label ? ` · ${label}` : ''}`];
    if (cfg.provider?.problem) lines.push(`  ${cfg.provider.problem}`);
    lines.push(
      '  Threads run on your own devices. An operator turns Cloud on (TON618_CLOUD_PROVIDER and the E2B_* settings).'
    );
    return lines.join('\n');
  }
  const available = cfg.provider ? cfg.provider.available : primary?.available !== false;
  const lines = [
    `${bold('Cloud:')} ${available ? paint('on', 'good', colorize) : paint('unavailable', 'warn', colorize)}${label ? ` · ${label}` : ''}`,
  ];
  if (cfg.provider?.problem) lines.push(`  problem:    ${cfg.provider.problem}`);
  if (services.length > 0) {
    lines.push(
      `  services:   ${services
        .map((s) => `${s.name} (${s.available ? paint('up', 'good', colorize) : paint('down', 'bad', colorize)})`)
        .join(' · ')}`
    );
  }
  lines.push(`  running:    ${cfg.running} of ${cfg.limits.maxRunning} per workspace`);
  if (cfg.sizes.length > 0) {
    lines.push(
      `  sizes:      ${cfg.sizes
        .map((s) => `${s.id}: ${formatCloudSize(s)}${s.id === cfg.defaultSize ? ' (default)' : ''}`)
        .join(' · ')}`
    );
  }
  if (cfg.ratePerHourMicros > 0) {
    lines.push(`  rate:       ${formatMicros(cfg.ratePerHourMicros)}/h at ${cfg.defaultSize}`);
  }
  const l = cfg.limits;
  const idle =
    l.idleAction === 'pause'
      ? `pauses after ${formatSecondsShort(l.idleAfterSeconds)} idle; paused sandboxes are deleted after ${formatSecondsShort(l.pausedRetentionSeconds)}`
      : `ends after ${formatSecondsShort(l.idleAfterSeconds)} idle (work is committed and pushed first)`;
  lines.push(`  idle:       ${idle}`);
  lines.push(`  longest run: ${formatSecondsShort(l.maxRunSeconds)}`);
  if (cfg.provider) {
    if (cfg.provider.template || cfg.provider.os) {
      const tpl = [cfg.provider.template, cfg.provider.os ? `(${cfg.provider.os})` : ''].filter(Boolean).join(' ');
      lines.push(`  template:   ${tpl}`);
    }
    const features: string[] = [];
    if (cfg.provider.pty) features.push('pty');
    if (cfg.provider.desktop) features.push(cfg.provider.desktopPort ? `desktop (:${cfg.provider.desktopPort})` : 'desktop');
    if (cfg.provider.ports) features.push('ports');
    if (features.length > 0) {
      lines.push(`  features:   ${features.join(' · ')}`);
    }
    lines.push(
      `  snapshots:  ${cfg.provider.snapshots ? `yes, deleted after ${formatSecondsShort(l.snapshotExpireAfterSeconds)} unused` : 'no'}`
    );
    lines.push(
      `  isolation:  ${cfg.provider.isolation}   pause: ${!cfg.provider.pause ? 'no' : cfg.provider.memoryPause ? 'memory and files' : 'files only'}`
    );
  }
  return lines.join('\n');
};

// ── List ─────────────────────────────────────────────────────────────────

export const formatSandboxListText = (
  sandboxes: CloudSandbox[],
  colorize: boolean,
  now: Date,
  more = false
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (sandboxes.length === 0) {
    return `${bold('Cloud sandboxes (0):')}\n  (none; a thread started with "Run in cloud" or Continue in cloud gets one)`;
  }
  const rows = sandboxes.map((s) => [
    s.id,
    formatSandboxState(s, colorize),
    threadCell(s),
    truncate(s.projectName || '-', 18),
    formatServiceLabel(s),
    s.size || '-',
    formatDuration(liveRunSeconds(s, now) * 1000),
    formatMicros(s.costMicros),
    formatRelativeTime(s.endedAt || s.startedAt || s.requestedAt, now),
    s.requestId,
  ]);
  const out = [
    bold(`Cloud sandboxes (${sandboxes.length}):`),
    renderTable(
      ['ID', 'STATE', 'THREAD', 'PROJECT', 'SERVICE', 'SIZE', 'RAN', 'COST', 'WHEN', 'REQUEST ID'],
      rows,
      colorize
    ),
  ];
  if (more) out.push('  (more on the server: narrow with --since/--state, or raise --limit up to 200)');
  return out.join('\n');
};

// ── Detail ───────────────────────────────────────────────────────────────

const eventDetail = (e: CloudSandboxEvent): string => {
  const parts: string[] = [];
  if (e.serviceName) parts.push(e.serviceName);
  if (e.reason) parts.push(endReasonLabel(e.reason) || e.reason);
  const data = summarizeEventData({ data: e.data }, 60);
  if (data !== '-') parts.push(data);
  if (e.providerRequestId) parts.push(`provider ${e.providerRequestId}`);
  return parts.join(' · ') || '-';
};

export const formatSandboxDetailText = (
  detail: CloudSandboxDetail,
  colorize: boolean,
  now: Date,
  eventLimit = 40
): string => {
  const s = detail.sandbox;
  const bold = (v: string) => (colorize ? pc.bold(v) : v);
  const dim = (v: string) => (colorize ? pc.dim(v) : v);
  const owner =
    s.kind === 'prebuild'
      ? `prebuild${s.projectName ? ` of ${s.projectName}` : ''}`
      : s.thread
        ? `thread ${s.thread.code || s.thread.id}${s.thread.title ? ` "${truncate(s.thread.title, 48)}"` : ''}`
        : s.threadId
          ? `thread ${s.threadId}`
          : '';
  const lines: string[] = [`${bold(`Sandbox ${s.id}`)}${owner ? ` ${dim(`(${owner})`)}` : ''}`];
  lines.push(`  ${formatSandboxWhere(s)}`);
  const since = s.display === 'running' || s.display === 'starting' ? s.lastRunningAt || s.startedAt : s.pausedAt || s.endedAt;
  lines.push(
    `  state:     ${formatSandboxState(s, colorize)}${dim(` (${s.state})`)}${since ? `  since ${formatRelativeTime(since, now)}` : ''}`
  );
  if (s.unavailable && s.serviceProblem) lines.push(`  service:   ${s.serviceProblem}`);
  if (s.size || s.vcpu) {
    const spec = s.vcpu ? `  ${formatCloudSize({ vcpu: s.vcpu, memoryMb: s.memoryMb ?? 0, diskMb: s.diskMb ?? 0 })}` : '';
    lines.push(`  size:      ${s.size || '-'}${spec}${s.startedFrom ? `   started from ${s.startedFrom}` : ''}`);
  }
  if (s.providerRef) lines.push(`  provider:  ${s.providerRef}${s.attempts && s.attempts > 1 ? `   (failed over: ${s.attempts} services tried)` : ''}`);
  lines.push(
    `  ran:       ${formatDuration(liveRunSeconds(s, now) * 1000)} over ${s.runs || 1} run${(s.runs || 1) === 1 ? '' : 's'}   cost ${formatMicros(s.costMicros)}`
  );
  if (s.expiresAt && !isCloudSandboxTerminal(s.state)) {
    const what = s.display === 'paused' ? 'deleted' : s.busy ? 'lease renews' : 'idle action';
    lines.push(`  expires:   ${formatUntil(s.expiresAt, now)} (${what})`);
  }
  if (s.endedAt) {
    lines.push(`  ended:     ${formatRelativeTime(s.endedAt, now)}${s.endReason ? `: ${endReasonLabel(s.endReason)}` : ''}`);
  }
  if (s.error) lines.push(`  error:     ${s.error}`);
  if (s.agentConnected !== undefined && !isCloudSandboxTerminal(s.state)) {
    lines.push(`  agent:     ${s.agentConnected ? 'connected' : 'not connected'}`);
  }

  const events = detail.events ?? [];
  if (events.length > 0) {
    const shown = events.slice(-eventLimit);
    lines.push('');
    lines.push(bold(`Timeline (${shown.length}${shown.length < events.length ? ` of ${events.length}` : ''}):`));
    lines.push(
      renderTable(
        ['WHEN', 'EVENT', 'STATE', 'BY', 'REQUEST ID', 'DETAIL'],
        shown.map((e) => [
          formatRelativeTime(e.at, now),
          paint(e.type, e.type.includes('fail') || e.type === 'service_unavailable' ? 'bad' : 'plain', colorize),
          e.toState ? `${e.fromState ? `${e.fromState} → ` : ''}${e.toState}` : '-',
          e.actorName || e.actorKind || '-',
          e.requestId || '-',
          truncate(eventDetail(e), 70),
        ]),
        colorize
      )
    );
  }
  if (!detail.canManage && !isCloudSandboxTerminal(s.state)) {
    lines.push('');
    lines.push(dim('  Only its owner or a workspace admin can extend or end it.'));
  }
  return lines.join('\n');
};

// ── Snapshots ────────────────────────────────────────────────────────────

const snapshotTone = (status: string): Tone =>
  status === 'ready' ? 'good' : status === 'failed' ? 'bad' : status === 'none' ? 'muted' : 'warn';

export const formatSnapshotsText = (
  snaps: CloudProjectSnapshots,
  projectLabel: string,
  colorize: boolean,
  now: Date,
  log?: { branch: string; text: string }
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const head = `${bold(`Cloud snapshots for ${projectLabel}`)}${snaps.repo ? ` (${snaps.repo})` : ''}`;
  if (!snaps.supported) {
    return `${head}\n  No cloud service here can take snapshots; every sandbox sets up from scratch.`;
  }
  const lines = [head];
  if (!snaps.enabled) lines.push('  "Use cloud snapshots" is off for this project; sandboxes set up from scratch.');
  if (snaps.snapshots.length === 0) {
    lines.push('  (none yet; the first cloud thread builds the default branch snapshot)');
  } else {
    lines.push(
      renderTable(
        ['BRANCH', 'STATUS', 'COMMIT', 'BUILT', 'LAST USED', 'EXPIRES', 'SERVICE', 'SIZE'],
        snaps.snapshots.map((s: CloudSnapshot) => [
          `${s.branch}${s.isDefaultBranch ? ' *' : ''}`,
          paint(s.status, snapshotTone(s.status), colorize),
          s.sourceCommit ? s.sourceCommit.slice(0, 7) : '-',
          formatRelativeTime(s.snapshotAt, now),
          formatRelativeTime(s.lastUsedAt, now),
          s.expiresAt ? formatUntil(s.expiresAt, now) : '-',
          [s.provider === 'e2b' ? 'E2B' : s.provider, s.serviceName].filter(Boolean).join(' · ') || '-',
          formatBytes(s.sizeBytes),
        ]),
        colorize
      )
    );
    const failed = snaps.snapshots.filter((s) => s.error);
    for (const s of failed) lines.push(`  ${s.branch}: ${s.error}`);
    // The build's steps (TON-209): the shown branch's last or running build.
    const shown = (log && snaps.snapshots.find((s) => s.branch === log.branch)) || undefined;
    if (shown?.buildSteps?.length) {
      lines.push('');
      lines.push(bold(`Build steps (${shown.branch}${shown.buildRequestId ? `, request ${shown.buildRequestId}` : ''}):`));
      for (const st of shown.buildSteps) {
        const mark = st.status === 'completed' ? 'ok ' : st.status === 'error' ? 'ERR' : st.status === 'skipped' ? '-- ' : st.status === 'running' ? '.. ' : '   ';
        const dur = st.durationMs ? ` ${(st.durationMs / 1000).toFixed(1)}s` : '';
        lines.push(`  ${paint(mark, st.status === 'error' ? 'bad' : 'muted', colorize)} ${st.label}${st.detail ? ` · ${st.detail}` : ''}${dur}`);
      }
    }
    lines.push(
      `  * default branch. A snapshot unused for ${formatSecondsShort(snaps.expireAfterSeconds)} is deleted; the next cloud thread rebuilds it.`
    );
  }
  if (log && log.text.trim()) {
    const tail = log.text.trimEnd().split('\n').slice(-LOG_TAIL_LINES);
    lines.push('');
    lines.push(bold(`Build log (${log.branch}, last ${tail.length} lines):`));
    for (const l of tail) lines.push(`  ${l}`);
  }
  return lines.join('\n');
};

// ── Sizes ────────────────────────────────────────────────────────────────

const mib = (n: number) => (n >= 1024 ? `${Math.round((n / 1024) * 10) / 10} GB` : `${n} MB`);

/** The size ladder with the workspace default marked (`ton cloud size`). */
export const formatCloudSizesText = (cfg: CloudConfig, colorize: boolean, changed: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const from = cfg.workspaceDefaultSize ? 'workspace default' : 'server default';
  const lines = [bold(`Default cloud size: ${cfg.defaultSize} (${from})`)];
  lines.push(
    renderTable(
      ['', 'SIZE', 'CPU', 'RAM', 'DISK', ...(cfg.ratesSet ? ['PER HOUR'] : [])],
      cfg.sizes.map((s) => [
        s.id === cfg.defaultSize ? '*' : '',
        `${s.id}${s.label && s.label !== s.id ? ` (${s.label})` : ''}`,
        `${s.vcpu} vCPU`,
        mib(s.memoryMb),
        mib(s.diskMb),
        ...(cfg.ratesSet ? [s.ratePerHourMicros ? `$${(s.ratePerHourMicros / 1_000_000).toFixed(2)}` : '-'] : []),
      ]),
      colorize
    )
  );
  lines.push(
    changed
      ? '  Applies to the next sandbox; a running one keeps its size. A project\'s own Cloud size still wins.'
      : '  Change it with `ton cloud size --set <id>` (owners and admins; `--set default` = the server default). A project\'s own Cloud size wins.'
  );
  return lines.join('\n');
};

// ── Logs ─────────────────────────────────────────────────────────────────

export const formatLogLine = (l: CloudSandboxLogLine, colorize: boolean): string => {
  const level = (l.level || 'info').padEnd(5);
  const tone: Tone = l.level === 'error' ? 'bad' : l.level === 'warn' ? 'warn' : 'muted';
  return `${l.at}  ${paint(level, tone, colorize)}  ${l.message}`;
};

// ── Argument resolution ──────────────────────────────────────────────────

/** `7d`, `24h`, `30m`, `90s`, `2w` before now, as RFC3339. */
export const parseSince = (raw: string, now: Date): string => {
  const m = /^(\d+)\s*([smhdw])$/i.exec(raw.trim());
  if (!m) throw new SilentError(`--since must look like 30m, 24h, 7d or 2w (got "${raw}").`);
  const n = Number(m[1]);
  const unit = m[2]!.toLowerCase();
  const sec = { s: 1, m: 60, h: 3600, d: 86_400, w: 604_800 }[unit as 's' | 'm' | 'h' | 'd' | 'w'];
  return new Date(now.getTime() - n * sec * 1000).toISOString();
};

/** A thread ref (`TH-12`, `me`, id, prefix, title) to a thread id; codes are looked up. */
const resolveThreadIdForCloud = async (
  client: Client,
  raw: string,
  runtime: TonCommandRuntime,
  options: CloudCommandOptions
): Promise<string> => {
  const trimmed = raw.trim();
  if (isFullId(trimmed)) return trimmed;
  if (isThreadCode(trimmed)) {
    const code = trimmed.toUpperCase();
    const threads = await client.listThreads({ archived: true, limit: 500 });
    const hit = threads.find((t) => t.code?.toUpperCase() === code);
    if (!hit) throw new SilentError(`No thread ${code}. Run \`ton threads list\` to see thread codes.`);
    return hit.id;
  }
  return resolveThreadId(client, trimmed, runtime, options);
};

const listSome = async (client: Client, pages = 5): Promise<CloudSandbox[]> => {
  const out: CloudSandbox[] = [];
  let cursor: string | undefined;
  for (let i = 0; i < pages; i += 1) {
    const page = await client.listCloudSandboxes({ limit: 200, cursor });
    out.push(...page.sandboxes);
    if (!page.next) break;
    cursor = page.next;
  }
  return out;
};

/**
 * A sandbox reference: `sbx_…` (or a unique prefix of one), a request id `req_…`, or a thread
 * (`TH-12`, `me`, id, prefix): the thread's live sandbox, else (unless `live`) its latest one.
 */
export const resolveSandboxRef = async (
  client: Client,
  raw: string | undefined,
  runtime: TonCommandRuntime,
  options: CloudCommandOptions,
  live = false
): Promise<string> => {
  let ref = raw?.trim();
  if (!ref) {
    if (!resolveCurrentThreadId(runtime)) {
      throw new SilentError('Name a sandbox: an id (sbx_…), a request id (req_…) or a thread (TH-12). Run `ton cloud list`.');
    }
    ref = 'me';
  }
  if (ref.startsWith('sbx_')) {
    if (ref.length >= SANDBOX_ID_LEN) return ref;
    const all = await listSome(client, 1);
    return matchByPrefix(
      all.map((s) => ({ id: s.id, label: `${threadCell(s)} ${s.display}` })),
      ref,
      { noun: 'sandbox', listCommand: 'ton cloud list' }
    );
  }
  if (ref.startsWith(REQUEST_ID_PREFIX)) {
    const all = await listSome(client);
    const exact = all.find((s) => s.requestId === ref);
    if (exact) return exact.id;
    const prefixed = all.filter((s) => s.requestId.startsWith(ref!));
    if (prefixed.length === 1) return prefixed[0]!.id;
    if (prefixed.length > 1) {
      throw new SilentError(`Request id "${ref}" matches ${prefixed.length} sandboxes; use the full id.`);
    }
    throw new SilentError(
      `No sandbox of yours has request id "${ref}". Request ids of single calls (a pause, a kill) appear in \`ton cloud show <sandbox>\`; operators can search every workspace from the admin Cloud page.`
    );
  }
  const threadId = await resolveThreadIdForCloud(client, ref, runtime, options);
  const current = await client.getThreadSandbox(threadId);
  if (current) return current.id;
  if (live) throw new SilentError(`${ref} has no live cloud sandbox.`);
  const latest = await client.listCloudSandboxes({ threadId, limit: 1 });
  const last = latest.sandboxes[0];
  if (!last) throw new SilentError(`${ref} has never run in the cloud.`);
  return last.id;
};

// ── Command ──────────────────────────────────────────────────────────────

const followLogs = async (
  client: Client,
  id: string,
  options: CloudCommandOptions,
  runtime: TonCommandRuntime,
  level: string | undefined,
  colorize: boolean
): Promise<number> => {
  const json = isJsonMode(options);
  const seen = new Set<string>();
  const order: string[] = [];
  const emit = (lines: CloudSandboxLogLine[]) => {
    for (const l of lines) {
      const key = `${l.at}\u0000${l.level ?? ''}\u0000${l.message}`;
      if (seen.has(key)) continue;
      seen.add(key);
      order.push(key);
      if (order.length > 5000) seen.delete(order.shift()!);
      writeLine(runtime, json ? JSON.stringify(l) : formatLogLine(l, colorize));
    }
  };
  let cursor: string | undefined;
  for (let i = 0; ; i += 1) {
    const page = await client.getCloudSandboxLogs(id, { cursor, level, limit: 500 });
    emit(page.lines);
    if (page.next) cursor = page.next;
    if (i % LOG_STATE_CHECK_EVERY === 0) {
      const detail = await client.getCloudSandbox(id);
      if (isCloudSandboxTerminal(detail.sandbox.state)) {
        if (!json) writeLine(runtime, `(sandbox ${detail.sandbox.display}: ${endReasonLabel(detail.sandbox.endReason) || detail.sandbox.state})`);
        return 0;
      }
    }
    await runtime.sleep(LOG_POLL_MS);
  }
};

export const runCloudCommand = async (
  args: string[],
  options: CloudCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0] === undefined ? undefined : String(rest[0]);
  const addresses = ['show', 'get', 'kill', 'end', 'extend', 'logs', 'log'].includes(subcommand ?? '');
  const hints = addresses
    ? { feature: 'cloud sandboxes', noun: 'sandbox', ref, listCommand: 'ton cloud list' }
    : { feature: 'cloud sandboxes' };

  return withApiHints(hints, async () => {
    switch (subcommand) {
      case undefined:
      case 'status':
      case 'config': {
        const cfg = await client.getCloudConfig();
        if (json) {
          writeJson(runtime, cfg);
          return 0;
        }
        writeLine(runtime, formatCloudConfigText(cfg, colorize));
        return 0;
      }

      case 'list':
      case 'ls': {
        const states = optList(options.state).map((s) => oneOf(s, STATE_FILTERS, '--state')!);
        const threadRef = optString(options.thread);
        const project = optString(options.project);
        const since = optString(options.since);
        const kind = oneOf(optString(options.kind), ['thread', 'prebuild'] as const, '--kind');
        const limit = optInt(options.limit, '--limit', 1, 200) ?? 50;
        const page = await client.listCloudSandboxes({
          state: states.length ? states : undefined,
          threadId: threadRef ? await resolveThreadIdForCloud(client, threadRef, runtime, options) : undefined,
          projectId: project ? await resolveProjectId(client, project) : undefined,
          from: since ? parseSince(since, now) : undefined,
          kind,
          limit,
        });
        if (json) {
          writeJson(runtime, page);
          return 0;
        }
        writeLine(runtime, formatSandboxListText(page.sandboxes, colorize, now, Boolean(page.next)));
        return 0;
      }

      case 'show':
      case 'get': {
        const id = await resolveSandboxRef(client, ref, runtime, options);
        const detail = await client.getCloudSandbox(id);
        if (json) {
          writeJson(runtime, detail);
          return 0;
        }
        const limit = optInt(options.limit, '--limit', 1, 1000) ?? 40;
        writeLine(runtime, formatSandboxDetailText(detail, colorize, now, limit));
        return 0;
      }

      case 'kill':
      case 'end': {
        if (!ref?.trim()) throw new SilentError('Usage: ton cloud kill <sbx_id|req_id|TH-n> [--yes]');
        const id = await resolveSandboxRef(client, ref, runtime, options, true);
        await confirmDestructive(
          runtime,
          options,
          `End sandbox ${id}? Its disk is deleted; the thread and anything pushed stay, and the next message starts a fresh sandbox.`,
          `end sandbox ${id}`
        );
        const s = await client.killCloudSandbox(id);
        if (json) {
          writeJson(runtime, s);
          return 0;
        }
        writeLine(runtime, `Ending sandbox ${s.id || id} (${formatSandboxWhere({ ...s, id: s.id || id })}).`);
        return 0;
      }

      case 'extend': {
        const id = await resolveSandboxRef(client, ref, runtime, options, true);
        const minutes = optInt(options.minutes, '--minutes', 1, 240) ?? 60;
        const s = await client.extendCloudSandbox(id, minutes);
        if (json) {
          writeJson(runtime, s);
          return 0;
        }
        const until = s.expiresAt ? ` until ${s.expiresAt} (${formatUntil(s.expiresAt, now)})` : ` for ${minutes}m`;
        writeLine(runtime, `Sandbox ${s.id || id} stays up${until}. ${formatSandboxWhere({ ...s, id: s.id || id })}`);
        return 0;
      }

      case 'logs':
      case 'log': {
        const id = await resolveSandboxRef(client, ref, runtime, options);
        const level = oneOf(optString(options.level), LOG_LEVELS, '--level');
        if (options.follow === true) return followLogs(client, id, options, runtime, level, colorize);
        const limit = optInt(options.limit, '--limit', 1, 1000) ?? 200;
        const page = await client.getCloudSandboxLogs(id, { level, limit });
        if (json) {
          writeJson(runtime, page);
          return 0;
        }
        if (page.lines.length === 0) {
          writeLine(runtime, `(no logs for ${id}${level ? ` at ${level} or above` : ''})`);
          return 0;
        }
        writeLine(runtime, page.lines.map((l) => formatLogLine(l, colorize)).join('\n'));
        return 0;
      }

      case 'snapshot':
      case 'snapshots': {
        const rebuild = rest[0] === 'rebuild';
        const projectArg = optString(rebuild ? rest[1] : rest[0]) ?? optString(options.project);
        const projectId = await resolveEnvProjectId(client, { ...options, project: projectArg }, runtime);
        const branch = optString(options.branch);
        if (rebuild) {
          const snap = await client.rebuildCloudSnapshot(projectId, branch);
          if (json) {
            writeJson(runtime, snap);
            return 0;
          }
          writeLine(
            runtime,
            `Rebuilding the ${snap.branch || branch || 'default branch'} snapshot of ${snap.repo || projectId} (${snap.status}). Follow with \`ton cloud snapshot ${projectArg ?? projectId}\`.`
          );
          return 0;
        }
        const snaps = await client.getProjectCloudSnapshots(projectId);
        if (json) {
          writeJson(runtime, snaps);
          return 0;
        }
        const pick =
          (branch ? snaps.snapshots.find((s) => s.branch === branch) : undefined) ??
          snaps.snapshots.find((s) => s.status === 'failed' || s.status === 'building') ??
          snaps.snapshots.find((s) => s.isDefaultBranch);
        let log: { branch: string; text: string } | undefined;
        if (pick && pick.status !== 'none') {
          try {
            log = { branch: pick.branch, text: await client.getCloudSnapshotLog(projectId, pick.id) };
          } catch {
            log = undefined;
          }
        }
        const label = projectArg ?? (await client.getProject(projectId).then((p) => p.name).catch(() => projectId));
        writeLine(runtime, formatSnapshotsText(snaps, `project ${label}`, colorize, now, log));
        return 0;
      }

      case 'size': {
        // The workspace's default sandbox size (TON-209): read, or --set <id> (owners/admins;
        // `--set default` = the deployment's). Project overrides win over it.
        const raw = optString(options.set);
        let cfg = await client.getCloudConfig();
        if (raw !== undefined) {
          const want = raw === 'default' ? '' : raw;
          if (want && !cfg.sizes.some((s) => s.id === want)) {
            throw new SilentError(`Unknown size "${want}". Sizes: ${cfg.sizes.map((s) => s.id).join(', ')}.`);
          }
          cfg = await client.setCloudDefaultSize(want);
        }
        if (json) {
          writeJson(runtime, {
            defaultSize: cfg.defaultSize,
            workspaceDefaultSize: cfg.workspaceDefaultSize ?? '',
            deploymentDefaultSize: cfg.deploymentDefaultSize ?? '',
            sizes: cfg.sizes,
          });
          return 0;
        }
        writeLine(runtime, formatCloudSizesText(cfg, colorize, raw !== undefined));
        return 0;
      }

      default:
        throw new SilentError(`Unknown cloud subcommand "${subcommand}". Usage: ${CLOUD_USAGE}`);
    }
  });
};

/** `ton cloud` (aliases `sandbox`, `sandboxes`): cloud sandboxes and their project snapshots. */
export const registerCloudCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('cloud [...args]', 'Cloud sandboxes: availability, history with request ids, end, extend, logs, project snapshots')
    .alias('sandbox')
    .alias('sandboxes')
    .usage(CLOUD_USAGE)
    .option('--state <states>', 'Filter by state, comma-separated: starting, running, working, paused, ended, failed, unavailable, live (list)')
    .option('--thread <ref>', 'Only this thread\'s sandboxes: TH-12, me, id (list)')
    .option('--project <id>', 'Project ID or name (list; snapshot)')
    .option('--kind <kind>', 'thread | prebuild (list)')
    .option('--since <duration>', 'Only sandboxes requested in the last 30m, 24h, 7d, 2w (list)')
    .option('--limit <n>', 'Max rows (list, default 50, max 200), timeline events (show, default 40), log lines (logs, default 200)')
    .option('--minutes <minutes>', 'How long the idle timer restarts for, 1-240 (extend, default 60)')
    .option('-f, --follow', 'Keep printing new log lines until the sandbox ends (logs)')
    .option('--level <level>', 'Lowest log level: debug | info | warn | error (logs)')
    .option('--branch <branch>', 'Branch whose snapshot to show the log of or rebuild (snapshot; default: the default branch)')
    .option('-y, --yes', 'Skip the end confirmation (kill; required with --ai)')
    .option('--set <size>', 'Set the workspace default sandbox size: a size id, or default (size; owners and admins)')
    .action((args: string[] | undefined, options: CloudCommandOptions) =>
      runCloudCommand((args ?? []).map(String), options, runtime)
    );
};
