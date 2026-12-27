import { describe, expect, test } from 'bun:test';
import type { Project } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { formatProjectListText } from './projects';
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
      if (method === 'POST' && path === '/api/projects/scoped') return { status: 201, body: TWO };
      return { status: 404, body: { error: 'nope' } };
    });
    const code = await runCli(
      ['node', 'ton', 'projects', 'create', '--name', 'stack', '--folder', '/w/web', '--folder', '/w/api'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    const post = requests.find((r) => r.method === 'POST' && r.path === '/api/projects/scoped');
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
      if (path === '/api/projects/scoped' && method === 'POST') return { status: 201, body: answer };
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
      localFolder: true,
      gitCheck: { ok: false, status: 'no_remote', message: 'The folder has no Git remote.' },
    });
    expect(await runCli(['node', 'ton', 'projects', 'create', '--name', 'stack', '--cwd', '/w/web'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('Only you can open it, and it runs only on its computer: The folder has no Git remote.');
  });
});

// Where a project may run comes with it from the server (TON-369): the CLI refuses the same as the app.
describe('a place the project cannot run on', () => {
  const why = "stack runs only on its device until its Git address works. Check it again in the project's settings";
  const targets = [{ id: 'local-target', name: 'Mac', kind: 'local' }, { id: 'box', name: 'Linux', kind: 'ssh' }, { id: 'tgt-cloud-w', name: 'Cloud', kind: 'cloud' }];
  const machine = { id: '22222222-2222-4222-8222-222222222222', name: 'old', state: 'running', targetId: 'vm' };
  const run = async (args: string[], runsOn: Project['runsOn'] = { anyDevice: false, devices: ['local-target'], cloud: false, machines: false, why }) => {
    const stack: Project = { ...TWO, onlyUserId: 'u', runsOn };
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method !== 'GET') return { status: 201, body: { ...stack, title: 't', status: 'idle', harness: 'codex', members: [] } };
      if (path === '/api/projects') return { body: [stack] };
      if (path === `/api/projects/${PROJ_ID}`) return { body: stack };
      if (path === '/api/targets') return { body: targets };
      if (path === '/api/machines') return { body: [machine] };
      return { status: 404, body: { error: 'nope' } };
    });
    const code = await runCli(['node', 'ton', ...args], '/repo', runtime);
    return { code, said: output.stderr, sent: requests.filter((r) => r.method !== 'GET').length };
  };
  const everywhere = { anyDevice: true, cloud: true, machines: true };
  for (const [name, args] of Object.entries({
    'threads create': ['threads', 'create', '--project', 'stack', '--target', 'Linux', '-m', 'go'],
    'threads create --machine': ['threads', 'create', '--project', 'stack', '--machine', 'old', '-m', 'go'],
    'bots create': ['bots', 'create', '--name', 'Ops', '--project', 'stack', '--target', 'Linux'],
    'workstreams create': ['workstreams', 'create', '--name', 'Room', '--project', 'stack', '--target', 'cloud'],
    'projects update': ['projects', 'update', 'stack', '--target', 'Linux'],
    'projects folders add': ['projects', 'folders', 'add', 'stack', '/w/docs', '--target', 'Linux'],
  })) {
    test(name, async () => {
      expect(await run(args)).toEqual({ code: 1, said: expect.stringContaining(`${why}.`), sent: 0 });
      expect(await run(args, everywhere)).toMatchObject({ code: 0, sent: 1 });
    });
  }

  test('its own device, and an address given in the same request, are the server\'s to check', async () => {
    expect(await run(['threads', 'create', '--project', 'stack', '--target', 'Mac', '-m', 'go'])).toMatchObject({ code: 0, sent: 1 });
    expect(await run(['projects', 'update', 'stack', '--target', 'Linux', '--repo-url', 'https://github.com/acme/web.git'])).toMatchObject({ code: 0, sent: 1 });
  });
});

describe('ton projects create --personal | --workspace (TON-408)', () => {
  const create = async (...flags: string[]) => {
    const { runtime, output, requests } = createTestRuntime(({ method }) =>
      method === 'POST'
        ? { status: 201, body: { ...TWO, folders: undefined, onlyUserId: flags.includes('--workspace') ? undefined : 'u' } }
        : { status: 404, body: { error: 'nope' } }
    );
    const code = await runCli(['node', 'ton', 'projects', 'create', '--name', 'stack', '--cwd', '/w/web', ...flags], '/repo', runtime);
    const sent = requests.find((r) => r.method === 'POST')?.body as { scope?: string } | undefined;
    return { code, scope: sent?.scope, said: stripAnsi(output.stdout + output.stderr) };
  };

  test('personal is the default, and says so', async () => {
    for (const flags of [[], ['--personal']]) {
      const got = await create(...flags);
      expect(got).toMatchObject({ code: 0, scope: 'personal' });
      expect(got.said).toContain('Personal: only you can open it. Workspace admins see its name');
    }
  });

  // TH-2764's case: such a server leaves the scope out on the old route and shows the project to everyone.
  test('an older server creates nothing, whatever is asked', async () => {
    for (const flags of [[], ['--personal'], ['--workspace']]) {
      const { runtime, output, requests } = createTestRuntime(({ method, path }) =>
        method === 'POST' && path === '/api/projects' ? { status: 201, body: TWO } : new Response(null, { status: 405 })
      );
      const code = await runCli(['node', 'ton', 'projects', 'create', '--name', 'api', '--repo-url', 'https://github.com/open/tool.git', ...flags], '/repo', runtime);
      expect({ code, posts: requests.filter((r) => r.method === 'POST').map((r) => r.path) }).toEqual({ code: 1, posts: ['/api/projects/scoped'] });
      expect(stripAnsi(output.stderr)).toContain(flags.includes('--workspace') ? "doesn't know personal and workspace projects yet. Update it first." : "can't make personal projects yet. Update it first.");
    }
  });

  test('--workspace is for everyone', async () => {
    const got = await create('--workspace');
    expect(got).toMatchObject({ code: 0, scope: 'workspace' });
    expect(got.said).not.toContain('only you');
  });

  test('both at once is refused before anything is sent', async () => {
    expect(await create('--personal', '--workspace')).toMatchObject({ code: 1, scope: undefined, said: expect.stringContaining('not both') });
  });

  test('the list says which is which', () => {
    const text = formatProjectListText([TWO, { ...TWO, id: 'p2', name: 'notes', onlyUserId: 'u' }], false);
    expect(text).toMatch(/stack\s+workspace/);
    expect(text).toMatch(/notes\s+personal/);
  });
});
