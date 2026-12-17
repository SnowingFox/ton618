import { describe, expect, test } from 'bun:test';
import type {
  Thread,
  ThreadGitInfo,
  ThreadWorktreeResult,
  WorktreeList,
} from '@galaxia/core/protocol';
import { buildCli, runCli } from '../../src/cli/app';
import { renderHelp } from '../../src/cli/help';
import { resolveLocalHead } from '../../src/commands/worktree';
import {
  createGalaxiaCommandRuntime,
  resolveThreadId,
  type RunGit,
} from '../../src/runtime';
import { stripAnsi } from '../../src/ui/format';
import { createTestRuntime } from './helpers';

const SELF_ID = '5e1f5e1f-0000-4000-8000-000000000001';
const PEER_ID = '7ee77ee7-0000-4000-8000-000000000002';
const CAPTAIN_ID = 'cafecafe-0000-4000-8000-000000000003';
const REPO = '/home/dev/repo';
const WT_LOGIN = '/home/dev/.galaxia/worktrees/repo/wt-login';

const baseThread = (patch: Partial<Thread>): Thread => ({
  id: SELF_ID,
  targetId: 'local-target',
  cwd: REPO,
  title: 'Self',
  harness: 'claude-code',
  modelKey: 'claude-opus-5-5',
  routeId: 'magpie',
  effort: 'high',
  status: 'running',
  lastActivityAt: '2026-12-09T23:50:00.000Z',
  createdAt: '2026-12-09T22:00:00.000Z',
  updatedAt: '2026-12-09T23:50:00.000Z',
  ...patch,
});

const SELF_THREAD = baseThread({
  projectId: 'proj-1',
  branch: 'main',
  captainId: CAPTAIN_ID,
});
const PEER_THREAD = baseThread({
  id: PEER_ID,
  title: 'Login worker',
  branch: 'feat/login',
  worktreePath: WT_LOGIN,
});

const WORKTREES: WorktreeList = {
  isRepo: true,
  mainWorktree: REPO,
  worktrees: [
    { path: REPO, head: 'aaaaaaa1111111', branch: 'main', isMain: true },
    { path: WT_LOGIN, head: 'bbbbbbb2222222', branch: 'feat/login' },
    { path: '/home/dev/scratch', head: 'ccccccc3333333', detached: true, prunable: true },
  ],
};

const SELF_GIT: ThreadGitInfo = {
  threadId: SELF_ID,
  targetId: 'local-target',
  projectId: 'proj-1',
  cwd: REPO,
  effectiveCwd: REPO,
  branch: 'main',
  head: {
    cwd: REPO,
    isRepo: true,
    repoRoot: REPO,
    worktreeRoot: REPO,
    branch: 'main',
    head: 'aaaaaaa1111111',
  },
  status: { dirty: true, files: 3, staged: 1, untracked: 1, ahead: 2, behind: 0, upstream: 'origin/main' },
};

const env = { GALAXIA_THREAD_ID: SELF_ID, GALAXIA_CAPTAIN_ID: CAPTAIN_ID, HOME: '/home/dev' };

const notFound = { status: 404, body: { error: 'not found' } };

