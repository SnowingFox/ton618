import type { DevicePairing, MachineDetail, PairedDevice } from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { isMissingEndpointError, withApiHints } from '../cli/api-errors';
import { optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { isFullId, matchByPrefix, resolveDeviceNodeId } from '../cli/resolve';
import { SilentError } from '../errors';
import type { GalaxiaCommandRuntime } from '../runtime';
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
  /** add-ssh: host name or IP. */
  host?: string;
  /** add-ssh: SSH port (default 22). */
  port?: string | number;
  /** add-ssh: login name. */
  user?: string;
  /** add-ssh, ssh-key: private key file. */
  key?: string;
  /** add-ssh, ssh-key: passphrase of an encrypted key (used once; the stored key has none). */
  passphrase?: string;
  /** add-ssh: default folder on the host. */
  cwd?: string;
  /** setup-key `--pool`: retired with the docker machine provider (TON-207); refused. */
  pool?: boolean;
  /** list: only cloud machines (`--machines`) or only paired devices (`--paired`). */
  machines?: boolean;
  paired?: boolean;
};

const USAGE =
  'galaxia devices <list|show|wake|sleep|keep-awake|cancel-keep-awake|create|checkpoint|restore|delete|events|sizes|config|setup-key|add-ssh|ssh-key|pairings|approve|reject|revoke|rm> [...args]';

const ADD_SSH_USAGE =
  'galaxia devices add-ssh --host <host> --user <user> --key <private-key-file> [--port 22] [--name <name>] [--shared] [--yes]';
const SSH_KEY_USAGE = 'galaxia devices ssh-key <device> --key <private-key-file> [--yes]';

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

/**
 * A device's status in the Devices page's words (TON-146 / TON-160): Online, Offline, and for an
 * SSH host "Needs a key", "Key not accepted" or "Host key changed".
 */
export const deviceStatusWord = (d: PairedDevice): string => {
  if (d.revokedAt) return 'Revoked';
  if (d.kind === 'ssh') {
    if (!d.ssh || d.ssh.needsKey) return 'Needs a key';
    if (d.online) return 'Online';
    const err = d.ssh.error?.trim();
    if (err === 'Key not accepted' || err === 'Host key changed') return err;
    return 'Offline';
  }
  return d.online ? 'Online' : 'Offline';
};

/** `user@host[:port]` for an SSH host, `os/arch` for a computer. */
export const deviceWhere = (d: PairedDevice): string => {
  if (d.kind === 'ssh') {
    const ssh = d.ssh;
    if (!ssh) return d.hostname || '-';
    return `${ssh.user ? `${ssh.user}@` : ''}${ssh.host}${ssh.port && ssh.port !== 22 ? `:${ssh.port}` : ''}`;
  }
  return `${d.os}/${d.arch}`;
};

/** The page's word, coloured like formatStatus colours the matching state. */
const paintStatusWord = (word: string, colorize: boolean): string => {
  if (!colorize) return word;
  if (word === 'Online') return pc.green(word);
  if (word === 'Offline' || word === 'Revoked') return pc.dim(word);
  return pc.yellow(word);
};

export const formatDeviceListText = (
  devices: PairedDevice[],
  colorize: boolean,
  now: Date,
  heading = 'Devices'
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (devices.length === 0) {
    return `${bold(`${heading} (0):`)}\n  (none yet; add one from Add a device, or \`galaxia devices add-ssh\` for an SSH host)`;
  }
  const rows = devices.map((d) => {
    return [
      d.nodeId,
      truncate(d.name, 24),
      paintStatusWord(deviceStatusWord(d), colorize),
      d.kind,
      d.access,
      d.kind === 'ssh' ? 'SSH' : `${d.os}/${d.arch}`,
      truncate(d.kind === 'ssh' ? deviceWhere(d) : d.hostname || '-', 32),
      formatRelativeTime(d.lastSeenAt, now),
    ];
  });
  return [
    bold(`${heading} (${devices.length}):`),
    renderTable(['NODE', 'NAME', 'STATUS', 'KIND', 'ACCESS', 'PLATFORM', 'HOST', 'SEEN'], rows, colorize),
  ].join('\n');
};

