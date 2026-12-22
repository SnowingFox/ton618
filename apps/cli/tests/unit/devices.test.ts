import { describe, expect, test } from 'bun:test';
import type { DevicePairing, PairedDevice } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import {
  ALL_MACHINES,
  MACHINE_A,
  MACHINE_C,
  activeMachine,
  apiError,
  missingEndpoint,
  plain,
  ton,
} from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const devices: PairedDevice[] = [
  {
    nodeId: 'node-gpu-01',
    name: 'gpu-box',
    hostname: 'gpu01.lan',
    os: 'linux',
    arch: 'amd64',
    kind: 'pool',
    access: 'shared',
    online: true,
    lastSeenAt: '2026-12-09T23:59:30Z',
    createdAt: '2026-12-01T00:00:00Z',
  },
  {
    nodeId: 'node-mac-02',
    name: 'laptop',
    hostname: 'mbp.local',
    os: 'darwin',
    arch: 'arm64',
    kind: 'device',
    access: 'personal',
    online: false,
    lastSeenAt: '2026-12-09T20:00:00Z',
    createdAt: '2026-12-02T00:00:00Z',
  },
];

const pairings: DevicePairing[] = [
  {
    id: 'pair-7f3e9a10',
    code: 'K7QX-2M9P',
    hostname: 'devbox-3',
    os: 'linux',
    arch: 'arm64',
    requestedName: 'devbox',
    kind: 'device',
    status: 'pending',
    expiresAt: '2026-12-10T00:10:00Z',
    createdAt: '2026-12-09T23:59:00Z',
  },
  {
    id: 'pair-7f3eff00',
    code: 'ZZ11-AA22',
    hostname: 'ci-runner',
    os: 'linux',
    arch: 'amd64',
    requestedName: '',
    kind: 'pool',
    status: 'pending',
    expiresAt: '2026-12-10T00:05:00Z',
    createdAt: '2026-12-09T23:58:00Z',
  },
];

const handler = ({ method, path, body }: { method: string; path: string; body?: unknown }) => {
  if (method === 'GET' && path === '/api/machines') return { body: ALL_MACHINES };
  if (method === 'GET' && path === `/api/machines/${MACHINE_A}`) return { body: activeMachine };
  if (method === 'POST' && path === `/api/machines/${MACHINE_A}/keep-awake`) return { body: activeMachine };
  if (method === 'DELETE' && path === `/api/machines/${MACHINE_C}`) return { status: 204 };
  if (method === 'GET' && path === '/api/devices') return { body: devices };
  if (method === 'GET' && path === '/api/devices/pairings') return { body: pairings };
  if (method === 'POST' && path.endsWith('/approve')) {
    const input = body as { name: string; access: 'shared' | 'personal' };
    // Server shape: the decided pairing and the new device.
    return {
      body: {
        pairing: { ...pairings[0], status: 'approved' },
        device: { ...devices[0], nodeId: 'node-new-03', name: input.name, access: input.access },
      },
    };
  }
  if (method === 'POST' && path.endsWith('/reject')) return { status: 204 };
  if (method === 'DELETE' && path.startsWith('/api/devices/')) return { status: 204 };
  return { status: 404, body: { code: 'not_found', error: 'not found' } };
};

