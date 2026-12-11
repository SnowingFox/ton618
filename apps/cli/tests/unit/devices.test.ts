import { describe, expect, test } from 'bun:test';
import type { DevicePairing, PairedDevice } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { apiError, missingEndpoint, plain, ton } from './cloud-fixtures';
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
    expect(await runCli(ton('devices'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Devices (2):');
    expect(text).toMatch(/node-gpu-01\s+gpu-box\s+online\s+pool\s+shared\s+linux\/amd64\s+gpu01\.lan\s+30s ago/);
    expect(text).toMatch(/node-mac-02\s+laptop\s+offline\s+device\s+personal\s+darwin\/arm64/);

    output.stdout = '';
    expect(await runCli(ton('devices', 'pairings'), '/repo', runtime)).toBe(0);
    const p = plain(output.stdout);
    expect(p).toMatch(/K7QX-2M9P\s+pair-7f3e9a10\s+devbox\s+devbox-3\s+linux\/arm64\s+device\s+pending\s+in 10m 0s/);
    expect(p).toContain('ton devices approve <code>');

    output.stdout = '';
    expect(await runCli(ton('devices', 'list', '--json'), '/repo', runtime)).toBe(0);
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

  test('approve with an ambiguous prefix or unknown code fails clearly', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('devices', 'approve', 'pair-7f3e'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Ambiguous pending pairing "pair-7f3e" matches 2');
    output.stderr = '';
    expect(await runCli(ton('devices', 'approve', 'NOPE-0000'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No pending pairing matches "NOPE-0000". Run `ton devices pairings`');
    expect(requests.some((r) => r.method === 'POST')).toBe(false);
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
