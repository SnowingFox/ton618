import { describe, expect, test } from 'bun:test';
import type { Project } from '@ton618/core/protocol';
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

describe('ton projects folders (TON-194)', () => {
  test('create --folder a --folder b sends folders; the first is the primary', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/projects') return { status: 201, body: TWO };
      return { status: 404, body: { error: 'nope' } };
    });
    const code = await runCli(
      ['node', 'ton', 'projects', 'create', '--name', 'stack', '--folder', '/w/web', '--folder', '/w/api'],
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
    const args = ['node', 'ton', 'projects', 'create', '--name', 'big'];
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
    expect(await runCli(['node', 'ton', 'projects', 'folders', 'add', 'stack', '/w/docs'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'ton', 'projects', 'folders', 'set-primary', 'stack', 'api'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'ton', 'projects', 'folders', 'rm', 'stack', 'api'], '/repo', runtime)).toBe(0);
    // The primary can't be removed.
    expect(await runCli(['node', 'ton', 'projects', 'folders', 'rm', 'stack', 'web'], '/repo', runtime)).not.toBe(0);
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

describe('ton projects: Git address (TON-368)', () => {
  const setup = (answer: Project) =>
    createTestRuntime(({ method, path }) => {
      if (path === '/api/projects' && method === 'GET') return { body: [TWO] };
      if (path === '/api/projects' && method === 'POST') return { status: 201, body: answer };
      if (path === `/api/projects/${PROJ_ID}` && method === 'PATCH') return { body: answer };
      return { status: 404, body: { error: 'nope' } };
    });

  test('update --repo-url sets it, "none" and "" remove it, and without the flag it is not sent', async () => {
    const web = 'https://git.example.org/acme/web.git';
    for (const [args, sent, says] of [
      [['--repo-url', web], web, `repo=${web}`],
      [['--repo-url', 'none'], '', 'repo cleared'],
      [['--repo-url', ''], '', 'repo cleared'],
      [['--repo-url', '0'], '0', 'repo=0'], // a mistake, for the server to refuse
      [['--name', 'renamed'], undefined, 'Updated project'],
    ] as const) {
      const { runtime, output, requests } = setup({ ...TWO, repoUrl: sent || undefined });
      expect(await runCli(['node', 'ton', 'projects', 'update', 'stack', ...args], '/repo', runtime)).toBe(0);
      const body = requests.find((r) => r.method === 'PATCH')?.body as { repoUrl?: string };
      expect(body.repoUrl).toBe(sent as string);
      expect(stripAnsi(output.stdout)).toContain(says);
    }
  });

  test('create says why the cloud cannot use the project', async () => {
    const { runtime, output } = setup({
      ...TWO,
      gitCheck: { ok: false, status: 'no_remote', message: 'The folder has no Git remote.' },
    });
    expect(await runCli(['node', 'ton', 'projects', 'create', '--name', 'stack', '--cwd', '/w/web'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('Not available in the cloud: The folder has no Git remote.');
  });

  test('create says when only the person who adds it sees the project', async () => {
    const { runtime, output } = setup({
      ...TWO,
      onlyUserId: 'ada',
      gitCheck: { ok: false, status: 'no_remote', message: 'The folder has no Git remote.' },
    });
    expect(await runCli(['node', 'ton', 'projects', 'create', '--name', 'stack', '--cwd', '/w/web'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('Only you see it, and it runs only on its device: The folder has no Git remote.');
  });
});
