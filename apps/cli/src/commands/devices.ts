import type { DevicePairing, MachineDetail, PairedDevice } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { isMissingEndpointError, withApiHints } from '../cli/api-errors';
import { optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { isFullId, matchByPrefix, resolveDeviceNodeId } from '../cli/resolve';
import { SilentError } from '../errors';
import type { TonCommandRuntime } from '../runtime';
import { paint } from '../ui/cloud';
import {
  formatRelativeTime,
  formatStatus,
  formatUntil,
  renderTable,
  truncate,
} from '../ui/format';
import {
  formatMachineDetailText,
  formatMachineListText,
  MACHINES_USAGE,
  runMachinesCommand,
  type MachinesCommandOptions,
} from './machines';

export type DevicesCommandOptions = MachinesCommandOptions & {
  shared?: boolean;
  /** setup-key: print the command for a host of cloud machines (`--pool`, admins). */
  pool?: boolean;
  /** list: only cloud machines (`--machines`) or only paired devices (`--paired`). */
  machines?: boolean;
  paired?: boolean;
};

const USAGE =
  'ton devices <list|show|wake|sleep|keep-awake|cancel-keep-awake|create|checkpoint|restore|delete|events|sizes|config|setup-key|pairings|approve|reject|revoke|rm> [...args]';

/** Subcommands that are cloud machine lifecycle operations (handled by the machines runner). */
const MACHINE_SUBCOMMANDS = new Set([
  'create',
  'new',
  'wake',
  'start',
  'sleep',
  'stop',
  'keep-awake',
  'cancel-keep-awake',
  'release',
  'checkpoint',
  'restore',
  'delete',
  'events',
  'sizes',
  'config',
]);

export const formatDeviceListText = (
  devices: PairedDevice[],
  colorize: boolean,
  now: Date,
  heading = 'Devices'
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (devices.length === 0) {
    return `${bold(`${heading} (0):`)}\n  (no paired devices; pair one with \`ton618-daemon pair --server <url>\`)`;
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
    bold(`${heading} (${devices.length}):`),
    renderTable(
      ['NODE', 'NAME', 'STATUS', 'KIND', 'ACCESS', 'PLATFORM', 'HOST', 'SEEN'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatDeviceDetailText = (d: PairedDevice, colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const status = d.revokedAt ? 'revoked' : d.online ? 'online' : 'offline';
  return [
    `${bold(`Device ${d.name}`)} (paired ${d.kind === 'pool' ? 'pool node' : 'device'}, always on)`,
    `  node:      ${d.nodeId}`,
    `  status:    ${formatStatus(status, colorize)}   last seen ${formatRelativeTime(d.lastSeenAt, now)}`,
    `  platform:  ${d.os}/${d.arch}   host: ${d.hostname || '-'}`,
    `  access:    ${d.access === 'shared' ? 'shared with the workspace' : 'personal'}`,
    `  paired:    ${formatRelativeTime(d.createdAt, now)}${d.revokedAt ? `   revoked ${formatRelativeTime(d.revokedAt, now)}` : ''}`,
    `  Paired devices have no sleep, wake or keep-awake; revoke with \`ton devices revoke ${d.nodeId}\`.`,
  ].join('\n');
};

/**
 * `ton devices list`: cloud machines and paired devices in one view (as on the web Devices
 * page). A side the server does not offer (404) or the caller may not read (401/403) is left
 * out instead of failing the command.
 */
export const formatDevicesOverviewText = (
  machines: MachineDetail[] | undefined,
  devices: PairedDevice[] | undefined,
  colorize: boolean,
  now: Date
): string => {
  const parts: string[] = [];
  if (machines) parts.push(formatMachineListText(machines, colorize, now, 'Cloud machines'));
  if (devices) parts.push(formatDeviceListText(devices, colorize, now, 'Paired devices'));
  return parts.join('\n\n');
};

/** The public one-line installer for `ton618-daemon` (apps/site/public/install.sh). */
export const INSTALL_COMMAND = 'curl -fsSL https://ton618.ai-skills.sh/install.sh | sh';

export const formatPairCommand = (serverUrl: string, key: string, pool = false): string =>
  `ton618-daemon pair --server ${serverUrl.replace(/\/+$/, '')} --key ${key.trim()}${pool ? ' --pool' : ''}`;

export const formatSetupKeyText = (
  command: string,
  expiresAt: string,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  return [
    bold('On the computer you are adding:'),
    `  ${INSTALL_COMMAND}`,
    `  ${command}`,
    `Single use, expires ${formatUntil(expiresAt, now)}. It connects with no approval code.`,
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

/** `ABCD-2345`: the server's pairing code alphabet (no I/L/O, no 0/1; dash and case optional). */
const PAIR_CODE = /^[A-HJKMNP-Z]{4}[2-9]{4}$/;

/** Resolve a pairing by its short code (as shown on the device) or by id / id prefix. */
const resolvePairing = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  input: string
): Promise<DevicePairing> => {
  const pairings = await client.listDevicePairings();
  const wanted = normalizeCode(input);
  const byCode = pairings.filter((p) => normalizeCode(p.code) === wanted);
  if (byCode.length === 1) return byCode[0]!;
  // A multi-tenant server never lists pairings started without a setup key (TON-121): the
  // code on the device is the proof. Send the code itself; the server resolves it.
  if (PAIR_CODE.test(wanted)) {
    const code = `${wanted.slice(0, 4)}-${wanted.slice(4)}`;
    return {
      id: code,
      code,
      hostname: '',
      os: '',
      arch: '',
      requestedName: '',
      kind: 'device',
      status: 'pending',
      expiresAt: '',
      createdAt: '',
    };
  }
  const id = matchByPrefix(
    pairings.map((p) => ({ id: p.id, label: `${p.code} ${p.hostname}` })),
    input,
    { noun: 'pending pairing', listCommand: 'ton devices pairings' }
  );
  return pairings.find((p) => p.id === id)!;
};

type Optional<T> = { value?: T[]; error?: unknown };

/**
 * Read a list; a server without that API (404) or a caller who may not read it (401/403) gets
 * `value: undefined` and the error, other failures throw.
 */
const optionalList = async <T>(load: () => Promise<T[]>): Promise<Optional<T>> => {
  try {
    return { value: await load() };
  } catch (error) {
    const status = (error as { status?: number }).status;
    if (isMissingEndpointError(error) || status === 404 || status === 401 || status === 403) {
      return { error };
    }
    throw error;
  }
};

type ResolvedDevice =
  | { kind: 'machine'; id: string }
  | { kind: 'paired'; device: PairedDevice };

/**
 * Resolve `ton devices show <ref>` against cloud machines (id, prefix, name) and paired devices
 * (node id, prefix, name, hostname): exact id, then a unique exact name, then a unique id prefix.
 * A ref that fits several devices is an error listing them.
 */
const resolveAnyDevice = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  input: string
): Promise<ResolvedDevice> => {
  const ref = input.trim();
  if (isFullId(ref)) return { kind: 'machine', id: ref };
  const [machineList, deviceList] = await Promise.all([
    optionalList(() => client.listMachines()),
    optionalList(() => client.listDevices()),
  ]);
  const machines = machineList.value;
  const devices = deviceList.value;
  type Candidate = { id: string; names: string[]; label: string; found: ResolvedDevice };
  const candidates: Candidate[] = [
    ...(machines ?? []).map((m) => ({
      id: m.id,
      names: [m.name],
      label: `cloud machine ${m.name}`,
      found: { kind: 'machine', id: m.id } as ResolvedDevice,
    })),
    ...(devices ?? []).map((d) => ({
      id: d.nodeId,
      names: [d.name, d.hostname],
      label: `paired device ${d.name}`,
      found: { kind: 'paired', device: d } as ResolvedDevice,
    })),
  ];
  const lower = ref.toLowerCase();
  const tiers = [
    candidates.filter((c) => c.id.toLowerCase() === lower),
    candidates.filter((c) => c.names.some((n) => n?.trim().toLowerCase() === lower)),
    candidates.filter((c) => c.id.toLowerCase().startsWith(lower)),
  ];
  for (const tier of tiers) {
    if (tier.length === 1) return tier[0]!.found;
    if (tier.length > 1) {
      const sample = tier.slice(0, 5).map((c) => `${c.id} (${c.label})`).join(', ');
      throw new SilentError(`Ambiguous device "${ref}" matches ${tier.length}: ${sample}. Use a longer id.`);
    }
  }
  throw new SilentError(`No device matches "${ref}". Run \`ton devices list\` to see valid ids.`);
};

export const runDevicesCommand = async (
  args: string[],
  options: DevicesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  if (subcommand !== undefined && MACHINE_SUBCOMMANDS.has(subcommand)) {
    return runMachinesCommand(args, options, runtime);
  }
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0] === undefined ? undefined : String(rest[0]);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      if (options.machines === true && options.paired === true) {
        throw new SilentError('Pass at most one of --machines and --paired.');
      }
      // Paired devices belong to no project: --project lists that project's cloud machines.
      if (options.machines === true || (optString(options.project) && options.paired !== true)) {
        return runMachinesCommand(['list'], options, runtime);
      }
      return withApiHints({ feature: 'device pairing' }, async () => {
        const [machineList, deviceList] = await Promise.all([
          options.paired === true
            ? Promise.resolve<Optional<MachineDetail>>({})
            : optionalList(() => client.listMachines()),
          optionalList(() => client.listDevices()),
        ]);
        const machines = machineList.value;
        const devices = deviceList.value;
        // Neither side readable: report why (the paired-devices API is on every server).
        if (devices === undefined && machines === undefined) throw deviceList.error;
        if (options.paired === true && devices === undefined) throw deviceList.error;
        if (json) {
          writeJson(
            runtime,
            options.paired === true ? (devices ?? []) : { machines: machines ?? [], devices: devices ?? [] }
          );
          return 0;
        }
        writeLine(runtime, formatDevicesOverviewText(machines, devices, colorize, now));
        return 0;
      });
    }

    case 'show':
    case 'get': {
      if (!ref?.trim()) throw new SilentError('Usage: ton devices show <id|name>');
      return withApiHints(
        { feature: 'devices', noun: 'device', ref, listCommand: 'ton devices list' },
        async () => {
          const found = await resolveAnyDevice(client, ref);
          if (found.kind === 'machine') {
            const machine = await client.getMachine(found.id);
            if (json) writeJson(runtime, machine);
            else writeLine(runtime, formatMachineDetailText(machine, colorize, now));
            return 0;
          }
          if (json) writeJson(runtime, found.device);
          else writeLine(runtime, formatDeviceDetailText(found.device, colorize, now));
          return 0;
        }
      );
    }
  }

  if (subcommand === 'rm') {
    // `rm` removes whatever the ref names: a cloud machine is deleted, a paired device revoked.
    if (!ref?.trim()) throw new SilentError('Usage: ton devices rm <id|name> [--yes]');
    const found = await withApiHints(
      { feature: 'devices', noun: 'device', ref, listCommand: 'ton devices list' },
      () => resolveAnyDevice(client, ref)
    );
    return found.kind === 'machine'
      ? runMachinesCommand(['delete', found.id], options, runtime)
      : runDevicesCommand(['revoke', found.device.nodeId], options, runtime);
  }

  return withApiHints(
    { feature: 'device pairing', noun: 'device', ref, listCommand: 'ton devices list' },
    async () => {
      switch (subcommand) {
        case 'setup-key':
        case 'pair-command': {
          // Headless computers (TON-146): the web dialog leads with the desktop app, so the
          // terminal path mints its single-use key here.
          const key = await client.createDeviceSetupKey(options.shared === true || options.pool === true ? 'shared' : 'personal');
          const command = formatPairCommand(key.serverUrl, key.key, options.pool === true);
          if (json) {
            writeJson(runtime, { ...key, command, installCommand: INSTALL_COMMAND });
            return 0;
          }
          writeLine(runtime, formatSetupKeyText(command, key.expiresAt, colorize, now));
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
          const name = optString(options.name) ?? (pairing.requestedName || pairing.hostname || '');
          const approved = await client.approvePairing(pairing.id, {
            name,
            access: options.shared === true ? 'shared' : 'personal',
          });
          if (json) {
            writeJson(runtime, approved ?? { ok: true, pairingId: pairing.id, action: 'approve' });
            return 0;
          }
          const nodeId = approved?.device?.nodeId;
          const host = pairing.hostname || approved?.device?.hostname || 'the device';
          const shownName = name || approved?.device?.name || host;
          writeLine(
            runtime,
            `Approved ${host} (code ${pairing.code}) as "${shownName}"${nodeId ? ` node ${nodeId}` : ''}, ${options.shared === true ? 'shared with the workspace' : 'personal'}. The device finishes pairing on its next poll.`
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

        case 'revoke': {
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

/** Flags shared by `ton devices` and its `ton machines` alias. */
const deviceOptions = (command: ReturnType<CAC['command']>) =>
  command
    .option('--machines', 'Only cloud machines (list)')
    .option('--paired', 'Only paired devices (list)')
    .option('--name <name>', 'Machine name (create) or device name (approve)')
    .option('--project <id>', 'Project ID or name (list: cloud machines of a project; create)')
    .option('--size <id>', 'Machine size (create; see `ton devices sizes`)')
    .option('--provider <id>', 'Provider: docker | cloudflare | aws (create)')
    .option('--no-start', 'Create without starting (create)')
    .option('--wait', 'Block until the machine is ready (wake)')
    .option('--wait-timeout <sec>', 'Max seconds to wait (wake --wait, default 600)')
    .option('--hours <n>', 'Keep-awake hours 1-4 (keep-awake, default 4)')
    .option('--limit <n>', 'Max events (events, default 50)')
    .option('--shared', 'Share the device with the workspace (approve, setup-key; default personal)')
    .option('--pool', 'Command for a host of cloud machines (setup-key; admins, always shared)')
    .option('-y, --yes', 'Skip delete/revoke confirmation (required with --ai)');

/**
 * `ton devices` (alias `device`) is the primary noun for everything on the web Devices page:
 * cloud machines (lifecycle) and paired devices (pairing). `ton machines` (aliases `machine`,
 * `m`) stays as an alias for scripts and old prompts; with no subcommand or `list` it keeps
 * listing cloud machines only. Server routes (/api/machines, /api/devices) are unchanged.
 */
export const registerDevicesCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  deviceOptions(
    cli
      .command(
        'devices [...args]',
        'Devices: cloud machines (wake, sleep, keep awake, checkpoints) and paired devices (pairing)'
      )
      .alias('device')
      .usage(USAGE)
  ).action((args: string[] | undefined, options: DevicesCommandOptions) =>
    runDevicesCommand((args ?? []).map(String), options, runtime)
  );

  deviceOptions(
    cli
      .command('machines [...args]', 'Alias of `ton devices` (cloud machines list by default)')
      .alias('machine')
      .alias('m')
      .usage(MACHINES_USAGE.replace('ton devices', 'ton machines'))
  ).action((args: string[] | undefined, options: DevicesCommandOptions) => {
    const list = (args ?? []).map(String);
    const [sub] = list;
    // The old noun listed and showed cloud machines only; keep that for scripts.
    if (sub === undefined || sub === 'list' || sub === 'ls') {
      return runDevicesCommand(['list'], { ...options, machines: options.paired !== true }, runtime);
    }
    if (sub === 'show' || sub === 'get' || sub === 'rm') return runMachinesCommand(list, options, runtime);
    return runDevicesCommand(list, options, runtime);
  });
};