export const formatDeviceDetailText = (d: PairedDevice, colorize: boolean, now: Date): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (d.kind === 'ssh') {
    const word = deviceStatusWord(d);
    return [
      `${bold(`SSH host ${d.name}`)}`,
      `  node:      ${d.nodeId}`,
      `  status:    ${word}`,
      `  address:   ${deviceWhere(d)}`,
      `  host key:  ${d.ssh?.hostKeyFingerprint || '-'}`,
      `  key:       ${d.ssh?.keyFingerprint || (d.ssh?.needsKey ? 'none' : '-')}`,
      `  access:    ${d.access === 'shared' ? 'shared with the workspace' : 'personal'}`,
      word === 'Needs a key' || word === 'Key not accepted' || word === 'Host key changed'
        ? `  Add a key with \`galaxia devices ssh-key ${d.nodeId} --key <file>\`.`
        : `  Remove with \`galaxia devices rm ${d.nodeId}\`.`,
    ].join('\n');
  }
  const status = d.revokedAt ? 'revoked' : d.online ? 'online' : 'offline';
  return [
    `${bold(`Device ${d.name}`)} (paired ${d.kind === 'pool' ? 'pool node' : 'device'}, always on)`,
    `  node:      ${d.nodeId}`,
    `  status:    ${formatStatus(status, colorize)}   last seen ${formatRelativeTime(d.lastSeenAt, now)}`,
    `  platform:  ${d.os}/${d.arch}   host: ${d.hostname || '-'}`,
    `  access:    ${d.access === 'shared' ? 'shared with the workspace' : 'personal'}`,
    `  paired:    ${formatRelativeTime(d.createdAt, now)}${d.revokedAt ? `   revoked ${formatRelativeTime(d.revokedAt, now)}` : ''}`,
    `  Paired devices have no sleep, wake or keep-awake; revoke with \`galaxia devices revoke ${d.nodeId}\`.`,
  ].join('\n');
};

/**
 * `galaxia devices list`: cloud machines and paired devices in one view (as on the web Devices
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

/** The public one-line installer for `galaxia-daemon` (apps/site/public/install.sh). */
export const INSTALL_COMMAND = 'curl -fsSL https://ton618.ai-skills.sh/install.sh | sh';

/**
 * One line that installs galaxia-daemon from the key's own server (it serves /install.sh with
 * its own downloads, TON-190) and pairs with the key.
 */
export const formatInstallAndPairCommand = (serverUrl: string, key: string): string => {
  const server = serverUrl.replace(/\/+$/, '');
  return `curl -fsSL ${server}/install.sh | sh -s -- --server ${server} --key ${key.trim()}`;
};

export const formatPairCommand = (serverUrl: string, key: string): string =>
  `galaxia-daemon pair --server ${serverUrl.replace(/\/+$/, '')} --key ${key.trim()}`;

export const formatSetupKeyText = (
  command: string,
  expiresAt: string,
  colorize: boolean,
  now: Date,
  installCommand: string = INSTALL_COMMAND,
  oneLine?: string
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  return [
    bold('On the computer you are adding:'),
    ...(oneLine ? [`  ${oneLine}`, 'Or in two steps:'] : []),
    `  ${installCommand}`,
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
    return `${bold('Pending pairings (0):')}\n  (none; a device starts one with \`galaxia-daemon pair --server <url>\`)`;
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
    'Approve with `galaxia devices approve <code> [--name <name>] [--shared]`.',
  ].join('\n');
};

/** Normalise a pairing code the way a user might type it (`ab12-cd34` vs `AB12CD34`). */
const normalizeCode = (code: string): string => code.replace(/[\s-]/g, '').toUpperCase();

/** `ABCD-2345`: the server's pairing code alphabet (no I/L/O, no 0/1; dash and case optional). */
const PAIR_CODE = /^[A-HJKMNP-Z]{4}[2-9]{4}$/;

