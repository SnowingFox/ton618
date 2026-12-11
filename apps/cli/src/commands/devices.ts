import type { DevicePairing, PairedDevice } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { matchByPrefix, resolveDeviceNodeId } from '../cli/resolve';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import { paint } from '../ui/cloud';
import {
  formatRelativeTime,
  formatStatus,
  formatUntil,
  renderTable,
  truncate,
} from '../ui/format';

export type DevicesCommandOptions = GlobalCliOptions & {
  name?: string | number;
  shared?: boolean;
  yes?: boolean;
};

const USAGE = 'ton devices <list|pairings|approve|reject|revoke> [...args]';

export const formatDeviceListText = (
  devices: PairedDevice[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (devices.length === 0) {
    return `${bold('Devices (0):')}\n  (no paired devices; pair one with \`ton618-daemon pair --server <url>\`)`;
  }
  const rows = devices.map((d) => [
    d.nodeId,
    truncate(d.name, 24),
    formatStatus(d.revokedAt ? 'revoked' : d.online ? 'online' : 'offline', colorize),
    d.kind,
    d.access,
    `${d.os}/${d.arch}`,
    truncate(d.hostname || '-', 24),
    formatRelativeTime(d.lastSeenAt, now),
  ]);
  return [
    bold(`Devices (${devices.length}):`),
    renderTable(
      ['NODE', 'NAME', 'STATUS', 'KIND', 'ACCESS', 'PLATFORM', 'HOST', 'SEEN'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatPairingListText = (
  pairings: DevicePairing[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (pairings.length === 0) {
    return `${bold('Pending pairings (0):')}\n  (none; a device starts one with \`ton618-daemon pair --server <url>\`)`;
  }
  const rows = pairings.map((p) => [
    paint(p.code, 'good', colorize),
    p.id,
    truncate(p.requestedName || '-', 24),
    truncate(p.hostname, 24),
    `${p.os}/${p.arch}`,
    p.kind,
    formatStatus(p.status, colorize),
    formatUntil(p.expiresAt, now),
  ]);
  return [
    bold(`Pending pairings (${pairings.length}):`),
    renderTable(
      ['CODE', 'ID', 'NAME', 'HOST', 'PLATFORM', 'KIND', 'STATUS', 'EXPIRES'],
      rows,
      colorize
    ),
    'Approve with `ton devices approve <code> [--name <name>] [--shared]`.',
  ].join('\n');
};

/** Normalise a pairing code the way a user might type it (`ab12-cd34` vs `AB12CD34`). */
const normalizeCode = (code: string): string => code.replace(/[\s-]/g, '').toUpperCase();

/** Resolve a pairing by its short code (as shown on the device) or by id / id prefix. */
const resolvePairing = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  input: string
): Promise<DevicePairing> => {
  const pairings = await client.listDevicePairings();
  const wanted = normalizeCode(input);
  const byCode = pairings.filter((p) => normalizeCode(p.code) === wanted);
  if (byCode.length === 1) return byCode[0]!;
  const id = matchByPrefix(
    pairings.map((p) => ({ id: p.id, label: `${p.code} ${p.hostname}` })),
    input,
    { noun: 'pending pairing', listCommand: 'ton devices pairings' }
  );
  return pairings.find((p) => p.id === id)!;
};

export const runDevicesCommand = async (
  args: string[],
  options: DevicesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0] === undefined ? undefined : String(rest[0]);

  return withApiHints(
    { feature: 'device pairing', noun: 'device', ref, listCommand: 'ton devices list' },
    async () => {
      switch (subcommand) {
        case undefined:
        case 'list':
        case 'ls': {
          const devices = await client.listDevices();
          if (json) {
            writeJson(runtime, devices);
            return 0;
          }
          writeLine(runtime, formatDeviceListText(devices, colorize, now));
          return 0;
        }

        case 'pairings':
        case 'pending': {
          const pairings = await client.listDevicePairings();
          if (json) {
            writeJson(runtime, pairings);
            return 0;
          }
          writeLine(runtime, formatPairingListText(pairings, colorize, now));
          return 0;
        }

        case 'approve': {
          if (!ref) {
            throw new SilentError(
              'Usage: ton devices approve <code|pairingId> [--name <name>] [--shared]'
            );
          }
          const pairing = await resolvePairing(client, ref);
          const name = optString(options.name) ?? (pairing.requestedName || pairing.hostname);
          const approved = await client.approvePairing(pairing.id, {
            name,
            access: options.shared === true ? 'shared' : 'personal',
          });
          if (json) {
            writeJson(runtime, approved ?? { ok: true, pairingId: pairing.id, action: 'approve' });
            return 0;
          }
          const nodeId = approved?.device?.nodeId;
          writeLine(
            runtime,
            `Approved ${pairing.hostname} (code ${pairing.code}) as "${name}"${nodeId ? ` node ${nodeId}` : ''}, ${options.shared === true ? 'shared with the workspace' : 'personal'}. The device finishes pairing on its next poll.`
          );
          return 0;
        }

        case 'reject':
        case 'deny': {
          if (!ref) throw new SilentError('Usage: ton devices reject <code|pairingId>');
          const pairing = await resolvePairing(client, ref);
          await client.rejectPairing(pairing.id);
          if (json) {
            writeJson(runtime, { ok: true, pairingId: pairing.id, action: 'reject' });
            return 0;
          }
          writeLine(runtime, `Rejected pairing ${pairing.code} from ${pairing.hostname}.`);
          return 0;
        }

        case 'revoke':
        case 'rm': {
          if (!ref) throw new SilentError('Usage: ton devices revoke <nodeId> [--yes]');
          const nodeId = await resolveDeviceNodeId(client, ref);
          await confirmDestructive(
            runtime,
            options,
            `Revoke device ${nodeId}? It is disconnected and must pair again.`,
            `revoke device ${nodeId}`
          );
          await client.revokeDevice(nodeId);
          if (json) {
            writeJson(runtime, { ok: true, nodeId, action: 'revoke' });
            return 0;
          }
          writeLine(runtime, `Revoked device ${nodeId}; it was disconnected and must pair again.`);
          return 0;
        }

        default:
          throw new SilentError(`Unknown devices subcommand "${subcommand}". Usage: ${USAGE}`);
      }
    }
  );
};

export const registerDevicesCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('devices [...args]', 'Paired devices and pool nodes: list, approve pairings, revoke')
    .alias('device')
    .usage(USAGE)
    .option('--name <name>', 'Device name (approve; default: the requested name)')
    .option('--shared', 'Share the device with the workspace (approve; default personal)')
    .option('-y, --yes', 'Skip revoke confirmation (required with --ai)')
    .action((args: string[] | undefined, options: DevicesCommandOptions) =>
      runDevicesCommand((args ?? []).map(String), options, runtime)
    );
};