describe('ton devices', () => {
  test('list and pairings render tables; --json is the raw payload', async () => {
    const { runtime, output } = createTestRuntime(handler);
    expect(await runCli(ton('devices', '--paired'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Paired devices (2):');
    expect(text).not.toContain('Cloud machines');
    // Status words match the Devices page (TON-160).
    expect(text).toMatch(/node-gpu-01\s+gpu-box\s+Online\s+pool\s+shared\s+linux\/amd64\s+gpu01\.lan\s+30s ago/);
    expect(text).toMatch(/node-mac-02\s+laptop\s+Offline\s+device\s+personal\s+darwin\/arm64/);

    output.stdout = '';
    expect(await runCli(ton('devices', 'pairings'), '/repo', runtime)).toBe(0);
    const p = plain(output.stdout);
    expect(p).toMatch(/K7QX-2M9P\s+pair-7f3e9a10\s+devbox\s+devbox-3\s+linux\/arm64\s+device\s+pending\s+in 10m 0s/);
    expect(p).toContain('ton devices approve <code>');

    output.stdout = '';
    expect(await runCli(ton('devices', 'list', '--paired', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(devices);
  });

  test('approve by code (any case, no dash) sends {name, access}', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(
      await runCli(ton('devices', 'approve', 'k7qx2m9p', '--name', 'builder', '--shared'), '/repo', runtime)
    ).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/devices/pairings/pair-7f3e9a10/approve',
      body: { name: 'builder', access: 'shared' },
    });
    expect(plain(output.stdout)).toContain('Approved devbox-3 (code K7QX-2M9P) as "builder" node node-new-03, shared with the workspace.');
  });

  test('approve by id prefix defaults the name and access', async () => {
    const { runtime, requests } = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'approve', 'pair-7f3eff'), '/repo', runtime)).toBe(0);
    // No requested name: falls back to the hostname.
    expect(requests.at(-1)?.body).toEqual({ name: 'ci-runner', access: 'personal' });
  });

  test('approve names the earlier device first and approves only once it is confirmed (TON-367)', async () => {
    const refusing = (req: { method: string; path: string; body?: unknown }) => {
      const confirmed = (req.body as { earlierDevice?: string } | undefined)?.earlierDevice === 'device-old';
      if (!req.path.endsWith('/approve') || confirmed) return handler(req);
      return {
        status: 409,
        body: {
          code: 'confirm_earlier_device',
          message: 'confirm',
          hostname: 'other-mac',
          earlierDevice: { nodeId: 'device-old', name: 'Studio Mac', hostname: 'studio.local' },
        },
      };
    };
    const asked = createTestRuntime(refusing);
    expect(await runCli(ton('devices', 'approve', 'k7qx2m9p', '--ai'), '/repo', asked.runtime)).toBe(1);
    for (const part of ['This is Studio Mac, paired before', 'studio.local', 'other-mac', '--yes']) {
      expect(asked.output.stderr).toContain(part);
    }
    expect(asked.requests.filter((r) => r.method === 'POST')).toHaveLength(1);
    const yes = createTestRuntime(refusing);
    expect(await runCli(ton('devices', 'approve', 'k7qx2m9p', '--ai', '--yes'), '/repo', yes.runtime)).toBe(0);
    expect(yes.requests.at(-1)?.body).toMatchObject({ earlierDevice: 'device-old' });
  });

  test('approve with an ambiguous prefix or unknown code fails clearly', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'approve', 'pair-7f3e'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Ambiguous pending pairing "pair-7f3e" matches 2');
    output.stderr = '';
    expect(await runCli(ton('devices', 'approve', 'NOPE-0000'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No pending pairing matches "NOPE-0000". Run `ton devices pairings`');
    expect(requests.some((r) => r.method === 'POST')).toBe(false);
  });

  test('approve an unlisted code sends the code itself (multi-tenant servers list no keyless pairings)', async () => {
    const { runtime, requests } = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'approve', 'wxyz2345', '--name', 'laptop'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/devices/pairings/WXYZ-2345/approve',
      body: { name: 'laptop', access: 'personal' },
    });
  });

  test('reject hits the reject route', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'reject', 'ZZ11-AA22'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: '/api/devices/pairings/pair-7f3eff00/reject' });
    expect(plain(output.stdout)).toContain('Rejected pairing ZZ11-AA22 from ci-runner.');
  });

  test('revoke resolves by name, needs --yes without a TTY, and prompts in a TTY', async () => {
    const ai = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'revoke', 'gpu-box'), '/repo', ai.runtime)).toBe(1);
    expect(ai.output.stderr).toContain('Refusing to revoke device node-gpu-01 without --yes');
    expect(ai.requests.some((r) => r.method === 'DELETE')).toBe(false);

    const tty = createTestRuntime(handler, { isTTY: true, confirm: async () => true });
    expect(await runCli(ton('devices', 'revoke', 'gpu01.lan'), '/repo', tty.runtime)).toBe(0);
    expect(tty.requests.at(-1)).toMatchObject({ method: 'DELETE', path: '/api/devices/node-gpu-01' });

    const yes = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'revoke', 'node-mac', '--yes', '--json'), '/repo', yes.runtime)).toBe(0);
    expect(JSON.parse(yes.output.stdout)).toEqual({ ok: true, nodeId: 'node-mac-02', action: 'revoke' });
  });

  test('missing API and permission errors explain themselves', async () => {
    const missing = createTestRuntime(() => missingEndpoint());
    expect(await runCli(ton('devices'), '/repo', missing.runtime)).toBe(1);
    expect(missing.output.stderr).toContain('This ton618-server has no device pairing API');

    const forbidden = createTestRuntime(() => apiError(403, 'forbidden', 'admin role required'));
    expect(await runCli(ton('devices', 'pairings'), '/repo', forbidden.runtime)).toBe(1);
    expect(forbidden.output.stderr).toContain('Permission denied: admin role required. Check your role and scopes with `ton whoami`');
  });
});