describe('galaxia worktree', () => {
  test('list shows branches, flags, and peer threads per worktree', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === `/api/threads/${SELF_ID}/git`) return { body: SELF_GIT };
      if (path === '/api/targets/local-target/worktrees') return { body: WORKTREES };
      if (path === '/api/threads') return { body: [SELF_THREAD, PEER_THREAD] };
      return notFound;
    }, { env });

    expect(await runCli(['node', 'galaxia', 'wt', 'list'], '/repo', runtime)).toBe(0);
    const out = output.stdout;
    expect(out).toContain('Worktrees (3) in ~/repo:');
    expect(out).toMatch(/BRANCH\s+PATH\s+HEAD\s+FLAGS\s+THREADS/);
    expect(out).toMatch(/main\s+~\/repo\s+aaaaaaa\s+current,main\s+Self \(you\)/);
    expect(out).toMatch(/feat\/login\s+~\/\.galaxia\/worktrees\/repo\/wt-login\s+bbbbbbb\s+-\s+Login worker/);
    expect(out).toMatch(/\(detached\)\s+~\/scratch\s+ccccccc\s+prunable\s+-/);

    const wtReq = requests.find((r) => r.path === '/api/targets/local-target/worktrees');
    expect(new URLSearchParams(wtReq?.query).get('cwd')).toBe(REPO);
    const listReq = requests.find((r) => r.path === '/api/threads');
    expect(new URLSearchParams(listReq?.query).get('targetId')).toBe('local-target');
  });

  test('list on a plain folder prints a note and exits 0; --json prints the object', async () => {
    const plain: WorktreeList = { isRepo: false, worktrees: [] };
    const { runtime, output } = createTestRuntime(({ path }) => {
      if (path === '/api/targets') return { body: [{ id: 'local-target', name: 'Local', kind: 'local', status: 'online', isDefault: true }] };
      if (path === '/api/targets/local-target/worktrees') return { body: plain };
      return notFound;
    });

    expect(
      await runCli(['node', 'galaxia', 'worktree', 'list', '--target', 'local-target', '--cwd', '/srv/notes'], '/repo', runtime)
    ).toBe(0);
    expect(output.stdout).toContain('Not a git repository (plain folder): /srv/notes');

    output.stdout = '';
    expect(
      await runCli(['node', 'galaxia', 'wt', 'ls', '--target', 'local-target', '--cwd', '/srv/notes', '--json'], '/repo', runtime)
    ).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(plain);
  });

  test('list resolves --project to its target and cwd', async () => {
    const { runtime, requests } = createTestRuntime(({ path }) => {
      if (path === '/api/projects') return { body: [{ id: 'proj-1', name: 'Repo', slug: 'repo', targetId: 'devbox', cwd: '/data/repo', createdAt: '', updatedAt: '' }] };
      if (path === '/api/projects/proj-1') return { body: { id: 'proj-1', name: 'Repo', slug: 'repo', targetId: 'devbox', cwd: '/data/repo', createdAt: '', updatedAt: '' } };
      if (path === '/api/targets/devbox/worktrees') return { body: { ...WORKTREES, worktrees: [] } };
      if (path === '/api/threads') return { body: [] };
      return notFound;
    });
    expect(await runCli(['node', 'galaxia', 'wt', 'list', '--project', 'repo'], '/repo', runtime)).toBe(0);
    const req = requests.find((r) => r.path === '/api/targets/devbox/worktrees');
    expect(new URLSearchParams(req?.query).get('cwd')).toBe('/data/repo');
  });

  test('errors clearly without any context', async () => {
    const { runtime, output } = createTestRuntime(() => notFound);
    expect(await runCli(['node', 'galaxia', 'wt', 'list'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No worktree context');
    expect(output.stderr).toContain('$GALAXIA_THREAD_ID');
  });

  test('current inside a thread prints thread git info', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === `/api/threads/${SELF_ID}/git` ? { body: SELF_GIT } : notFound,
    { env });

    expect(await runCli(['node', 'galaxia', 'wt', 'current'], '/repo', runtime)).toBe(0);
    const out = output.stdout;
    expect(out).toContain(`Thread:     ${SELF_ID}`);
    expect(out).toContain('Cwd:        ~/repo');
    expect(out).toContain('Branch:     main');
    expect(out).toContain('Worktree:   no');
    expect(out).toContain('Repo root:  ~/repo');
    expect(out).toContain('Dirty:      yes (3 files, 1 staged, 1 untracked)');
    expect(out).toContain('Sync:       ahead 2, behind 0 (origin/main)');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'wt', 'current', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(SELF_GIT);
  });

  test('current outside a thread resolves $PWD with local git (linked worktree)', async () => {
    const calls: Array<{ args: string[]; cwd: string }> = [];
    const runGit: RunGit = async (args, cwd) => {
      calls.push({ args, cwd });
      if (args[0] === 'rev-parse' && args[1] === '--is-inside-work-tree') {
        return {
          stdout: `true\n${WT_LOGIN}\n${REPO}/.git\n${REPO}/.git/worktrees/wt-login\napps/cli/\n`,
          stderr: '',
          exitCode: 0,
        };
      }
      if (args[0] === 'symbolic-ref') return { stdout: 'feat/login\n', stderr: '', exitCode: 0 };
      return { stdout: 'bbbbbbb2222222\n', stderr: '', exitCode: 0 };
    };
    const { runtime, output, requests } = createTestRuntime(() => notFound, {
      runGit,
      env: { HOME: '/home/dev' },
    });

    expect(await runCli(['node', 'galaxia', 'wt', 'current', '--json'], `${WT_LOGIN}/apps/cli`, runtime)).toBe(0);
    expect(requests).toHaveLength(0);
    expect(calls.every((c) => c.cwd === `${WT_LOGIN}/apps/cli`)).toBe(true);
    expect(JSON.parse(output.stdout)).toEqual({
      cwd: `${WT_LOGIN}/apps/cli`,
      isRepo: true,
      repoRoot: REPO,
      worktreeRoot: WT_LOGIN,
      commonDir: `${REPO}/.git`,
      gitDir: `${REPO}/.git/worktrees/wt-login`,
      prefix: 'apps/cli',
      branch: 'feat/login',
      head: 'bbbbbbb2222222',
      detached: false,
      isWorktree: true,
    });

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'wt', 'current'], `${WT_LOGIN}/apps/cli`, runtime)).toBe(0);
    expect(output.stdout).toContain('Branch:     feat/login');
    expect(output.stdout).toContain('Worktree:   yes (~/.galaxia/worktrees/repo/wt-login)');
    expect(output.stdout).toContain('Repo root:  ~/repo');
  });

  test('resolveLocalHead: relative git dirs, detached HEAD, and plain folders', async () => {
    const primary: RunGit = async (args) => {
      if (args[1] === '--is-inside-work-tree') {
        return { stdout: `true\n${REPO}\n../.git\n${REPO}/.git\napps/\n`, stderr: '', exitCode: 0 };
      }
      if (args[0] === 'symbolic-ref') return { stdout: '', stderr: '', exitCode: 1 };
      return { stdout: 'abc123\n', stderr: '', exitCode: 0 };
    };
    const head = await resolveLocalHead(primary, `${REPO}/apps`);
    expect(head).toMatchObject({
      isRepo: true,
      repoRoot: REPO,
      worktreeRoot: REPO,
      commonDir: `${REPO}/.git`,
      gitDir: `${REPO}/.git`,
      prefix: 'apps',
      detached: true,
      isWorktree: false,
      head: 'abc123',
    });
    expect(head.branch).toBeUndefined();

    const plain: RunGit = async () => ({ stdout: '', stderr: 'fatal: not a git repository', exitCode: 128 });
    expect(await resolveLocalHead(plain, '/tmp')).toEqual({ cwd: '/tmp', isRepo: false });
  });

  test('create inside a thread moves the thread via POST /api/threads/{id}/worktree', async () => {
    const result: ThreadWorktreeResult = {
      thread: { ...SELF_THREAD, branch: 'feat/x', worktreePath: '/home/dev/.galaxia/worktrees/repo/wt-x' },
      mode: 'worktree',
      worktree: { path: '/home/dev/.galaxia/worktrees/repo/wt-x', branch: 'feat/x', head: 'ddd' },
      created: true,
    };
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === `/api/threads/${SELF_ID}/worktree`) return { body: result };
      return notFound;
    }, { env });

    expect(
      await runCli(['node', 'galaxia', 'wt', 'create', 'feat/x', '--base', 'main', '--new'], '/repo', runtime)
    ).toBe(0);
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({
      method: 'POST',
      path: `/api/threads/${SELF_ID}/worktree`,
      body: { branch: 'feat/x', base: 'main', newBranch: true, mode: 'worktree' },
    });
    expect(output.stdout).toContain('Created worktree /home/dev/.galaxia/worktrees/repo/wt-x (branch feat/x)');
    expect(output.stdout).toContain(`Thread ${SELF_ID.slice(0, 8)} now runs in /home/dev/.galaxia/worktrees/repo/wt-x (branch feat/x).`);
    expect(output.stdout).toContain('cd /home/dev/.galaxia/worktrees/repo/wt-x');
    expect(output.stdout).toContain('next turn starts there automatically');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'wt', 'create', '--branch', 'feat/x', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(result);
    expect(requests[1]?.body).toEqual({ branch: 'feat/x', mode: 'worktree' });
  });

  test('create --no-switch only adds the worktree via POST /api/targets/{id}/worktrees', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === `/api/threads/${SELF_ID}/git`) return { body: SELF_GIT };
      if (method === 'POST' && path === '/api/targets/local-target/worktrees') {
        return { body: { path: '/home/dev/.galaxia/worktrees/repo/wt-y', branch: 'feat/y', head: 'eee' } };
      }
      return notFound;
    }, { env });

    expect(await runCli(['node', 'galaxia', 'wt', 'create', 'feat/y', '--no-switch'], '/repo', runtime)).toBe(0);
    const post = requests.find((r) => r.method === 'POST');
    expect(post).toMatchObject({
      path: '/api/targets/local-target/worktrees',
      body: { cwd: REPO, branch: 'feat/y' },
    });
    expect(requests.some((r) => r.path.endsWith('/worktree'))).toBe(false);
    expect(output.stdout).toContain('Worktree ready: /home/dev/.galaxia/worktrees/repo/wt-y (branch feat/y)');
    expect(output.stdout).toContain('was not moved (--no-switch)');
  });

  test('create without a thread uses --target/--cwd', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (path === '/api/targets') return { body: [{ id: 'devbox', name: 'Devbox', kind: 'ssh', status: 'online' }] };
      if (method === 'POST' && path === '/api/targets/devbox/worktrees') return { body: { path: '/data/wt-z', branch: 'feat/z' } };
      return notFound;
    });
    expect(
      await runCli(['node', 'galaxia', 'wt', 'create', 'feat/z', '--target', 'Devbox', '--cwd', '/data/repo', '--base', '1234567'], '/repo', runtime)
    ).toBe(0);
    expect(requests.find((r) => r.method === 'POST')?.body).toEqual({
      cwd: '/data/repo',
      branch: 'feat/z',
      base: '1234567',
    });
  });

  test('switch uses mode checkout and reports re-pointing vs in-place switch', async () => {
    let effective = REPO;
    const { runtime, output, requests } = createTestRuntime(({ method, path, body }) => {
      if (method === 'GET' && path === `/api/threads/${SELF_ID}/git`) {
        return { body: { ...SELF_GIT, effectiveCwd: effective } };
      }
      if (method === 'POST' && path === `/api/threads/${SELF_ID}/worktree`) {
        const branch = (body as { branch: string }).branch;
        const res: ThreadWorktreeResult =
          branch === 'feat/login'
            ? { thread: { ...SELF_THREAD, branch, worktreePath: WT_LOGIN }, mode: 'checkout', worktree: WORKTREES.worktrees[1] }
            : { thread: { ...SELF_THREAD, branch }, mode: 'checkout', head: { cwd: REPO, isRepo: true, branch } };
        return { body: res };
      }
      return notFound;
    }, { env });

    expect(await runCli(['node', 'galaxia', 'wt', 'switch', 'feat/login'], '/repo', runtime)).toBe(0);
    expect(requests.find((r) => r.method === 'POST')?.body).toEqual({ branch: 'feat/login', mode: 'checkout' });
    expect(output.stdout).toContain(`Branch feat/login already lives in worktree ${WT_LOGIN}; re-pointed thread ${SELF_ID.slice(0, 8)} there (was ${REPO}).`);
    expect(output.stdout).toContain(`cd ${WT_LOGIN}`);

    output.stdout = '';
    effective = REPO;
    expect(await runCli(['node', 'galaxia', 'wt', 'switch', 'fix/typo', '--new', '--base', 'main'], '/repo', runtime)).toBe(0);
    expect(requests.filter((r) => r.method === 'POST')[1]?.body).toEqual({
      branch: 'fix/typo',
      base: 'main',
      newBranch: true,
      mode: 'checkout',
    });
    expect(output.stdout).toContain(`Switched ${REPO} to branch fix/typo in place`);
  });

  test('switch requires a thread context', async () => {
    const { runtime, output } = createTestRuntime(() => notFound);
    expect(
      await runCli(['node', 'galaxia', 'wt', 'switch', 'main', '--target', 'local-target', '--cwd', REPO], '/repo', runtime)
    ).toBe(1);
    expect(output.stderr).toContain('moves a thread');
  });

  test('rm matches by path, basename, or branch; refuses main; sends DELETE body', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (path === '/api/targets') return { body: [{ id: 'local-target', name: 'Local', kind: 'local', status: 'online', isDefault: true }] };
      if (method === 'GET' && path === '/api/targets/local-target/worktrees') return { body: WORKTREES };
      if (method === 'DELETE' && path === '/api/targets/local-target/worktrees') return { status: 204 };
      return notFound;
    });
    const ctx = ['--target', 'local-target', '--cwd', REPO];

    expect(await runCli(['node', 'galaxia', 'wt', 'rm', WT_LOGIN, ...ctx], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain(`Removed worktree ${WT_LOGIN} (branch feat/login kept)`);

    expect(await runCli(['node', 'galaxia', 'wt', 'rm', 'feat/login', '--force', ...ctx], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'galaxia', 'wt', 'rm', 'scratch', ...ctx], '/repo', runtime)).toBe(0);

    const deletes = requests.filter((r) => r.method === 'DELETE');
    expect(deletes.map((r) => r.body)).toEqual([
      { cwd: REPO, path: WT_LOGIN },
      { cwd: REPO, path: WT_LOGIN, force: true },
      { cwd: REPO, path: '/home/dev/scratch' },
    ]);

    output.stderr = '';
    expect(await runCli(['node', 'galaxia', 'wt', 'rm', 'main', ...ctx], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain(`Refusing to remove the main worktree ${REPO}`);

    output.stderr = '';
    expect(await runCli(['node', 'galaxia', 'wt', 'rm', 'nope', ...ctx], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No worktree matches "nope"');
    expect(requests.filter((r) => r.method === 'DELETE')).toHaveLength(3);
  });

  test('rm refuses the worktree the thread itself runs in', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (path === `/api/threads/${SELF_ID}/git`) {
        return { body: { ...SELF_GIT, worktreePath: WT_LOGIN, effectiveCwd: WT_LOGIN } };
      }
      if (method === 'GET' && path === '/api/targets/local-target/worktrees') return { body: WORKTREES };
      return { status: 204 };
    }, { env });
    expect(await runCli(['node', 'galaxia', 'wt', 'rm', 'feat/login'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('move it first');
    expect(requests.some((r) => r.method === 'DELETE')).toBe(false);
  });

  test('help resolves the wt / worktrees aliases', () => {
    const cli = buildCli(createGalaxiaCommandRuntime('/repo', { env: {} }));
    for (const name of ['wt', 'worktree', 'worktrees']) {
      const help = stripAnsi(renderHelp(cli, name));
      expect(help).toContain('galaxia worktree');
      expect(help).toContain('worktree create <branch>');
      expect(help).toContain('Aliases: "wt", "worktrees"');
    }
    const root = stripAnsi(renderHelp(cli));
    expect(root).toContain('worktree list');
    expect(root).toContain('galaxia help worktree');
  });
});

describe('resolveThreadId("me")', () => {
  test('prefers $GALAXIA_THREAD_ID over $GALAXIA_CAPTAIN_ID, then falls back', async () => {
    const both = createTestRuntime(() => notFound, {
      env: { GALAXIA_THREAD_ID: SELF_ID, GALAXIA_CAPTAIN_ID: CAPTAIN_ID },
    });
    const client = both.runtime.createClient();
    expect(await resolveThreadId(client, 'me', both.runtime)).toBe(SELF_ID);

    const captainOnly = createTestRuntime(() => notFound, {
      env: { GALAXIA_CAPTAIN_ID: CAPTAIN_ID },
    });
    expect(await resolveThreadId(client, 'me', captainOnly.runtime)).toBe(CAPTAIN_ID);
    expect(
      await resolveThreadId(client, 'me', captainOnly.runtime, { captain: 'cap-flag' })
    ).toBe('cap-flag');

    const none = createTestRuntime(() => notFound);
    await expect(resolveThreadId(client, 'me', none.runtime)).rejects.toThrow(
      /\$GALAXIA_THREAD_ID/
    );
  });
});