/** Resolve a pairing by its short code (as shown on the device) or by id / id prefix. */
const resolvePairing = async (
  client: ReturnType<GalaxiaCommandRuntime['createClient']>,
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
    { noun: 'pending pairing', listCommand: 'galaxia devices pairings' }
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
 * Resolve `galaxia devices show <ref>` against cloud machines (id, prefix, name) and paired devices
 * (node id, prefix, name, hostname): exact id, then a unique exact name, then a unique id prefix.
 * A ref that fits several devices is an error listing them.
 */
const resolveAnyDevice = async (
  client: ReturnType<GalaxiaCommandRuntime['createClient']>,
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
      label: d.kind === 'ssh' ? `SSH host ${d.name}` : `paired device ${d.name}`,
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
  throw new SilentError(`No device matches "${ref}". Run \`galaxia devices list\` to see valid ids.`);
};

export const runDevicesCommand = async (
  args: string[],
  options: DevicesCommandOptions,
  runtime: GalaxiaCommandRuntime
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
      // Cloud machines (operators and admins only now): --machines, or --project for a project's.
      if (options.machines === true || (optString(options.project) && options.paired !== true)) {
        return runMachinesCommand(['list'], options, runtime);
      }
      // Cloud machines are no longer devices (TON-201): `galaxia devices` lists paired computers and
      // SSH hosts. Cloud sandboxes are `galaxia cloud`; machines stay reachable with --machines (admins).
      return withApiHints({ feature: 'device pairing' }, async () => {
        const devices = await client.listDevices();
        if (json) {
          writeJson(runtime, devices);
          return 0;
        }
        writeLine(runtime, formatDeviceListText(devices, colorize, now, 'Paired devices'));
        return 0;
      });
    }

    case 'show':
    case 'get': {
      if (!ref?.trim()) throw new SilentError('Usage: galaxia devices show <id|name>');
      return withApiHints(
        { feature: 'devices', noun: 'device', ref, listCommand: 'galaxia devices list' },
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

  if (subcommand === 'add-ssh') {
    return withApiHints({ feature: 'SSH hosts' }, () => addSshHost(options, runtime));
  }
  if (subcommand === 'ssh-key') {
    if (!ref?.trim()) throw new SilentError(`Usage: ${SSH_KEY_USAGE}`);
    return withApiHints(
      { feature: 'SSH hosts', noun: 'device', ref, listCommand: 'galaxia devices list' },
      () => setSshKey(ref, options, runtime)
    );
  }

  if (subcommand === 'rm') {
    // `rm` removes whatever the ref names: a cloud machine is deleted, a paired device revoked.
    if (!ref?.trim()) throw new SilentError('Usage: galaxia devices rm <id|name> [--yes]');
    const found = await withApiHints(
      { feature: 'devices', noun: 'device', ref, listCommand: 'galaxia devices list' },
      () => resolveAnyDevice(client, ref)
    );
    if (found.kind === 'machine') return runMachinesCommand(['delete', found.id], options, runtime);
    if (found.device.kind === 'ssh') {
      const { nodeId, name } = found.device;
      await confirmDestructive(
        runtime,
        options,
        `Remove SSH host ${name}? Its stored key is deleted.`,
        `remove SSH host ${nodeId}`
      );
      await withApiHints({ feature: 'SSH hosts', noun: 'device', ref }, () => client.revokeDevice(nodeId));
      if (json) writeJson(runtime, { ok: true, nodeId, action: 'remove' });
      else writeLine(runtime, `Removed SSH host ${name}; its stored key was deleted.`);
      return 0;
    }
    return runDevicesCommand(['revoke', found.device.nodeId], options, runtime);
  }

  return withApiHints(
    { feature: 'device pairing', noun: 'device', ref, listCommand: 'galaxia devices list' },
    async () => {
      switch (subcommand) {
        case 'setup-key':
        case 'pair-command': {
          if (options.pool === true) {
            // Pool hosts ran the retired docker machines (TON-207); a shared device covers the rest.
            throw new SilentError(
              'Pool hosts are retired with the docker machines. Use `galaxia devices setup-key --shared` for a shared computer; cloud work runs in Cloud sandboxes (`galaxia cloud`).',
            );
          }
          // Headless computers (TON-146): the web dialog leads with the desktop app, so the
          // terminal path mints its single-use key here.
          const key = await client.createDeviceSetupKey(options.shared === true ? 'shared' : 'personal');
          const command = formatPairCommand(key.serverUrl, key.key);
          const installCommand = `curl -fsSL ${key.serverUrl.replace(/\/+$/, '')}/install.sh | sh`;
          const oneLine = formatInstallAndPairCommand(key.serverUrl, key.key);
          if (json) {
            writeJson(runtime, { ...key, command, installCommand, ...(oneLine ? { oneLineCommand: oneLine } : {}) });
            return 0;
          }
          writeLine(runtime, formatSetupKeyText(command, key.expiresAt, colorize, now, installCommand, oneLine));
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
              'Usage: galaxia devices approve <code|pairingId> [--name <name>] [--shared]'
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
          if (!ref) throw new SilentError('Usage: galaxia devices reject <code|pairingId>');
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
          if (!ref) throw new SilentError('Usage: galaxia devices revoke <nodeId> [--yes]');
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

/** Read the private key file the user named; never ~/.ssh/config or an agent. */
const readKeyFile = (runtime: GalaxiaCommandRuntime, path: string | undefined, usage: string): string => {
  const file = optString(path);
  if (!file) throw new SilentError(`--key <private-key-file> is required. Usage: ${usage}`);
  let text: string;
  try {
    text = runtime.readFile(file);
  } catch (error) {
    throw new SilentError(`Can't read ${file}: ${error instanceof Error ? error.message : String(error)}`);
  }
  if (text.length > 16 * 1024) throw new SilentError(`${file} is too large to be a private key.`);
  if (!/PRIVATE KEY-----/.test(text)) {
    throw new SilentError(`${file} is not a private key (it should start with -----BEGIN … PRIVATE KEY-----).`);
  }
  return text;
};

/** The host key confirmation: `--yes` (scripts), else an interactive yes/no. */
const confirmHostKey = async (
  runtime: GalaxiaCommandRuntime,
  options: DevicesCommandOptions,
  fingerprint: string,
  where: string,
  changed = false
): Promise<void> => {
  const json = isJsonMode(options);
  if (!json) {
    writeLine(runtime, `${changed ? 'Host key changed for' : 'Host key of'} ${where}:\n  ${fingerprint}`);
  }
  await confirmDestructive(
    runtime,
    options,
    `Trust this host key${changed ? ' (it changed)' : ''}?`,
    `trust host key ${fingerprint}`
  );
};

/** `galaxia devices add-ssh`: test with the key, confirm the host key, store it (TON-160). */
const addSshHost = async (options: DevicesCommandOptions, runtime: GalaxiaCommandRuntime): Promise<number> => {
  const host = optString(options.host);
  const user = optString(options.user);
  if (!host || !user) throw new SilentError(`--host and --user are required. Usage: ${ADD_SSH_USAGE}`);
  const port = options.port === undefined ? 22 : Number(options.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) throw new SilentError('--port must be 1-65535.');
  const privateKey = readKeyFile(runtime, options.key, ADD_SSH_USAGE);
  const client = runtime.createClient(options);
  const json = isJsonMode(options);
  const input = {
    name: optString(options.name),
    host,
    port,
    user,
    privateKey,
    passphrase: optString(options.passphrase),
    access: options.shared === true ? ('shared' as const) : ('personal' as const),
    defaultCwd: optString(options.cwd),
  };
  const test = await client.testSshHost(input);
  if (!test.ok || !test.hostKey || !test.hostKeyFingerprint) {
    throw new SilentError(`${test.error || "Couldn't connect"}: ${user}@${host}:${port}`);
  }
  await confirmHostKey(runtime, options, test.hostKeyFingerprint, `${host}:${port}`);
  const created = await client.createSshHost({ ...input, hostKey: test.hostKey });
  if (json) {
    writeJson(runtime, created.device);
    return 0;
  }
  writeLine(runtime, formatDeviceListText([created.device], shouldColorize(options, runtime), runtime.now(), 'Added'));
  return 0;
};

/** `galaxia devices ssh-key <device> --key <file>`: add or replace an SSH host's key. */
const setSshKey = async (ref: string, options: DevicesCommandOptions, runtime: GalaxiaCommandRuntime): Promise<number> => {
  const privateKey = readKeyFile(runtime, options.key, SSH_KEY_USAGE);
  const client = runtime.createClient(options);
  const nodeId = await resolveDeviceNodeId(client, ref);
  const passphrase = optString(options.passphrase);
  let result;
  try {
    result = await client.setSshHostKey(nodeId, { privateKey, passphrase });
  } catch (error) {
    // 422: the host has no pinned key yet (or it changed): show it, confirm, send it back.
    const details = (error as { status?: number; details?: unknown }).details as
      | { ok?: boolean; hostKey?: string; hostKeyFingerprint?: string; error?: string }
      | undefined;
    if ((error as { status?: number }).status !== 422 || !details?.hostKey || !details.hostKeyFingerprint) {
      if (details?.error) throw new SilentError(details.error);
      throw error;
    }
    await confirmHostKey(runtime, options, details.hostKeyFingerprint, nodeId, details.error === 'Host key changed');
    result = await client.setSshHostKey(nodeId, { privateKey, passphrase, hostKey: details.hostKey });
  }
  if (isJsonMode(options)) {
    writeJson(runtime, result.device);
    return 0;
  }
  writeLine(runtime, formatDeviceListText([result.device], shouldColorize(options, runtime), runtime.now(), 'Key saved'));
  return 0;
};

/** Flags shared by `galaxia devices` and its `galaxia machines` alias. */
const deviceOptions = (command: ReturnType<CAC['command']>) =>
  command
    .option('--machines', 'Operators and admins: legacy cloud machines (list)')
    .option('--paired', 'Only paired devices (list; the default)')
    .option('--name <name>', 'Machine name (create) or device name (approve)')
    .option('--project <id>', 'Project ID or name (list: cloud machines of a project; create)')
    .option('--size <id>', 'Machine size (create; see `galaxia devices sizes`)')
    .option('--provider <id>', 'Provider: cloudflare | aws (create)')
    .option('--no-start', 'Create without starting (create)')
    .option('--wait', 'Block until the machine is ready (wake)')
    .option('--wait-timeout <sec>', 'Max seconds to wait (wake --wait, default 600)')
    .option('--hours <n>', 'Keep-awake hours 1-4 (keep-awake, default 4)')
    .option('--limit <n>', 'Max events (events, default 50)')
    .option('--shared', 'Share the device with the workspace (approve, setup-key, add-ssh; default personal)')
    .option('--host <host>', 'SSH host name or IP (add-ssh)')
    .option('--port <port>', 'SSH port (add-ssh, default 22)')
    .option('--user <user>', 'SSH login (add-ssh)')
    .option('--key <file>', 'Private key file, sent once and stored encrypted (add-ssh, ssh-key)')
    .option('--passphrase <passphrase>', 'Passphrase of an encrypted key, used once (add-ssh, ssh-key)')
    .option('--cwd <path>', 'Default folder on the SSH host (add-ssh)')
    .option('--pool', 'Retired (pool hosts ran the docker machines); use --shared')
    .option('-y, --yes', 'Skip delete/revoke and host key confirmation (required with --ai)');

/**
 * `galaxia devices` (alias `device`) is the primary noun for everything on the web Devices page:
 * cloud machines (lifecycle) and paired devices (pairing). `galaxia machines` (aliases `machine`,
 * `m`) stays as an alias for scripts and old prompts; with no subcommand or `list` it keeps
 * listing cloud machines only. Server routes (/api/machines, /api/devices) are unchanged.
 */
export const registerDevicesCommand = (cli: CAC, runtime: GalaxiaCommandRuntime) => {
  deviceOptions(
    cli
      .command(
        'devices [...args]',
        'Devices: paired computers and SSH hosts (cloud sandboxes are `galaxia cloud`; legacy cloud machines for operators)'
      )
      .alias('device')
      .usage(USAGE)
  ).action((args: string[] | undefined, options: DevicesCommandOptions) =>
    runDevicesCommand((args ?? []).map(String), options, runtime)
  );

  deviceOptions(
    cli
      .command('machines [...args]', 'Operators and admins: alias of `galaxia devices` for legacy cloud machines')
      .alias('machine')
      .alias('m')
      .usage(MACHINES_USAGE.replace('galaxia devices', 'galaxia machines'))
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