describe('ton devices: one noun for cloud machines and paired devices', () => {
  test('list shows paired devices only (cloud machines are no longer devices); --machines lists machines', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('devices', '--ai'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Paired devices (2):');
    expect(text).not.toContain('Cloud machines');
    expect(requests.map((r) => r.path)).toEqual(['/api/devices']);

    output.stdout = '';
    expect(await runCli(ton('devices', 'list', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(devices);

    output.stdout = '';
    requests.length = 0;
    expect(await runCli(ton('devices', 'list', '--machines'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Machines (3):');
    expect(requests.map((r) => r.path)).toEqual(['/api/machines']);

    expect(await runCli(ton('devices', 'list', '--machines', '--paired'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Pass at most one of --machines and --paired.');
  });

  test('list never calls the machines API (a server without machines lists devices the same)', async () => {
    const { runtime, output, requests } = createTestRuntime((req) =>
      req.path === '/api/machines' ? apiError(403, 'forbidden', 'scope machines required') : handler(req)
    );
    expect(await runCli(ton('devices'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Paired devices (2):');
    expect(requests.some((r) => r.path === '/api/machines')).toBe(false);
  });

  test('show resolves machines and paired devices by name, id prefix or hostname', async () => {
    const { runtime, output } = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'show', 'api-box'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Machine api-box');

    output.stdout = '';
    expect(await runCli(ton('devices', 'show', 'gpu01.lan'), '/repo', runtime)).toBe(0);
    const paired = plain(output.stdout);
    expect(paired).toContain('Device gpu-box (paired pool node, always on)');
    expect(paired).toContain('node:      node-gpu-01');
    expect(paired).toContain('Paired devices have no sleep, wake or keep-awake');

    output.stdout = '';
    expect(await runCli(ton('devices', 'show', 'node-mac', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).nodeId).toBe('node-mac-02');

    expect(await runCli(ton('devices', 'show', 'nothing-here'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No device matches "nothing-here". Run `ton devices list`');
  });

  test('lifecycle subcommands go to cloud machines; rm deletes a machine or revokes a paired device', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'keep-awake', 'api-box', '--hours', '2'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: `/api/machines/${MACHINE_A}/keep-awake`, body: { hours: 2 } });
    expect(plain(output.stdout)).toContain('Cancel with `ton devices cancel-keep-awake');

    expect(await runCli(ton('devices', 'rm', 'batch', '--yes'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'DELETE', path: `/api/machines/${MACHINE_C}` });
    expect(await runCli(ton('devices', 'rm', 'laptop', '--yes'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'DELETE', path: '/api/devices/node-mac-02' });
  });

  test('`ton machines` stays an alias: list and show cover cloud machines only', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('machines'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Machines (3):');
    expect(plain(output.stdout)).not.toContain('Paired devices');
    expect(requests.map((r) => r.path)).toEqual(['/api/machines']);

    output.stdout = '';
    expect(await runCli(ton('m', 'pairings'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Pending pairings (2):');

    expect(await runCli(ton('machines', 'show', 'gpu-box'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No machine matches "gpu-box"');
  });
});
