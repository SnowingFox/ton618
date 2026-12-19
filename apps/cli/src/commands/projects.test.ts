import { describe, expect, test } from 'bun:test';
import type { Project } from '@galaxia/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';

const PROJ_ID = '11111111-1111-4111-8111-111111111111';

const project = (folders: Project['folders']): Project => ({
  id: PROJ_ID,
  name: 'stack',
  targetId: 'local-target',
  cwd: '/w/web',
  createdAt: '',
  updatedAt: '',
  locations: [{ targetId: 'local-target', path: '/w/web', primary: true }],
  folders,
});

const TWO = project([
  { id: 'pf-1', name: 'web', primary: true, paths: [{ targetId: 'local-target', path: '/w/web' }] },
  { id: 'f-api', name: 'api', primary: false, paths: [{ targetId: 'local-target', path: '/w/api' }] },
]);

describe('galaxia projects folders (TON-194)', () => {
  test('create --folder a --folder b sends folders; the first is the primary', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/projects') return { status: 201, body: TWO };
      return { status: 404, body: { error: 'nope' } };
    });
    const code = await runCli(
      ['node', 'galaxia', 'projects', 'create', '--name', 'stack', '--folder', '/w/web', '--folder', '/w/api'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    const post = requests.find((r) => r.method === 'POST' && r.path === '/api/projects');
    expect(post?.body).toMatchObject({ name: 'stack', cwd: '/w/web', folders: ['/w/web', '/w/api'], targetId: 'local-target' });
    const plain = stripAnsi(output.stdout);
    expect(plain).toContain('stack: 2 of 10 folders');
    expect(plain).toContain('1. web  (primary, thread working directory)');
    expect(plain).toContain('2. api');
  });

  test('create refuses more than 10 folders before calling the server', async () => {
    const { runtime, requests } = createTestRuntime(() => ({ status: 500 }));
    const args = ['node', 'galaxia', 'projects', 'create', '--name', 'big'];
    for (let i = 0; i < 11; i++) args.push('--folder', `/w/f${i}`);
    expect(await runCli(args, '/repo', runtime)).not.toBe(0);
    expect(requests.some((r) => r.method === 'POST')).toBe(false);
  });

  test('folders add / remove / set-primary resolve the folder by name', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (path === '/api/projects' && method === 'GET') return { body: [TWO] };
      if (path === `/api/projects/${PROJ_ID}` && method === 'GET') return { body: TWO };
      if (path.startsWith(`/api/projects/${PROJ_ID}/folders`)) return { body: TWO };
      return { status: 404, body: { error: 'nope' } };
    });
    expect(await runCli(['node', 'galaxia', 'projects', 'folders', 'add', 'stack', '/w/docs'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'galaxia', 'projects', 'folders', 'set-primary', 'stack', 'api'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'galaxia', 'projects', 'folders', 'rm', 'stack', 'api'], '/repo', runtime)).toBe(0);
    // The primary can't be removed.
    expect(await runCli(['node', 'galaxia', 'projects', 'folders', 'rm', 'stack', 'web'], '/repo', runtime)).not.toBe(0);
    const calls = requests.filter((r) => r.method !== 'GET').map((r) => `${r.method} ${r.path}`);
    expect(calls).toEqual([
      `POST /api/projects/${PROJ_ID}/folders`,
      `POST /api/projects/${PROJ_ID}/folders/f-api/primary`,
      `DELETE /api/projects/${PROJ_ID}/folders/f-api`,
    ]);
    expect(requests.find((r) => r.method === 'POST' && r.path.endsWith('/folders'))?.body).toEqual({
      targetId: 'local-target',
      folders: [{ path: '/w/docs' }],
    });
    expect(stripAnsi(output.stdout)).toContain('stack: 2 of 10 folders');
  });
});
