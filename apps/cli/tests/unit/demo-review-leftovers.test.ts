import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { keepStringFlagValues } from '../../src/cli/args';
import { ALL_MACHINES, MACHINE_A, galaxia } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const THREAD = '5e1f5e1f-0000-4000-8000-000000000001';

/** Leftovers from the 2026-12-12 demo review: TON-23 (all-digit flag values) and TON-25 (--json exit codes). */
describe('all-digit flag values (TON-23)', () => {
  const declared = [
    { names: ['captain'], rawName: '--captain <id>' },
    { names: ['thread'], rawName: '--thread <id>' },
    { names: ['limit'], rawName: '--limit <n>' },
    { names: ['step'], rawName: '--step <spec>' },
    { names: ['json'], rawName: '--json', isBoolean: true },
    { names: ['q', 'query'], rawName: '-q, --query <text>' },
  ];

  test('id-like flags keep the exact text, numeric flags stay numbers', () => {
    const options: Record<string, unknown> = { captain: 54060114, thread: 123456, limit: 5, json: true, step: [1, 'b'], q: 7, query: 7 };
    keepStringFlagValues(
      ['threads', 'list', '--captain', '54060114', '--thread=00123456', '--limit', '5', '--json', '--step', '1', '--step', 'b', '-q', '007'],
      declared,
      options
    );
    expect(options).toEqual({ captain: '54060114', thread: '00123456', limit: 5, json: true, step: ['1', 'b'], q: '007', query: '007' });
  });

  test('values after -- and string values are left alone', () => {
    const options: Record<string, unknown> = { captain: 'abc', '--': ['--thread', '42'] };
    keepStringFlagValues(['x', '--captain', 'abc', '--', '--thread', '42'], declared, options);
    expect(options).toEqual({ captain: 'abc', '--': ['--thread', '42'] });
  });

  test('galaxia commands accept an all-digit --captain / --thread / --bot without crashing', async () => {
    // Bots whose short ids are all digits; the second one would lose its leading zeros as a number.
    const captains = [
      { id: '54060114-0000-4000-8000-000000000001', name: 'digits' },
      { id: '00123456-0000-4000-8000-000000000002', name: 'zeros' },
    ];
    const { runtime, output, requests } = createTestRuntime(({ path }) => {
      if (path === '/api/captains') return { body: captains };
      if (path === '/api/threads') return { body: [] };
      if (path === '/api/flows') return { body: [] };
      return { status: 404, body: { code: 'not_found', error: `unexpected ${path}` } };
    });

    expect(await runCli(galaxia('threads', 'list', '--captain', '00123456', '--json'), '/repo', runtime)).toBe(0);
    expect(requests.some((r) => r.path === '/api/threads' && r.query.includes(`captainId=${captains[1]!.id}`))).toBe(true);

    expect(await runCli(galaxia('flows', 'list', '--captain', '54060114', '--json'), '/repo', runtime)).toBe(0);
    expect(output.stderr).not.toContain('is not a function');
  });
});

describe('--json keeps failure exit codes (TON-25)', () => {
  const browser = (loadError?: string) =>
    createTestRuntime(
      (req) => {
        const nav = { tabId: 'tnew0004', threadId: THREAD, url: 'https://nope.test/', title: '', loading: false, createdAt: '2026-12-10T00:01:00.000Z', ...(loadError ? { loadError } : {}) };
        if (req.method === 'GET' && req.path === '/api/browser/tabs') return { body: [nav] };
        if (req.method === 'POST' && req.path === '/api/browser/tabs') return { status: 201, body: nav };
        if (req.method === 'POST' && /\/api\/browser\/tabs\/[^/]+\/exec$/.test(req.path)) return { body: nav };
        return { status: 404, body: { error: `unexpected ${req.method} ${req.path}` } };
      },
      { env: { GALAXIA_THREAD_ID: THREAD } }
    );

  test('browser open and goto exit 1 when the page failed to load', async () => {
    for (const sub of ['open', 'goto']) {
      const failed = browser('net::ERR_NAME_NOT_RESOLVED');
      expect(await runCli(galaxia('browser', sub, 'https://nope.test', '--json'), '/repo', failed.runtime)).toBe(1);
      expect((JSON.parse(failed.output.stdout) as { loadError?: string }).loadError).toBe('net::ERR_NAME_NOT_RESOLVED');

      const ok = browser();
      expect(await runCli(galaxia('browser', sub, 'https://example.com', '--json'), '/repo', ok.runtime)).toBe(0);
    }
  });

  test('machines checkpoint --json exits 1 when the checkpoint failed', async () => {
    const failed = { id: 'ckpt-bad0bad0', machineId: MACHINE_A, kind: 'portable', generation: 2, reason: 'manual', sizeBytes: 0, fileCount: 0, status: 'failed', error: 'disk full', createdAt: '2026-12-10T00:00:00Z' };
    const { runtime, output } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/machines') return { body: ALL_MACHINES };
      if (method === 'POST' && path === `/api/machines/${MACHINE_A}/checkpoint`) return { body: failed };
      return { status: 404, body: { code: 'not_found', error: 'not found' } };
    });
    expect(await runCli(galaxia('machines', 'checkpoint', 'api-box', '--json'), '/repo', runtime)).toBe(1);
    expect((JSON.parse(output.stdout) as { status: string }).status).toBe('failed');
  });

  test('auth login --json prints the sign-in link to stderr while it waits', async () => {
    let tick = 0;
    const { runtime, output } = createTestRuntime(
      ({ path }) => {
        if (path === '/api/auth/providers') return { body: { github: true, appSlug: 'galaxia-ab12cd', localMode: true } };
        if (path === '/api/auth/me') return { body: { kind: 'local_owner', workspaceId: 'default', userId: 'local-owner' } };
        return { status: 404, body: {} };
      },
      {
        // Jump the clock past the wait deadline so the poll gives up right after printing.
        now: () => new Date((tick += 60 * 60 * 1000)),
        openUrl: async () => false,
      }
    );
    expect(await runCli(galaxia('auth', 'login', '--json', '--no-open'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Open this URL to sign in with GitHub:');
    expect(output.stderr).toContain('/api/auth/github/login');
    expect(output.stdout).toBe('');
  });
});
