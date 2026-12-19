import { describe, expect, test } from 'bun:test';
import type { ApiKey, CreatedApiKey } from '@galaxia/core/protocol';
import { runCli } from '../../src/cli/app';
import { apiError, missingEndpoint, plain, galaxia } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const keys: ApiKey[] = [
  {
    id: 'key-ab12cd34',
    workspaceId: 'default',
    name: 'ci',
    prefix: 'ton_sk_ab12cd',
    scopes: ['gateway', 'threads'],
    kind: 'user',
    rateLimitRpm: 600,
    lastUsedAt: '2026-12-09T23:55:00Z',
    expiresAt: '2027-01-09T00:00:00Z',
    createdAt: '2026-12-01T00:00:00Z',
  },
  {
    id: 'key-ab99ff00',
    workspaceId: 'default',
    name: 'old',
    prefix: 'ton_sk_ab99ff',
    scopes: ['*'],
    kind: 'service',
    rateLimitRpm: 0,
    revokedAt: '2026-12-05T00:00:00Z',
    createdAt: '2026-11-01T00:00:00Z',
  },
];

const created: CreatedApiKey = {
  key: { ...keys[0]!, id: 'key-new00001', name: 'deploy bot', prefix: 'ton_sk_new000' },
  secret: 'ton_sk_new000_SECRETVALUE',
};

const handler = ({ method, path }: { method: string; path: string }) => {
  if (method === 'GET' && path === '/api/api-keys') return { body: keys };
  if (method === 'POST' && path === '/api/api-keys') return { body: created };
  if (method === 'DELETE' && path.startsWith('/api/api-keys/')) return { status: 204 };
  if (path === '/api/auth/whoami') {
    return {
      body: {
        kind: 'user',
        workspaceId: 'default',
        userId: 'u-1',
        role: 'admin',
        apiKeyId: 'key-ab12cd34',
        scopes: ['gateway', 'threads'],
      },
    };
  }
  return { status: 404, body: { code: 'not_found', error: 'not found' } };
};

describe('galaxia api-keys', () => {
  test('list shows prefix, scopes, state, expiry', async () => {
    const { runtime, output } = createTestRuntime(handler);
    expect(await runCli(galaxia('api-keys'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toMatch(/key-ab12cd34\s+ci\s+ton_sk_ab12cd\s+gateway,threads\s+user\s+active\s+600\s+5m ago\s+in 30d 0h 0m 0s\s+9d ago/);
    expect(text).toMatch(/key-ab99ff00\s+old\s+ton_sk_ab99ff\s+\*\s+service\s+revoked\s+-\s+-\s+never/);

    output.stdout = '';
    expect(await runCli(galaxia('keys', 'list', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(keys);
  });

  test('create sends name, scopes (comma or repeated), expiry, and prints the secret once', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(
      await runCli(
        galaxia('api-keys', 'create', 'deploy', 'bot', '--scope', 'gateway,threads', '--scope', 'machines', '--expires-days', '30'),
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/api-keys',
      body: { name: 'deploy bot', scopes: ['gateway', 'threads', 'machines'], expiresInDays: 30 },
    });
    const text = plain(output.stdout);
    expect(text).toContain('Created API key "deploy bot" (key-new00001)');
    expect(text).toContain('Copy this secret now. It is shown once and cannot be retrieved again.');
    // The secret is the last line on its own so `| tail -1` captures it.
    expect(text.trimEnd().split('\n').at(-1)).toBe('ton_sk_new000_SECRETVALUE');
    expect(text.match(/ton_sk_new000_SECRETVALUE/g)).toHaveLength(1);

    output.stdout = '';
    expect(await runCli(galaxia('api-keys', 'create', 'svc', '--service', '--json'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ name: 'svc', kind: 'service' });
    expect(JSON.parse(output.stdout).secret).toBe('ton_sk_new000_SECRETVALUE');
  });

  test('create validates scopes and requires a name', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(galaxia('api-keys', 'create', 'x', '--scope', 'gateway,root'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Unknown scope root. Valid scopes: *, gateway, threads, machines, read, admin.');
    output.stderr = '';
    expect(await runCli(galaxia('api-keys', 'create'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia api-keys create <name>');
    expect(await runCli(galaxia('api-keys', 'create', 'x', '--expires-days', '0'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--expires-days must be a whole number 1..3650');
    expect(requests).toHaveLength(0);
  });

  test('revoke resolves prefix, name, or display prefix and enforces --yes rules', async () => {
    const ai = createTestRuntime(handler);
    expect(await runCli(galaxia('api-keys', 'revoke', 'ci', '--ai'), '/repo', ai.runtime)).toBe(1);
    expect(ai.output.stderr).toContain('Refusing to revoke API key key-ab12 without --yes');

    const yes = createTestRuntime(handler);
    expect(await runCli(galaxia('api-keys', 'revoke', 'ton_sk_ab99ff', '--yes'), '/repo', yes.runtime)).toBe(0);
    expect(yes.requests.at(-1)).toMatchObject({ method: 'DELETE', path: '/api/api-keys/key-ab99ff00' });
    expect(plain(yes.output.stdout)).toContain('Revoked API key key-ab99ff00.');

    const ambiguous = createTestRuntime(handler);
    expect(await runCli(galaxia('api-keys', 'revoke', 'key-ab', '--yes'), '/repo', ambiguous.runtime)).toBe(1);
    expect(ambiguous.output.stderr).toContain('Ambiguous API key "key-ab" matches 2');

    const tty = createTestRuntime(handler, { isTTY: true, confirm: async () => true });
    expect(await runCli(galaxia('keys', 'rm', 'key-ab12'), '/repo', tty.runtime)).toBe(0);
    expect(tty.requests.at(-1)?.path).toBe('/api/api-keys/key-ab12cd34');
  });

  test('401 suggests a token', async () => {
    const { runtime, output } = createTestRuntime(() => apiError(401, 'unauthorized', 'missing bearer token'));
    expect(await runCli(galaxia('api-keys'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Unauthorized: missing bearer token. Pass an API key with --token');
  });
});

describe('galaxia whoami', () => {
  test('prints principal, role, key, scopes; --json is raw', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(galaxia('whoami'), '/repo', runtime)).toBe(0);
    // whoami, then /api/auth/me for the GitHub login (404 on this fake → shown without it).
    expect(requests).toEqual([
      { method: 'GET', path: '/api/auth/whoami', query: '', body: undefined },
      { method: 'GET', path: '/api/auth/me', query: '', body: undefined },
    ]);
    expect(plain(output.stdout)).not.toContain('GitHub:');
    const text = plain(output.stdout);
    expect(text).toContain('Principal: user (admin)');
    expect(text).toContain('Workspace: default');
    expect(text).toContain('API key:   key-ab12cd34');
    expect(text).toContain('Scopes:    gateway, threads');

    output.stdout = '';
    expect(await runCli(galaxia('whoami', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toMatchObject({ kind: 'user', role: 'admin' });
  });

  test('local owner and missing API', async () => {
    const local = createTestRuntime(() => ({ body: { kind: 'local_owner', workspaceId: 'default', role: 'owner' } }));
    expect(await runCli(galaxia('whoami'), '/repo', local.runtime)).toBe(0);
    expect(plain(local.output.stdout)).toContain('Trusted loopback request');

    const missing = createTestRuntime(() => missingEndpoint());
    expect(await runCli(galaxia('whoami'), '/repo', missing.runtime)).toBe(1);
    expect(missing.output.stderr).toContain('This galaxia-server has no auth API');
  });
});
