import type { GatewayRelayStatus, NodeInfo } from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import type { GlobalCliOptions, GalaxiaCommandRuntime } from '../runtime';
import { formatRelativeTime, formatStatus, renderTable } from '../ui/format';

export const formatNodesListText = (
  nodes: NodeInfo[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (nodes.length === 0) {
    return `${bold('Nodes (0):')}\n  (no nodes connected)`;
  }

  const rows = nodes.map((n) => [
    n.id,
    n.name,
    formatStatus(n.status, colorize),
    n.embedded ? 'embedded' : 'daemon',
    `${n.os}/${n.arch}`,
    n.hostname || '-',
    formatRelativeTime(n.lastSeenAt, now),
  ]);

  return [
    bold(`Nodes (${nodes.length}):`),
    renderTable(
      ['ID', 'NAME', 'STATUS', 'MODE', 'PLATFORM', 'HOST', 'SEEN'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatGatewayStatusText = (
  gw: GatewayRelayStatus,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  return [
    `${bold('Gateway Relay')}`,
    `  mode:       ${gw.mode}`,
    `  daemon:     ${formatStatus(gw.daemonOnline ? 'online' : 'offline', colorize)}${gw.activeNodeName ? ` (${gw.activeNodeName} / ${gw.activeNodeId})` : ''}`,
    `  magpie:     ${formatStatus(gw.magpieReachable ? 'online' : 'offline', colorize)}${gw.magpieUrl ? ` (${gw.magpieUrl})` : ''}`,
    `  relayBase:  ${gw.relayBaseUrl || '-'}`,
    `  official:   ${gw.officialAvailable ? 'available' : 'unavailable'}`,
  ].join('\n');
};

export const registerNodesCommands = (cli: CAC, runtime: GalaxiaCommandRuntime) => {
  cli
    .command('nodes', 'List connected host and daemon nodes')
    .alias('node')
    .action(async (options: GlobalCliOptions) => {
      const client = runtime.createClient(options);
      const nodes = await client.listNodes();
      if (isJsonMode(options)) {
        writeJson(runtime, nodes);
        return 0;
      }
      writeLine(
        runtime,
        formatNodesListText(
          nodes,
          shouldColorize(options, runtime),
          runtime.now()
        )
      );
      return 0;
    });

  cli
    .command('gateway', 'Check daemon-relayed Magpie gateway status')
    .alias('gw')
    .action(async (options: GlobalCliOptions) => {
      const client = runtime.createClient(options);
      const gw = await client.getGatewayStatus();
      if (isJsonMode(options)) {
        writeJson(runtime, gw);
        return 0;
      }
      writeLine(
        runtime,
        formatGatewayStatusText(gw, shouldColorize(options, runtime))
      );
      return 0;
    });
};
