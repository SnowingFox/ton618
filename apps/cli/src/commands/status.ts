import { GalaxiaApiError, type HealthResponse } from '@galaxia/core/api';
import type {
  BackgroundJob,
  FleetSummary,
  GatewayRelayStatus,
  MachineDetail,
  NodeInfo,
} from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import type { GlobalCliOptions, GalaxiaCommandRuntime } from '../runtime';
import { countMachinesByStatus, formatMachineStatusCounts } from '../ui/cloud';
import { formatStatus, shortId } from '../ui/format';

export type StatusSnapshot = {
  apiUrl: string;
  health: HealthResponse;
  gateway: GatewayRelayStatus;
  nodes: NodeInfo[];
  fleet: FleetSummary;
  jobs: BackgroundJob[];
  /** Cloud machines; omitted when the server has no machines API (older builds answer 404). */
  machines?: MachineDetail[];
};

export const formatHealthText = (
  apiUrl: string,
  health: HealthResponse,
  colorize: boolean
): string => {
  const badge = formatStatus(health.status || (health.ok ? 'ok' : 'error'), colorize);
  const ver = health.version ? ` v${health.version}` : '';
  const time = health.time ? ` (${health.time})` : '';
  return `galaxia-server ${badge}${ver} @ ${apiUrl}${time}`;
};

export const formatStatusText = (
  snapshot: StatusSnapshot,
  colorize: boolean
): string => {
  const lines: string[] = [];
  const label = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);

  lines.push(formatHealthText(snapshot.apiUrl, snapshot.health, colorize));

  // Gateway & daemon
  const gw = snapshot.gateway;
  const daemonState = gw.daemonOnline ? formatStatus('online', colorize) : formatStatus('offline', colorize);
  const magpieState = gw.magpieReachable
    ? formatStatus('online', colorize)
    : dim('unreachable');
  lines.push(
    `${label('Gateway:')}  mode=${gw.mode}  daemon=${daemonState}${gw.activeNodeName ? ` (${gw.activeNodeName})` : ''}  magpie=${magpieState}`
  );

  // Nodes
  const onlineNodes = snapshot.nodes.filter((n) => n.status === 'online').length;
  lines.push(
    `${label('Nodes:')}    ${onlineNodes}/${snapshot.nodes.length} online` +
      (snapshot.nodes.length > 0
        ? `  [${snapshot.nodes.map((n) => `${n.name}:${n.status}`).join(', ')}]`
        : '')
  );

  // Cloud machines (absent on servers without the machines API)
  if (snapshot.machines) {
    const counts = formatMachineStatusCounts(countMachinesByStatus(snapshot.machines), colorize);
    lines.push(
      `${label('Machines:')} ${snapshot.machines.length} total${counts ? ` | ${counts}` : ''}`
    );
  }

  // Fleet summary
  const f = snapshot.fleet;
  const staleThreads = f.threads.filter(
    (t) => t.status === 'running' && t.liveActive === false
  );
  lines.push(
    `${label('Fleet:')}    ${f.totalThreads} threads | ${f.workingCount} working | ${f.waitingCount} waiting | ${f.needsAttentionCount} needs-attention | ${f.idleCount} idle | ${f.activeTasks.length} active tasks | ${f.captains.length} bots`
  );

  if (staleThreads.length > 0) {
    const ids = staleThreads
      .map((t) => `${shortId(t.threadId)} "${t.title || 'untitled'}"`)
      .join(', ');
    lines.push(
      `${colorize ? pc.yellow('Warning:') : 'Warning:'}  ${staleThreads.length} thread(s) marked running with no live turn in coordinator: ${ids}`
    );
  }

  // Threads needing attention
  const attention = f.threads.filter((t) => t.needsAttention);
  if (attention.length > 0) {
    lines.push(label('Needs attention:'));
    for (const t of attention.slice(0, 8)) {
      lines.push(
        `  - ${shortId(t.threadId)}  ${formatStatus(t.status, colorize)}  ${t.title || 'untitled'}`
      );
    }
  }

  // Running background jobs
  const runningJobs = snapshot.jobs.filter((j) => j.status === 'running');
  if (runningJobs.length > 0) {
    lines.push(`${label('Running jobs:')} ${runningJobs.length}`);
    for (const job of runningJobs) {
      lines.push(
        `  - ${shortId(job.id)}  [${job.kind}] ${job.title} (${job.progress}% ${job.stage})`
      );
    }
  } else {
    lines.push(`${label('Jobs:')}     0 running (${snapshot.jobs.length} total)`);
  }

  return lines.join('\n');
};

/**
 * Machines for the status overview. Servers without the machines API (404) or where the
 * caller may not list machines (401/403) leave the line out instead of failing `galaxia status`.
 */
const listMachinesIfAvailable = async (
  client: ReturnType<GalaxiaCommandRuntime['createClient']>
): Promise<MachineDetail[] | undefined> => {
  try {
    return await client.listMachines();
  } catch (error) {
    if (error instanceof GalaxiaApiError && [401, 403, 404, 501].includes(error.status)) {
      return undefined;
    }
    throw error;
  }
};

export const runHealthCommand = async (
  options: GlobalCliOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);
  const apiUrl = runtime.resolveApiUrl(options);
  const health = await client.health();

  if (isJsonMode(options)) {
    writeJson(runtime, { apiUrl, ...health });
    return health.ok ? 0 : 1;
  }

  writeLine(
    runtime,
    formatHealthText(apiUrl, health, shouldColorize(options, runtime))
  );
  return health.ok ? 0 : 1;
};

export const runStatusCommand = async (
  options: GlobalCliOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);
  const apiUrl = runtime.resolveApiUrl(options);

  const [health, gateway, nodes, fleet, jobs, machines] = await Promise.all([
    client.health(),
    client.getGatewayStatus(),
    client.listNodes(),
    client.getFleetSummary(),
    client.listJobs(),
    listMachinesIfAvailable(client),
  ]);

  const snapshot: StatusSnapshot = {
    apiUrl,
    health,
    gateway,
    nodes,
    fleet,
    jobs,
    ...(machines ? { machines } : {}),
  };

  if (isJsonMode(options)) {
    writeJson(runtime, snapshot);
    return health.ok ? 0 : 1;
  }

  writeLine(
    runtime,
    formatStatusText(snapshot, shouldColorize(options, runtime))
  );
  return health.ok ? 0 : 1;
};

export const registerStatusCommands = (
  cli: CAC,
  runtime: GalaxiaCommandRuntime
) => {
  cli
    .command('health', 'Check galaxia-server liveness and version')
    .action((options: GlobalCliOptions) => runHealthCommand(options, runtime));

  cli
    .command(
      'status',
      'Show workspace overview (health, gateway, nodes, machines, fleet, jobs)'
    )
    .action((options: GlobalCliOptions) => runStatusCommand(options, runtime));
};
