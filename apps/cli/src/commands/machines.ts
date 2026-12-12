import type {
  MachineCheckpoint,
  MachineDetail,
  MachineProviderId,
  MachinesConfig,
  TelemetryEvent,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isAICommand, isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { oneOf, optInt, optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { matchByPrefix, resolveMachineId } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  resolveProjectId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import {
  formatMachineStatus,
  formatSeverity,
  formatSleepCell,
  paint,
  summarizeEventData,
  uniquePrefixes,
} from '../ui/cloud';
import {
  formatBytes,
  formatDuration,
  formatMicros,
  formatPercent,
  formatRelativeTime,
  formatStatus,
  formatUntil,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type MachinesCommandOptions = GlobalCliOptions & {
  name?: string | number;
  project?: string | number;
  size?: string;
  provider?: string;
  start?: boolean;
  wait?: boolean;
  waitTimeout?: number;
  hours?: number | string;
  limit?: number | string;
  yes?: boolean;
};

const USAGE =
  'ton machines <list|create|show|wake|sleep|keep-awake|cancel-keep-awake|checkpoint|restore|delete|events|sizes|config> [...args]';

const PROVIDERS: readonly MachineProviderId[] = ['docker', 'cloudflare', 'aws'];

/** Display statuses a wake ends in. `idle`/`active` mean ready. */
const READY = new Set(['active', 'idle']);
const WAKE_FAILED = new Set(['error', 'deleting']);

const DEFAULT_WAIT_TIMEOUT_SEC = 600;
const WAIT_POLL_MS = 2000;

// ── Text formatting ──────────────────────────────────────────────────────

export const formatMachineListText = (
  machines: MachineDetail[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (machines.length === 0) {
    return `${bold('Machines (0):')}\n  (no cloud machines; create one with \`ton machines create\`)`;
  }
  const ids = uniquePrefixes(machines.map((m) => m.id));
  const rows = machines.map((m) => [
    ids.get(m.id) ?? shortId(m.id),
    truncate(m.name, 28),
    formatMachineStatus(m.displayStatus || m.state, colorize),
    m.size,
    m.provider,
    String(m.generation),
    formatSleepCell(m, now),
    String(m.threadIds?.length ?? 0),
  ]);
  return [
    bold(`Machines (${machines.length}):`),
    renderTable(
      ['ID', 'NAME', 'STATUS', 'SIZE', 'PROVIDER', 'GEN', 'SLEEPS IN/SLEPT', 'THREADS'],
      rows,
      colorize
    ),
  ].join('\n');
};

const formatCheckpointRows = (
  checkpoints: MachineCheckpoint[],
  colorize: boolean,
  now: Date
): string => {
  const ids = uniquePrefixes(checkpoints.map((c) => c.id));
  return renderTable(
    ['ID', 'KIND', 'STATUS', 'GEN', 'SIZE', 'FILES', 'REASON', 'CREATED'],
    checkpoints.map((c) => [
      ids.get(c.id) ?? shortId(c.id),
      c.kind,
      paint(
        c.status,
        c.status === 'committed' ? 'good' : c.status === 'failed' ? 'bad' : 'warn',
        colorize
      ),
      String(c.generation),
      formatBytes(c.sizeBytes),
      String(c.fileCount),
      truncate(c.error ? `${c.reason} (${c.error})` : c.reason, 36),
      formatRelativeTime(c.createdAt, now),
    ]),
    colorize
  );
};

export const formatMachineDetailText = (
  m: MachineDetail,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const status = formatMachineStatus(m.displayStatus || m.state, colorize);
  const lines: string[] = [
    `${bold(`Machine ${m.name}`)} ${dim(m.id)}`,
    `  status:      ${status}${m.state && m.state !== m.displayStatus ? dim(` (state ${m.state})`) : ''}${m.stateReason ? `  ${dim(m.stateReason)}` : ''}`,
    `  size:        ${m.size}   provider: ${m.provider}   generation: ${m.generation}`,
    `  node:        ${m.nodeId}${m.targetId ? `   target: ${m.targetId}` : ''}`,
  ];
  if (m.projectId || m.environmentId) {
    lines.push(
      `  project:     ${m.projectId ?? '-'}${m.environmentId ? `   environment: ${m.environmentId}` : ''}`
    );
  }
  const sleep = formatSleepCell(m, now);
  if (sleep !== '-') lines.push(`  sleep:       ${sleep}`);
  if (m.hibernatesAt) lines.push(`  hibernates:  ${formatUntil(m.hibernatesAt, now)}`);
  if (m.reclaimsAt) lines.push(`  reclaimed:   ${formatUntil(m.reclaimsAt, now)} (portable checkpoint is kept)`);
  lines.push(`  last active: ${formatRelativeTime(m.lastActiveAt, now)}   created: ${formatRelativeTime(m.createdAt, now)}`);
  if (m.error) {
    lines.push(`  error:       ${colorize ? pc.red(m.error) : m.error}`);
  }

  const leases = m.activeLeases ?? [];
  lines.push('');
  if (leases.length === 0) {
    lines.push(`${bold('Leases (0):')} ${dim('nothing holds it awake')}`);
  } else {
    lines.push(bold(`Leases (${leases.length}):`));
    lines.push(
      renderTable(
        ['KIND', 'HOLDER', 'GEN', 'EXPIRES', 'MAX UNTIL'],
        leases.map((l) => [
          l.kind,
          truncate(l.holder || '-', 24),
          String(l.generation),
          formatUntil(l.expiresAt, now),
          l.maxUntil ? formatUntil(l.maxUntil, now) : '-',
        ]),
        colorize
      )
    );
  }

  const instance = m.instance ?? m.instances?.find((i) => i.generation === m.generation);
  if (instance) {
    lines.push('');
    lines.push(bold('Instance:'));
    lines.push(
      `  ${shortId(instance.id)}  gen ${instance.generation}  ${instance.provider}  ${formatStatus(instance.state, colorize)}  ref=${truncate(instance.providerRef || '-', 32)}${instance.volumeRef ? `  volume=${truncate(instance.volumeRef, 32)}` : ''}${instance.startedAt ? `  started ${formatRelativeTime(instance.startedAt, now)}` : ''}${instance.error ? `  error: ${instance.error}` : ''}`
    );
  }

  const checkpoints = m.checkpoints ?? [];
  lines.push('');
  if (checkpoints.length === 0) {
    lines.push(`${bold('Checkpoints (0):')} ${dim('none yet')}`);
  } else {
    lines.push(bold(`Checkpoints (${checkpoints.length}):`));
    lines.push(formatCheckpointRows(checkpoints, colorize, now));
  }

  const metrics = m.latestMetrics;
  if (metrics) {
    lines.push('');
    lines.push(`${bold('Metrics')} ${dim(`(${formatRelativeTime(metrics.time, now)})`)}:`);
    lines.push(
      `  cpu ${formatPercent(metrics.cpuPercent / 100)}   mem ${formatBytes(metrics.memUsedBytes)} / ${formatBytes(metrics.memLimitBytes)}   disk ${formatBytes(metrics.diskUsedBytes)} / ${formatBytes(metrics.diskTotalBytes)}   procs ${metrics.processes}   oom kills ${metrics.oomKills}   net rx ${formatBytes(metrics.netRxBytes)} tx ${formatBytes(metrics.netTxBytes)}`
    );
  }

  if (m.threadIds && m.threadIds.length > 0) {
    lines.push('');
    lines.push(`${bold(`Threads (${m.threadIds.length}):`)} ${m.threadIds.map((t) => shortId(t)).join(', ')}`);
  }
  return lines.join('\n');
};

export const formatMachineSizesText = (
  config: MachinesConfig,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (config.sizes.length === 0) {
    return `${bold('Machine sizes (0):')}\n  (the server offers no sizes)`;
  }
  const rows = config.sizes.map((s) => [
    s.id,
    s.label,
    String(s.vcpu),
    `${s.memoryGb} GB`,
    `${s.diskGb} GB`,
    `${formatMicros(s.hourlyMicros)}/h`,
    String(s.machineMinutesPerMinute),
    s.minPlan,
    s.locked
      ? paint(`locked${s.lockedReason ? `: ${s.lockedReason}` : ''}`, 'warn', colorize)
      : 'available',
  ]);
  return [
    bold(`Machine sizes (${config.sizes.length}):`),
    renderTable(
      ['SIZE', 'LABEL', 'VCPU', 'MEMORY', 'DISK', 'PRICE', 'MACHINE-MIN/MIN', 'MIN PLAN', 'AVAILABILITY'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatMachinesConfigText = (
  config: MachinesConfig,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const p = config.policy;
  const lines = [
    `${bold('Cloud machines:')} ${config.enabled ? paint('enabled', 'good', colorize) : paint('disabled', 'muted', colorize)}   default provider: ${config.defaultProvider}`,
    '',
    bold(`Providers (${config.providers.length}):`),
    renderTable(
      ['PROVIDER', 'AVAILABLE', 'DEFAULT', 'LOCAL', 'SNAPSHOTS', 'MAX', 'NOTE'],
      config.providers.map((pr) => [
        pr.id,
        pr.available ? 'yes' : 'no',
        pr.isDefault ? 'yes' : '',
        pr.capabilities.local ? 'yes' : 'no',
        pr.capabilities.nativeSnapshot
          ? `native${pr.capabilities.snapshotTtl ? ` (${pr.capabilities.snapshotTtl})` : ''}`
          : 'portable',
        `${pr.capabilities.maxVcpu} vCPU / ${pr.capabilities.maxMemoryGb} GB`,
        truncate(pr.error ?? '', 40),
      ]),
      colorize
    ),
    '',
    bold('Lifecycle policy:'),
    `  idle sleep after:     ${formatDuration(p.idleSleepAfterSeconds * 1000)}`,
    `  wind-down billed:     ${formatDuration(p.windDownSeconds * 1000)}`,
    `  hibernate after:      ${formatDuration(p.hibernateAfterSeconds * 1000)} asleep`,
    `  reclaim after:        ${formatDuration(p.reclaimAfterSeconds * 1000)} asleep`,
    `  manual keep-awake:    ${formatDuration(p.manualKeepAwakeSeconds * 1000)}`,
    `  max run lease:        ${formatDuration(p.runLeaseMaxSeconds * 1000)}`,
    '',
    `${bold('Sizes:')} ${config.sizes.map((s) => (s.locked ? `${s.id} (locked)` : s.id)).join(', ') || '-'}   (details: ton machines sizes)`,
  ];
  return lines.join('\n');
};

export const formatMachineEventsText = (
  events: TelemetryEvent[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (events.length === 0) {
    return `${bold('Events (0):')}\n  (no events recorded)`;
  }
  return [
    bold(`Events (${events.length}):`),
    renderTable(
      ['TIME', 'SEVERITY', 'TYPE', 'SOURCE', 'DETAIL'],
      events.map((e) => [
        formatRelativeTime(e.time, now),
        formatSeverity(e.severity, colorize),
        e.type,
        e.source,
        summarizeEventData(e),
      ]),
      colorize
    ),
  ].join('\n');
};

// ── Wake/wait ────────────────────────────────────────────────────────────

const describeProgress = (m: MachineDetail): string => {
  const status = m.displayStatus || m.state;
  const state = m.state && m.state !== status ? ` (${m.state})` : '';
  const reason = m.stateReason ? `: ${m.stateReason}` : '';
  return `${status}${state}${reason}`;
};

/**
 * Poll a machine until it is ready (active/idle) or failed. A TTY gets one progress line
 * rewritten in place; `--ai` and pipes get a plain line per status change; `--json` prints
 * only the final payload. Returns the exit code.
 */
const waitForMachineReady = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  first: MachineDetail,
  options: MachinesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const json = isJsonMode(options);
  const live = !json && runtime.isTTY && !isAICommand(options, runtime);
  const timeoutSec =
    typeof options.waitTimeout === 'number' && options.waitTimeout > 0
      ? options.waitTimeout
      : DEFAULT_WAIT_TIMEOUT_SEC;
  const startMs = runtime.now().getTime();
  const deadline = startMs + timeoutSec * 1000;
  const label = `${first.name} (${shortId(first.id)})`;
  let lastLine = '';
  let machine = first;

  const report = (m: MachineDetail) => {
    if (json) return;
    const progress = describeProgress(m);
    if (live) {
      const elapsed = formatDuration(runtime.now().getTime() - startMs);
      runtime.stdout(`\r\x1b[2KWaking ${label}: ${progress}  ${elapsed}`);
      return;
    }
    if (progress !== lastLine) {
      writeLine(runtime, `${label}: ${progress}`);
      lastLine = progress;
    }
  };
  const endLive = () => {
    if (live) runtime.stdout('\r\x1b[2K');
  };

  while (true) {
    const status = machine.displayStatus || machine.state;
    if (!READY.has(status) && !WAKE_FAILED.has(status)) report(machine);
    if (READY.has(status)) {
      endLive();
      const took = formatDuration(runtime.now().getTime() - startMs);
      if (json) writeJson(runtime, machine);
      else writeLine(runtime, `Machine ${label} is ready (${status}) after ${took}.`);
      return 0;
    }
    if (WAKE_FAILED.has(status)) {
      endLive();
      if (json) writeJson(runtime, machine);
      else
        runtime.stderr(
          `Machine ${label} failed to wake: ${machine.error || machine.stateReason || status}. Inspect with \`ton machines events ${shortId(machine.id)}\`.\n`
        );
      return 1;
    }
    if (runtime.now().getTime() >= deadline) {
      endLive();
      if (json) writeJson(runtime, { timedOut: true, machine });
      else
        runtime.stderr(
          `Timed out after ${formatDuration(timeoutSec * 1000)} waiting for ${label} (still ${describeProgress(machine)}).\n`
        );
      return 1;
    }
    await runtime.sleep(WAIT_POLL_MS);
    machine = await client.getMachine(machine.id);
  }
};

// ── Command ──────────────────────────────────────────────────────────────

const requireArg = (value: string | undefined, usage: string): string => {
  if (!value || !value.trim()) throw new SilentError(`Usage: ${usage}`);
  return value;
};

/** Resolve a checkpoint id or unique prefix among the machine's checkpoints. */
const resolveCheckpointId = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  machineId: string,
  input: string
): Promise<string> => {
  const detail = await client.getMachine(machineId);
  const checkpoints = detail.checkpoints ?? [];
  if (checkpoints.length === 0) return input.trim();
  return matchByPrefix(
    checkpoints.map((c) => ({ id: c.id, label: `${c.kind} ${c.status} ${c.reason}` })),
    input,
    { noun: 'checkpoint', listCommand: `ton machines show ${shortId(machineId)}` }
  );
};

export const runMachinesCommand = async (
  args: string[],
  options: MachinesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0];
  // Only subcommands that address one machine blame a 404 on "machine <ref>".
  const addressesMachine = ![undefined, 'list', 'ls', 'create', 'new', 'sizes', 'config'].includes(subcommand);
  const hints = addressesMachine
    ? { feature: 'cloud machines', noun: 'machine', ref, listCommand: 'ton machines list' }
    : { feature: 'cloud machines' };

  return withApiHints(hints, async () => {
    switch (subcommand) {
      case undefined:
      case 'list':
      case 'ls': {
        const project = optString(options.project);
        const projectId = project ? await resolveProjectId(client, project) : undefined;
        const machines = await client.listMachines({ projectId });
        if (json) {
          writeJson(runtime, machines);
          return 0;
        }
        writeLine(runtime, formatMachineListText(machines, colorize, now));
        return 0;
      }

      case 'create':
      case 'new': {
        const project = optString(options.project);
        const provider = oneOf(optString(options.provider), PROVIDERS, '--provider');
        const created = await client.createMachine({
          name: optString(options.name) ?? optString(rest[0]),
          projectId: project ? await resolveProjectId(client, project) : undefined,
          size: optString(options.size),
          provider,
          start: options.start !== false,
        });
        if (json) {
          writeJson(runtime, created);
          return 0;
        }
        const next =
          options.start === false
            ? `Start it with \`ton machines wake ${shortId(created.id)}\`.`
            : `Provisioning in the background; follow with \`ton machines show ${shortId(created.id)}\` or \`ton machines wake ${shortId(created.id)} --wait\`.`;
        writeLine(
          runtime,
          `Created machine ${created.name} (${created.id})  size=${created.size}  provider=${created.provider}  status=${created.displayStatus || created.state}\n${next}`
        );
        return 0;
      }

      case 'show':
      case 'get': {
        const id = await resolveMachineId(
          client,
          requireArg(ref, 'ton machines show <id>')
        );
        const machine = await client.getMachine(id);
        if (json) {
          writeJson(runtime, machine);
          return 0;
        }
        writeLine(runtime, formatMachineDetailText(machine, colorize, now));
        return 0;
      }

      case 'wake':
      case 'start': {
        const id = await resolveMachineId(
          client,
          requireArg(ref, 'ton machines wake <id> [--wait]')
        );
        const machine = await client.wakeMachine(id);
        const current = machine?.id ? machine : await client.getMachine(id);
        if (options.wait === true) {
          return waitForMachineReady(client, current, options, runtime);
        }
        if (json) {
          writeJson(runtime, current);
          return 0;
        }
        const status = current.displayStatus || current.state;
        writeLine(
          runtime,
          READY.has(status)
            ? `Machine ${current.name} (${shortId(id)}) is already awake (${status}).`
            : `Waking machine ${current.name} (${shortId(id)}): ${describeProgress(current)}. Pass --wait to block until it is ready.`
        );
        return 0;
      }

      case 'sleep':
      case 'stop': {
        const id = await resolveMachineId(client, requireArg(ref, 'ton machines sleep <id>'));
        const machine = await client.sleepMachine(id);
        if (json) {
          writeJson(runtime, machine ?? { ok: true, machineId: id, action: 'sleep' });
          return 0;
        }
        writeLine(
          runtime,
          `Putting machine ${machine?.name ?? shortId(id)} to sleep${machine?.id ? ` (${describeProgress(machine)})` : ''}: it checkpoints, then stops. Wake it with \`ton machines wake ${shortId(id)}\`.`
        );
        return 0;
      }

      case 'keep-awake': {
        const id = await resolveMachineId(
          client,
          requireArg(ref, 'ton machines keep-awake <id> [--hours 1-4]')
        );
        const hours = optInt(options.hours, '--hours', 1, 4);
        const machine = await client.keepMachineAwake(id, hours);
        if (json) {
          writeJson(runtime, machine ?? { ok: true, machineId: id, hours });
          return 0;
        }
        const until =
          machine?.keepAwakeUntil ??
          machine?.activeLeases?.find((l) => l.kind === 'manual')?.expiresAt;
        writeLine(
          runtime,
          `Keeping machine ${machine?.name ?? shortId(id)} awake${until ? ` until ${until} (${formatUntil(until, now)})` : hours ? ` for ${hours}h` : ''}. Cancel with \`ton machines cancel-keep-awake ${shortId(id)}\`.`
        );
        return 0;
      }

      case 'cancel-keep-awake':
      case 'release': {
        const id = await resolveMachineId(
          client,
          requireArg(ref, 'ton machines cancel-keep-awake <id>')
        );
        const machine = await client.cancelKeepAwake(id);
        if (json) {
          writeJson(runtime, machine ?? { ok: true, machineId: id, action: 'cancel-keep-awake' });
          return 0;
        }
        writeLine(
          runtime,
          `Released the keep-awake lease on ${machine?.name ?? shortId(id)}; it sleeps after the idle timeout unless a run holds it.`
        );
        return 0;
      }

      case 'checkpoint': {
        const id = await resolveMachineId(client, requireArg(ref, 'ton machines checkpoint <id>'));
        const checkpoint = await client.checkpointMachine(id);
        if (json) {
          writeJson(runtime, checkpoint);
          return checkpoint.status === 'failed' ? 1 : 0;
        }
        writeLine(
          runtime,
          `Checkpoint ${checkpoint.id} (${checkpoint.kind}) ${checkpoint.status}: ${formatBytes(checkpoint.sizeBytes)}, ${checkpoint.fileCount} files${checkpoint.error ? `, error: ${checkpoint.error}` : ''}.`
        );
        return checkpoint.status === 'failed' ? 1 : 0;
      }

      case 'restore': {
        const usage = 'ton machines restore <id> <checkpointId>';
        const id = await resolveMachineId(client, requireArg(ref, usage));
        const checkpointId = await resolveCheckpointId(client, id, requireArg(rest[1], usage));
        const machine = await client.restoreMachine(id, checkpointId);
        if (json) {
          writeJson(runtime, machine ?? { ok: true, machineId: id, checkpointId });
          return 0;
        }
        writeLine(
          runtime,
          `Restoring machine ${machine?.name ?? shortId(id)} from checkpoint ${shortId(checkpointId)}${machine?.id ? ` (${describeProgress(machine)})` : ''}. Follow with \`ton machines wake ${shortId(id)} --wait\`.`
        );
        return 0;
      }

      case 'delete':
      case 'rm': {
        const id = await resolveMachineId(client, requireArg(ref, 'ton machines delete <id> [--yes]'));
        await confirmDestructive(
          runtime,
          options,
          `Delete machine ${shortId(id)}? Its disk, snapshots and checkpoints are removed.`,
          `delete machine ${shortId(id)}`
        );
        await client.deleteMachine(id);
        if (json) {
          writeJson(runtime, { ok: true, machineId: id, action: 'delete' });
          return 0;
        }
        writeLine(runtime, `Deleting machine ${shortId(id)}.`);
        return 0;
      }

      case 'events': {
        const id = await resolveMachineId(
          client,
          requireArg(ref, 'ton machines events <id> [--limit <n>]'),
          false
        );
        const limit = optInt(options.limit, '--limit', 1, 1000) ?? 50;
        const events = await client.listMachineEvents(id, limit);
        if (json) {
          writeJson(runtime, events);
          return 0;
        }
        writeLine(runtime, formatMachineEventsText(events, colorize, now));
        return 0;
      }

      case 'sizes': {
        const config = await client.getMachinesConfig();
        if (json) {
          writeJson(runtime, config.sizes);
          return 0;
        }
        writeLine(runtime, formatMachineSizesText(config, colorize));
        return 0;
      }

      case 'config': {
        const config = await client.getMachinesConfig();
        if (json) {
          writeJson(runtime, config);
          return 0;
        }
        writeLine(runtime, formatMachinesConfigText(config, colorize));
        return 0;
      }

      default:
        throw new SilentError(`Unknown machines subcommand "${subcommand}". Usage: ${USAGE}`);
    }
  });
};

export const registerMachinesCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('machines [...args]', 'Manage cloud machines: lifecycle, sizes, checkpoints')
    .alias('machine')
    .alias('m')
    .usage(USAGE)
    .option('--name <name>', 'Machine name (create)')
    .option('--project <id>', 'Project ID or name (list filter, create)')
    .option('--size <id>', 'Machine size (create; see `ton machines sizes`)')
    .option('--provider <id>', 'Provider: docker | cloudflare | aws (create)')
    .option('--no-start', 'Create without starting (create)')
    .option('--wait', 'Block until the machine is ready (wake)')
    .option('--wait-timeout <sec>', 'Max seconds to wait (wake --wait, default 600)')
    .option('--hours <n>', 'Keep-awake hours 1-4 (keep-awake, default 4)')
    .option('--limit <n>', 'Max events (events, default 50)')
    .option('-y, --yes', 'Skip delete confirmation (required with --ai)')
    .action((args: string[] | undefined, options: MachinesCommandOptions) =>
      runMachinesCommand(args ?? [], options, runtime)
    );
};
