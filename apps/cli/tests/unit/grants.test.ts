import { describe, expect, test } from 'bun:test';
import type { ConnectorInfo, PermissionGrant } from '@galaxia/core/protocol';
import { buildCli, runCli } from '../../src/cli/app';
import { createGalaxiaCommandRuntime } from '../../src/runtime';
import { ALL_MACHINES, MACHINE_A, apiError, missingEndpoint, plain, galaxia } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const THREAD = '6fabdd86-69ca-4606-944c-39e4482581d4';

const grants: PermissionGrant[] = [
  {
    id: 'grant-11aa22bb',
    workspaceId: 'default',
    connector: 'github',
    principalType: 'machine',
    principalId: MACHINE_A,
    resource: 'repo:acme/api',
    actions: ['read', 'write'],
    expiresAt: '2026-12-17T00:00:00Z',
    createdAt: '2026-12-09T00:00:00Z',
  },
  {
    id: 'grant-11ccdd00',
    workspaceId: 'default',
    connector: 'github',
    principalType: 'workspace',
    principalId: '*',
    resource: '',
    actions: ['read'],
    createdAt: '2026-12-08T00:00:00Z',
  },
];

const connectors: ConnectorInfo[] = [
  {
    id: 'github',
    name: 'GitHub',
    resourceHint: 'repo:owner/name',
    accounts: [
      {
        id: 'acct-gh-1',
        workspaceId: 'default',
        connector: 'github',
        accountLabel: 'acme-bot',
        source: 'gh_cli',
        status: 'connected',
        scopes: ['repo'],
        lastCheckedAt: '2026-12-09T23:00:00Z',
        createdAt: '2026-12-01T00:00:00Z',
      },
    ],
  },
  { id: 'lark', name: 'Lark', resourceHint: 'chat:<id>', accounts: [] },
];

const handler = ({ method, path, body }: { method: string; path: string; body?: unknown }) => {
  if (method === 'GET' && path === '/api/grants') return { body: grants };
  if (method === 'POST' && path === '/api/grants') {
    const input = body as Record<string, unknown>;
    return {
      body: {
        id: 'grant-new',
        workspaceId: 'default',
        createdAt: '2026-12-10T00:00:00Z',
        principalId: input.principalId ?? '*',
        ...input,
      },
    };
  }
  if (method === 'DELETE' && path.startsWith('/api/grants/')) return { status: 204 };
  if (method === 'POST' && path === '/api/grants/check') {
    const input = body as { action: string };
    return input.action === 'admin'
      ? { body: { allowed: false, reason: 'no grant covers admin' } }
      : { body: { allowed: true, reason: 'grant grant-11aa22bb' } };
  }
  if (method === 'GET' && path === '/api/machines') return { body: ALL_MACHINES };
  if (method === 'GET' && path === '/api/threads') {
    return { body: [{ id: THREAD, title: 'Build API', status: 'idle' }] };
  }
  if (method === 'GET' && path === '/api/permissions/connectors') return { body: connectors };
  if (method === 'POST' && path === '/api/permissions/connectors/github/discover') {
    return { body: connectors[0]!.accounts };
  }
  return { status: 404, body: { code: 'not_found', error: 'not found' } };
};

