import { describe, expect, test } from 'bun:test';
import { buildCli, runCli } from '../../src/cli/app';
import { renderHelp } from '../../src/cli/help';
import { createGalaxiaCommandRuntime } from '../../src/runtime';
import { ALL_MACHINES, apiError, missingEndpoint, plain, galaxia } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const statusRoutes = (machines: () => { status?: number; body?: unknown }) =>
  ({ path }: { path: string }) => {
    switch (path) {
      case '/api/health':
        return { body: { ok: true, status: 'ok', version: '0.1.0' } };
      case '/api/gateway/status':
        return { body: { mode: 'relay', daemonOnline: true, magpieReachable: true } };
      case '/api/nodes':
        return { body: [] };
      case '/api/fleet/summary':
        return {
          body: {
            totalThreads: 0,
            workingCount: 0,
            waitingCount: 0,
            needsAttentionCount: 0,
            idleCount: 0,
            threads: [],
            captains: [],
            activeTasks: [],
          },
        };
      case '/api/jobs':
        return { body: [] };
      case '/api/machines':
        return machines();
      default:
        return { status: 404, body: { error: 'not found' } };
    }
  };

describe('galaxia status with cloud machines', () => {
  test('adds a Machines line with counts by display status', async () => {
    const { runtime, output } = createTestRuntime(statusRoutes(() => ({ body: ALL_MACHINES })));
    expect(await runCli(galaxia('status'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Machines: 3 total | 1 active | 1 idle | 1 sleeping');
    // Sits between Nodes and Fleet.
    expect(text.indexOf('Nodes:')).toBeLessThan(text.indexOf('Machines:'));
    expect(text.indexOf('Machines:')).toBeLessThan(text.indexOf('Fleet:'));

    output.stdout = '';
    expect(await runCli(galaxia('status', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).machines).toHaveLength(3);
  });

  test('zero machines still prints the line', async () => {
    const { runtime, output } = createTestRuntime(statusRoutes(() => ({ body: [] })));
    expect(await runCli(galaxia('status'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Machines: 0 total\n');
  });

  test('servers without the machines API (404) or without access (403) leave it out', async () => {
    for (const response of [missingEndpoint(), apiError(403, 'forbidden', 'scope machines required')]) {
      const { runtime, output } = createTestRuntime(statusRoutes(() => response));
      expect(await runCli(galaxia('status'), '/repo', runtime)).toBe(0);
      expect(plain(output.stdout)).not.toContain('Machines:');
      expect(plain(output.stdout)).toContain('Fleet:');
      expect(output.stderr).toBe('');

      output.stdout = '';
      expect(await runCli(galaxia('status', '--json'), '/repo', runtime)).toBe(0);
      expect('machines' in JSON.parse(output.stdout)).toBe(false);
    }
  });

  test('other machine errors still fail status', async () => {
    const { runtime, output } = createTestRuntime(
      statusRoutes(() => apiError(500, 'internal_error', 'db down'))
    );
    expect(await runCli(galaxia('status'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('API error 500 (internal_error): db down');
  });
});

describe('help for the machines round groups', () => {
  test('every group and alias has detailed help', () => {
    const cli = buildCli(createGalaxiaCommandRuntime('/repo', { env: {} }));
    const cases: Array<[string, string[]]> = [
      ['machines', ['galaxia machines', 'machines wake <id> [--wait]', 'machines sizes', 'Aliases: "machine", "m"']],
      ['m', ['galaxia machines']],
      ['devices', ['galaxia devices', 'devices approve <code|pairingId>', 'devices wake <id> [--wait]', 'devices keep-awake <id> [--hours 1-4]', 'Alias: "device"']],
      ['device', ['galaxia devices']],
      ['env', ['galaxia env', 'env edit --file <setup.json>', 'env prebuild-log <id>']],
      ['billing', ['galaxia billing', 'billing topup <usd>', 'billing usage']],
      ['keys', ['galaxia api-keys', 'api-keys create <name>']],
      ['whoami', ['galaxia whoami']],
      ['grants', ['galaxia grants', 'grants check', 'grants connectors', 'grants discover <id>']],
      ['admin', ['galaxia admin', 'admin trace <turnId>']],
    ];
    for (const [name, expected] of cases) {
      const help = plain(renderHelp(cli, name));
      for (const text of expected) expect(help).toContain(text);
    }
  });

  test('root help points at the new groups and `-h` works on them', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    expect(await runCli(galaxia('--help'), '/repo', runtime)).toBe(0);
    const root = plain(output.stdout);
    for (const line of ['galaxia help devices', 'galaxia help cloud', 'galaxia help billing', 'galaxia help admin', 'devices list', 'cloud list', 'whoami']) {
      expect(root).toContain(line);
    }
    output.stdout = '';
    expect(await runCli(galaxia('devices', '-h'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('devices keep-awake <id> [--hours 1-4]');
    output.stdout = '';
    expect(await runCli(galaxia('machines', '-h'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('alias of `galaxia devices` for legacy cloud machines');
  });
});
