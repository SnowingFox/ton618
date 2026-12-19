import { afterAll, beforeAll, describe, expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { Environment, EnvironmentSpec, Prebuild } from '@galaxia/core/protocol';
import { runCli } from '../../src/cli/app';
import { parseSetupJson } from '../../src/commands/env';
import { apiError, missingEndpoint, plain, galaxia } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const PROJECT = 'proj-1111-aaaa';
const ENV_ID = 'env-5555';

const spec: EnvironmentSpec = {
  format_version: 1,
  size: 'medium',
  repositories: [
    {
      url: 'https://github.com/acme/api.git',
      branch: 'main',
      scripts: { initialize: 'npm ci', refresh: 'npm ci' },
    },
  ],
  startup: [{ name: 'db', command: 'docker compose up -d db', port: 5432 }],
  commands: [{ name: 'test', command: 'npm test' }],
  env: { NODE_ENV: 'development' },
  prebuild: { enabled: true },
};

const prebuild = (over: Partial<Prebuild> = {}): Prebuild => ({
  id: 'pb-0a0a0a0a',
  environmentId: ENV_ID,
  envVersion: 3,
  buildKey: 'k',
  provider: 'docker',
  sizeTier: '64',
  status: 'ready',
  isCurrent: true,
  trigger: 'manual',
  durationMs: 95_000,
  createdAt: '2026-12-09T23:00:00Z',
  completedAt: '2026-12-09T23:01:35Z',
  ...over,
});

const environment: Environment = {
  id: ENV_ID,
  workspaceId: 'default',
  projectId: PROJECT,
  name: 'api',
  currentVersion: 3,
  prebuildEnabled: true,
  source: 'app',
  spec,
  currentPrebuild: prebuild(),
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-09T23:00:00Z',
};

const projects = [
  { id: PROJECT, name: 'api', targetId: 'local-target', cwd: '/w/api', createdAt: '', updatedAt: '' },
  { id: 'proj-2222-bbbb', name: 'web', targetId: 'local-target', cwd: '/w/web', createdAt: '', updatedAt: '' },
];

type Req = { method: string; path: string; body?: unknown };

const makeHandler =
  (over: (req: Req) => { status?: number; body?: unknown } | undefined = () => undefined) =>
  (req: Req & { query: URLSearchParams }) => {
    const hit = over(req);
    if (hit) return hit;
    const { method, path } = req;
    if (path === '/api/projects') return { body: projects };
    if (path === `/api/projects/${PROJECT}/environment`) {
      if (method === 'GET') return { body: environment };
      if (method === 'PUT') return { body: { ...environment, currentVersion: 4, spec: (req.body as { spec: EnvironmentSpec }).spec } };
    }
    if (path === `/api/environments/${ENV_ID}/versions`) {
      return {
        body: [
          { environmentId: ENV_ID, version: 3, spec, author: 'owner', note: 'add db', createdAt: '2026-12-09T23:00:00Z' },
          { environmentId: ENV_ID, version: 2, spec: { ...spec, repositories: [] }, author: 'owner', createdAt: '2026-12-08T00:00:00Z' },
        ],
      };
    }
    if (method === 'POST' && path === `/api/environments/${ENV_ID}/rollback`) {
      return { body: { ...environment, currentVersion: 4 } };
    }
    if (method === 'POST' && path === `/api/environments/${ENV_ID}/sync-repo`) {
      return { body: { ...environment, currentVersion: 4, source: 'repo' } };
    }
    if (path === `/api/environments/${ENV_ID}/prebuilds`) {
      if (method === 'POST') return { body: prebuild({ id: 'pb-new00001', status: 'queued', isCurrent: false, durationMs: 0 }) };
      return { body: [prebuild(), prebuild({ id: 'pb-0b0b0b0b', status: 'failed', isCurrent: false, error: 'npm ci exited 1' })] };
    }
    if (path === '/api/prebuilds/pb-0b0b0b0b') {
      return { body: prebuild({ id: 'pb-0b0b0b0b', status: 'failed', isCurrent: false, log: 'cloning\nnpm ci\nERR! 1\n', error: 'npm ci exited 1' }) };
    }
    return { status: 404, body: { code: 'not_found', error: 'not found' } };
  };

let dir = '';
beforeAll(() => {
  dir = mkdtempSync(join(tmpdir(), 'ton-env-test-'));
});
afterAll(() => {
  rmSync(dir, { recursive: true, force: true });
});

describe('galaxia env', () => {
  test('show uses $GALAXIA_PROJECT_ID and renders the spec summary', async () => {
    const { runtime, output, requests } = createTestRuntime(makeHandler(), {
      env: { GALAXIA_PROJECT_ID: PROJECT },
    });
    expect(await runCli(galaxia('env'), '/repo', runtime)).toBe(0);
    expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual([`GET /api/projects/${PROJECT}/environment`]);
    const text = plain(output.stdout);
    expect(text).toContain(`Environment api ${ENV_ID}`);
    expect(text).toContain('version:   v3   source: app');
    expect(text).toContain('prebuild:  enabled   current: pb-0a0a0 ready (v3, 58m ago)');
    expect(text).toMatch(/https:\/\/github\.com\/acme\/api\.git\s+main\s+-\s+initialize,refresh/);
    expect(text).toContain('db: docker compose up -d db  (port 5432)');
    expect(text).toContain('Env vars (1): NODE_ENV');

    output.stdout = '';
    expect(await runCli(galaxia('env', 'show', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(environment);
  });

  test('--project accepts a name; several projects without one is an error', async () => {
    const named = createTestRuntime(makeHandler());
    expect(await runCli(galaxia('env', 'show', '--project', 'api'), '/repo', named.runtime)).toBe(0);
    expect(named.requests.at(-1)?.path).toBe(`/api/projects/${PROJECT}/environment`);

    const ambiguous = createTestRuntime(makeHandler());
    expect(await runCli(galaxia('env', 'show'), '/repo', ambiguous.runtime)).toBe(1);
    expect(ambiguous.output.stderr).toContain('Several projects exist; pick one with --project <id|name>: api (proj-111), web (proj-222)');

    const single = createTestRuntime(
      makeHandler(({ path }) => (path === '/api/projects' ? { body: [projects[0]] } : undefined))
    );
    expect(await runCli(galaxia('env', 'show'), '/repo', single.runtime)).toBe(0);
    expect(single.requests.at(-1)?.path).toBe(`/api/projects/${PROJECT}/environment`);
  });

  test('edit validates setup.json and PUTs {spec, note}', async () => {
    const file = join(dir, 'setup.json');
    writeFileSync(file, JSON.stringify(spec));
    const { runtime, output, requests } = createTestRuntime(makeHandler(), {
      env: { GALAXIA_PROJECT_ID: PROJECT },
    });
    expect(await runCli(galaxia('env', 'edit', '--file', file, '--note', 'add db'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'PUT',
      path: `/api/projects/${PROJECT}/environment`,
      body: { spec, note: 'add db' },
    });
    expect(plain(output.stdout)).toContain('Saved environment api as v4 (1 repo). A prebuild for this version starts');
  });

  test('edit refuses invalid JSON and invalid specs without calling the API', async () => {
    const bad = join(dir, 'bad.json');
    writeFileSync(bad, '{ "format_version": 1, ');
    const invalid = join(dir, 'invalid.json');
    writeFileSync(
      invalid,
      JSON.stringify({ format_version: 2, repositories: [{ branch: 'main' }], startup: [{ name: 'x' }], prebuild: { enabled: 'yes' } })
    );
    const { runtime, output, requests } = createTestRuntime(makeHandler(), {
      env: { GALAXIA_PROJECT_ID: PROJECT },
    });

    expect(await runCli(galaxia('env', 'edit', '--file', bad), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain(`${bad} is not valid JSON`);

    output.stderr = '';
    expect(await runCli(galaxia('env', 'edit', '--file', invalid), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('is not a valid setup.json:');
    expect(output.stderr).toContain('- format_version must be 1 (got 2)');
    expect(output.stderr).toContain('- repositories[0].url is required');
    expect(output.stderr).toContain('- startup[0].command is required');
    expect(output.stderr).toContain('- prebuild.enabled must be true or false');

    output.stderr = '';
    expect(await runCli(galaxia('env', 'edit', '--file', join(dir, 'missing.json')), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Cannot read');

    output.stderr = '';
    expect(await runCli(galaxia('env', 'edit'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia env edit --file <setup.json>');
    expect(requests).toHaveLength(0);
  });

  test('parseSetupJson accepts `galaxia env show --json` output and defaults prebuild', () => {
    expect(parseSetupJson(JSON.stringify(environment), 'env.json')).toEqual(spec);
    expect(parseSetupJson('{"format_version":1,"repositories":[]}', 'x')).toEqual({
      format_version: 1,
      repositories: [],
      prebuild: { enabled: false },
    });
  });

  test('export writes setup.json format to --out, or stdout', async () => {
    const out = join(dir, 'nested', '.galaxia', 'setup.json');
    const { runtime, output } = createTestRuntime(makeHandler(), { env: { GALAXIA_PROJECT_ID: PROJECT } });
    expect(await runCli(galaxia('env', 'export', '--out', out), '/repo', runtime)).toBe(0);
    expect(readFileSync(out, 'utf-8')).toBe(`${JSON.stringify(spec, null, 2)}\n`);
    expect(plain(output.stdout)).toContain(`Wrote environment api v3 to ${out}.`);

    output.stdout = '';
    expect(await runCli(galaxia('env', 'export'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(spec);
  });

  test('versions, rollback, and sync', async () => {
    const { runtime, output, requests } = createTestRuntime(makeHandler(), { env: { GALAXIA_PROJECT_ID: PROJECT } });
    expect(await runCli(galaxia('env', 'versions'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toMatch(/v3 \*\s+owner\s+1\s+1h ago\s+add db/);
    expect(text).toMatch(/v2\s+owner\s+0\s+2d ago/);

    expect(await runCli(galaxia('env', 'rollback', 'v2'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: `/api/environments/${ENV_ID}/rollback`,
      body: { version: 2 },
    });
    expect(plain(output.stdout)).toContain('Rolled environment api back to the v2 spec; it is now v4.');

    output.stderr = '';
    expect(await runCli(galaxia('env', 'rollback', 'latest'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('version must be a whole number >= 1 (got "latest")');

    expect(await runCli(galaxia('env', 'sync'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: `/api/environments/${ENV_ID}/sync-repo` });
    expect(plain(output.stdout)).toContain('Synced environment api from .galaxia/setup.json: v3 -> v4.');
  });

  test('prebuild --test posts {test:true}; --wait polls to completion', async () => {
    const statuses: Prebuild['status'][] = ['building', 'ready'];
    const { runtime, output, requests } = createTestRuntime(
      makeHandler(({ path }) =>
        path === '/api/prebuilds/pb-new00001'
          ? { body: prebuild({ id: 'pb-new00001', status: statuses.shift()!, isCurrent: true }) }
          : undefined
      ),
      { env: { GALAXIA_PROJECT_ID: PROJECT } }
    );
    expect(await runCli(galaxia('env', 'prebuild', '--test'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: `/api/environments/${ENV_ID}/prebuilds`,
      body: { test: true },
    });
    expect(plain(output.stdout)).toContain('Started test prebuild pb-new00001');

    output.stdout = '';
    expect(await runCli(galaxia('env', 'prebuild', '--wait', '--ai'), '/repo', runtime)).toBe(0);
    expect(requests.find((r) => r.method === 'POST' && (r.body as { test?: boolean }).test === false)).toBeDefined();
    expect(plain(output.stdout).trim().split('\n')).toEqual([
      'Prebuild pb-new00: queued',
      'Prebuild pb-new00: building',
      'Prebuild pb-new00: ready',
      'Prebuild pb-new00 ready in 1m 35s (now current).',
    ]);
  });

  test('prebuild --wait exits 1 and prints the log tail when the build fails', async () => {
    const { runtime, output } = createTestRuntime(
      makeHandler(({ path }) =>
        path === '/api/prebuilds/pb-new00001'
          ? { body: prebuild({ id: 'pb-new00001', status: 'failed', log: 'step 1\nstep 2\nboom\n', error: 'exit 1' }) }
          : undefined
      ),
      { env: { GALAXIA_PROJECT_ID: PROJECT } }
    );
    expect(await runCli(galaxia('env', 'prebuild', '--wait'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Prebuild pb-new00 failed: exit 1.');
    expect(output.stderr).toContain('Last log lines:\nstep 1\nstep 2\nboom');
    expect(output.stderr).toContain('galaxia env prebuild-log pb-new00');
  });

  test('prebuilds lists builds; prebuild-log resolves a prefix and prints the log', async () => {
    const { runtime, output, requests } = createTestRuntime(makeHandler(), { env: { GALAXIA_PROJECT_ID: PROJECT } });
    expect(await runCli(galaxia('env', 'prebuilds'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toMatch(/pb-0a0a0\s+ready\s+yes\s+v3\s+manual\s+docker\s+64\s+1m 35s/);
    expect(text).toMatch(/pb-0b0b0\s+failed\s+v3/);

    output.stdout = '';
    expect(await runCli(galaxia('env', 'prebuild-log', 'pb-0b'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.path).toBe('/api/prebuilds/pb-0b0b0b0b');
    expect(plain(output.stdout)).toBe('# prebuild pb-0b0b0b0b  failed  v3  1m 35s  error: npm ci exited 1\ncloning\nnpm ci\nERR! 1\n');
  });

  test('errors: no projects, missing API, 404 project', async () => {
    const none = createTestRuntime(makeHandler(({ path }) => (path === '/api/projects' ? { body: [] } : undefined)));
    expect(await runCli(galaxia('env'), '/repo', none.runtime)).toBe(1);
    expect(none.output.stderr).toContain('No projects yet. Create one with `galaxia projects create` first.');

    const missing = createTestRuntime(() => missingEndpoint(), { env: { GALAXIA_PROJECT_ID: PROJECT } });
    expect(await runCli(galaxia('env'), '/repo', missing.runtime)).toBe(1);
    expect(missing.output.stderr).toContain('This galaxia-server has no environments API');

    const gone = createTestRuntime(() => apiError(404, 'not_found', 'project not found'), {
      env: { GALAXIA_PROJECT_ID: 'nope' },
    });
    expect(await runCli(galaxia('env'), '/repo', gone.runtime)).toBe(1);
    expect(gone.output.stderr).toContain('Environment not found: project not found.');
  });
});