describe('galaxia grants', () => {
  test('list renders principals compactly; --json is raw', async () => {
    const { runtime, output } = createTestRuntime(handler);
    expect(await runCli(galaxia('grants'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toMatch(/grant-11aa22bb\s+github\s+machine:a1b2c3d4\s+repo:acme\/api\s+read,write\s+in 7d 0h 0m 0s\s+1d ago/);
    expect(text).toMatch(/grant-11ccdd00\s+github\s+workspace\s+\*\s+read\s+never/);

    output.stdout = '';
    expect(await runCli(galaxia('grants', 'list', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(grants);
  });

  test('create resolves a machine principal by name and posts CreateGrantInput', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(
      await runCli(
        galaxia('grants', 'create', '--connector', 'github', '--principal', 'machine:api-box', '--resource', 'repo:acme/api', '--actions', 'read,write', '--expires-days', '7'),
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/grants',
      body: {
        connector: 'github',
        principalType: 'machine',
        principalId: MACHINE_A,
        resource: 'repo:acme/api',
        actions: ['read', 'write'],
        expiresInDays: 7,
      },
    });
    expect(plain(output.stdout)).toContain('Granted machine:a1b2c3d4 read,write on github repo:acme/api');
  });

  test('create accepts thread and workspace principals', async () => {
    const { runtime, requests } = createTestRuntime(handler);
    expect(
      await runCli(galaxia('grants', 'create', '--connector', 'github', '--principal', 'thread:6fab', '--resource', 'repo:acme/web', '--actions', 'read'), '/repo', runtime)
    ).toBe(0);
    expect(requests.at(-1)?.body).toMatchObject({ principalType: 'thread', principalId: THREAD });

    expect(
      await runCli(galaxia('grants', 'create', '--connector', 'github', '--principal', 'workspace', '--actions', 'read'), '/repo', runtime)
    ).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ connector: 'github', principalType: 'workspace', actions: ['read'] });
  });

  test('create validates principal, actions, and connector before posting', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    const cases: Array<[string[], string]> = [
      [['--principal', 'workspace', '--actions', 'read'], 'Usage: galaxia grants create --connector github'],
      [['--connector', 'github', '--principal', 'workspace'], '--actions is required (read, write, admin)'],
      [['--connector', 'github', '--principal', 'workspace', '--actions', 'read,delete'], '--actions accepts read, write, admin (got delete)'],
      [['--connector', 'github', '--principal', 'robot:1', '--actions', 'read'], 'Unknown principal "robot:1"'],
      [['--connector', 'github', '--principal', 'machine', '--actions', 'read'], '--principal machine needs an id: machine:<id>.'],
      [['--connector', 'github', '--actions', 'read'], '--principal is required'],
    ];
    for (const [args, expected] of cases) {
      output.stderr = '';
      expect(await runCli(galaxia('grants', 'create', ...args), '/repo', runtime)).toBe(1);
      expect(output.stderr).toContain(expected);
    }
    expect(requests.some((r) => r.method === 'POST')).toBe(false);
  });

  test('check exits 0 when allowed and 1 when denied', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(
      await runCli(galaxia('grants', 'check', '--connector', 'github', '--principal', `machine:${MACHINE_A}`, '--resource', 'repo:acme/api', '--action', 'write'), '/repo', runtime)
    ).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/grants/check',
      body: { connector: 'github', resource: 'repo:acme/api', action: 'write', principalType: 'machine', principalId: MACHINE_A },
    });
    expect(plain(output.stdout)).toContain('allowed: machine:a1b2c3d4 write github repo:acme/api (grant grant-11aa22bb)');

    output.stdout = '';
    expect(
      await runCli(galaxia('grants', 'check', '--connector', 'github', '--principal', 'workspace', '--resource', 'repo:acme/api', '--action', 'admin', '--json'), '/repo', runtime)
    ).toBe(1);
    expect(JSON.parse(output.stdout)).toEqual({ allowed: false, reason: 'no grant covers admin' });

    output.stderr = '';
    expect(await runCli(galaxia('grants', 'check', '--connector', 'github'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia grants check');
  });

  test('delete resolves a prefix and requires --yes without a TTY', async () => {
    const ai = createTestRuntime(handler);
    expect(await runCli(galaxia('grants', 'delete', 'grant-11aa'), '/repo', ai.runtime)).toBe(1);
    expect(ai.output.stderr).toContain('Refusing to delete grant grant-11 without --yes');

    const yes = createTestRuntime(handler);
    expect(await runCli(galaxia('grants', 'delete', 'grant-11aa', '--yes'), '/repo', yes.runtime)).toBe(0);
    expect(yes.requests.at(-1)).toMatchObject({ method: 'DELETE', path: '/api/grants/grant-11aa22bb' });

    const ambiguous = createTestRuntime(handler);
    expect(await runCli(galaxia('grants', 'delete', 'grant-11', '--yes'), '/repo', ambiguous.runtime)).toBe(1);
    expect(ambiguous.output.stderr).toContain('Ambiguous grant "grant-11" matches 2');
  });

  test('missing API', async () => {
    const { runtime, output } = createTestRuntime(() => missingEndpoint());
    expect(await runCli(galaxia('grants'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('This galaxia-server has no permission grants API');
  });
});

describe('galaxia grants connectors / discover', () => {
  test('connectors shows connectors and their accounts', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(galaxia('grants', 'connectors'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'GET', path: '/api/permissions/connectors' });
    const text = plain(output.stdout);
    expect(text).toMatch(/github\s+GitHub\s+repo:owner\/name\s+1/);
    expect(text).toMatch(/lark\s+Lark\s+chat:<id>\s+0/);
    expect(text).toMatch(/acct-gh-1\s+github\s+acme-bot\s+gh_cli\s+connected\s+repo\s+1h ago/);

    output.stdout = '';
    expect(await runCli(galaxia('grants', 'connectors', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(connectors);
  });

  test('discover posts to the connector and lists accounts', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(galaxia('grants', 'discover', 'github'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: '/api/permissions/connectors/github/discover' });
    expect(plain(output.stdout)).toContain('Discovered github accounts (1):');

    output.stderr = '';
    expect(await runCli(galaxia('grants', 'discover'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia grants discover <connectorId>');
  });

  test('an unknown connector gets a 404 hint', async () => {
    const { runtime, output } = createTestRuntime(() => apiError(404, 'not_found', 'unknown connector'));
    expect(await runCli(galaxia('grants', 'discover', 'gitlab'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Connector "gitlab" not found: unknown connector. Run `galaxia grants connectors`');
  });

  test('top-level `galaxia connectors` belongs to bot connectors, not permission grants', () => {
    const cli = buildCli(createGalaxiaCommandRuntime('/repo', { env: {} }));
    const conn = cli.commands.find((c) => c.name === 'connectors');
    expect(conn?.description.toLowerCase()).toContain('external conversations');
  });
});
