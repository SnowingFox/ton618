import { describe, expect, test } from 'bun:test';
import type { Thread, ThreadDetail } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { parseAnswerPairs } from '../../src/commands/threads/interact';
import { createTestRuntime } from './helpers';

const THREAD_A: Thread = {
  id: '2e12067d-b6d8-424c-82b2-b5ca3e835288',
  targetId: 'local-target',
  cwd: '/repo',
  branch: 'main',
  title: 'Reinstall Cage',
  harness: 'claude-code',
  modelKey: 'claude-opus-5-5',
  routeId: 'magpie',
  effort: 'high',
  permissionMode: 'bypassPermissions',
  status: 'awaiting_question',
  captainId: 'cap-1111-1111-1111-111111111111',
  totalCostUsd: 0.25,
  lastActivityAt: '2026-12-09T23:50:00.000Z',
  createdAt: '2026-12-09T22:00:00.000Z',
  updatedAt: '2026-12-09T23:50:00.000Z',
};

const THREAD_DETAIL_A: ThreadDetail = {
  thread: THREAD_A,
  liveActive: false,
  latestSeq: 12,
  turns: [
    {
      id: 'turn-1',
      threadId: THREAD_A.id,
      turnIndex: 1,
      userMessage: 'Reinstall cage',
      harness: 'claude-code',
      modelKey: 'claude-opus-5-5',
      routeId: 'magpie',
      status: 'running',
      startedAt: '2026-12-09T23:45:00.000Z',
    },
  ],
  blocks: [
    {
      id: 'blk-1',
      turnId: 'turn-1',
      seq: 1,
      kind: 'text',
      content: 'Inventory complete. Need your decision on password handling.',
    },
    {
      id: 'blk-2',
      turnId: 'turn-1',
      seq: 2,
      kind: 'question',
      questionId: 'q-99',
      status: 'pending',
      questions: [
        {
          id: 'acct',
          prompt: 'How should we set up the account?',
          options: [{ label: 'Manual' }, { label: 'Generate' }],
        },
      ],
    },
  ],
};

describe('threads command group', () => {
  test('`ton threads show <prefix>` resolves short UUID prefix and renders pending question', async () => {
    const { runtime, output } = createTestRuntime(({ path }) => {
      if (path === '/api/threads') {
        return { body: [THREAD_A] };
      }
      if (path === `/api/threads/${THREAD_A.id}`) {
        return { body: THREAD_DETAIL_A };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    const code = await runCli(['node', 'ton', 'th', 'show', '2e12067d'], '/repo', runtime);
    expect(code).toBe(0);
    expect(output.stdout).toContain('Reinstall Cage');
    expect(output.stdout).toContain('Pending Interactions:');
    expect(output.stdout).toContain('[question] id=q-99');
    expect(output.stdout).toContain('How should we set up the account?');
    expect(output.stdout).toContain('ton threads answer 2e12067d q-99');
  });

  test('`ton threads create --crew` attaches $TON618_CAPTAIN_ID and sends initialMessage', async () => {
    const { runtime, requests, output } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'POST' && path === '/api/threads') {
          const input = body as Record<string, unknown>;
          return {
            status: 201,
            body: {
              ...THREAD_A,
              id: '99999999-9999-9999-9999-999999999999',
              title: String(input.title ?? 'New Thread'),
              captainId: String(input.captainId ?? ''),
              status: 'running',
            },
          };
        }
        return { status: 404, body: { error: 'not found' } };
      },
      { env: { TON618_CAPTAIN_ID: 'cap-1111-1111-1111-111111111111' } }
    );

    const code = await runCli(
      [
        'node',
        'ton',
        'threads',
        'create',
        '--crew',
        '--title',
        'Audit tests',
        '--harness',
        'codex',
        '-m',
        'Run test suite',
      ],
      '/repo',
      runtime
    );

    expect(code).toBe(0);
    expect(output.stdout).toContain('Created thread 99999999-9999-9999-9999-999999999999');
    expect(requests[0]?.body).toMatchObject({
      title: 'Audit tests',
      harness: 'codex',
      captainId: 'cap-1111-1111-1111-111111111111',
      initialMessage: 'Run test suite',
    });
  });

  test('`ton threads create --crew` without --project leaves the project to the server', async () => {
    const { runtime, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'POST' && path === '/api/threads') {
          const input = body as Record<string, unknown>;
          return { status: 201, body: { ...THREAD_A, captainId: String(input.captainId ?? '') } };
        }
        return { status: 404, body: { error: 'not found' } };
      },
      { env: { TON618_BOT_ID: 'b0b-1111-1111-1111-111111111111', TON618_PROJECT_ID: 'p-skills' } }
    );

    expect(await runCli(['node', 'ton', 'threads', 'create', '--crew', '--project', '', '-m', 'go'], '/repo', runtime)).toBe(0);
    expect(requests).toHaveLength(1);
    const body = requests[0]?.body as Record<string, unknown>;
    expect(body.captainId).toBe('b0b-1111-1111-1111-111111111111');
    expect('projectId' in body).toBe(false);
  });

  test('`ton threads create --outcome` names the outcome this crew works for (TON-185)', async () => {
    const { runtime, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/threads') return { status: 201, body: THREAD_A };
        return { status: 404, body: { error: 'not found' } };
      },
      { env: { TON618_BOT_ID: 'b0b-1111-1111-1111-111111111111' } }
    );
    expect(await runCli(['node', 'ton', 'threads', 'create', '--crew', '--project', '', '--outcome', '3', '-m', 'measure CI'], '/repo', runtime)).toBe(0);
    expect((requests[0]?.body as Record<string, unknown>).outcomeId).toBe('OC-3');
    expect(await runCli(['node', 'ton', 'threads', 'create', '--crew', '--project', '', '-m', 'other work'], '/repo', runtime)).toBe(0);
    expect('outcomeId' in (requests[1]?.body as Record<string, unknown>)).toBe(false);
  });

  test('`ton threads create` forwards --base, --issue, and --machine and prints thread code', async () => {
    const ISSUE_UUID = 'aaaa1111-0000-4000-8000-000000000012';
    const MACHINE_UUID = 'dddd4444-0000-4000-8000-000000000001';
    const { runtime, requests, output } = createTestRuntime(({ method, path, body }) => {
      if (method === 'GET' && path === '/api/issues/TON-12') {
        return {
          body: {
            issue: { id: ISSUE_UUID, code: 'TON-12', number: 12, title: 'Auth', status: 'todo', priority: 'high', createdAt: '', updatedAt: '' },
            links: [],
            comments: [],
            subIssues: [],
          },
        };
      }
      if (method === 'GET' && path === '/api/machines') {
        return {
          body: [{ id: MACHINE_UUID, name: 'devbox-1', state: 'active', size: 'medium', provider: 'docker', generation: 1 }],
        };
      }
      if (method === 'POST' && path === '/api/threads') {
        const input = body as Record<string, unknown>;
        return {
          status: 201,
          body: {
            ...THREAD_A,
            id: '88888888-8888-4888-8888-888888888888',
            code: 'TH-12',
            title: String(input.title ?? 'New Thread'),
            status: 'idle',
          },
        };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    const code = await runCli(
      [
        'node',
        'ton',
        'threads',
        'create',
        '--title',
        'Build auth',
        '--branch',
        'feat/auth',
        '--base',
        'release/v2',
        '--worktree',
        '--issue',
        'TON-12',
        '--machine',
        'devbox-1',
      ],
      '/repo',
      runtime
    );

    expect(code).toBe(0);
    expect(output.stdout).toContain('Created thread 88888888-8888-4888-8888-888888888888 (88888888)');
    expect(output.stdout).toContain('code=TH-12');
    const post = requests.find((r) => r.method === 'POST' && r.path === '/api/threads');
    expect(post?.body).toMatchObject({
      title: 'Build auth',
      branch: 'feat/auth',
      baseBranch: 'release/v2',
      createWorktree: true,
      issueId: ISSUE_UUID,
      machineId: MACHINE_UUID,
    });
  });

  test('send, steer, cancel, approve, answer, and plan dispatch correct endpoints', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/threads') {
        return { body: [THREAD_A] };
      }
      if (method === 'POST' && path === `/api/threads/${THREAD_A.id}/turns`) {
        return {
          status: 201,
          body: {
            id: 'turn-2',
            threadId: THREAD_A.id,
            userMessage: 'go',
            harness: 'claude-code',
            modelKey: 'claude-opus-5-5',
            routeId: 'magpie',
            status: 'running',
            startedAt: '2026-12-10T00:00:00Z',
          },
        };
      }
      if (method === 'POST') {
        return { status: 204 };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    expect(await runCli(['node', 'ton', 'threads', 'send', '2e12067d', 'go', 'now'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'ton', 'threads', 'steer', '2e12067d', 'focus', 'backend'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'ton', 'threads', 'cancel', '2e12067d'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'ton', 'threads', 'approve', '2e12067d', 'ap-1', 'approve'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'ton', 'threads', 'answer', '2e12067d', 'q-99', '--answer', 'acct=Manual'], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'ton', 'threads', 'plan', '2e12067d', 'pl-1', 'request_changes', '--feedback', 'add tests'], '/repo', runtime)).toBe(0);

    const postPaths = requests.filter((r) => r.method === 'POST').map((r) => r.path);
    expect(postPaths).toEqual([
      `/api/threads/${THREAD_A.id}/turns`,
      `/api/threads/${THREAD_A.id}/steer`,
      `/api/threads/${THREAD_A.id}/cancel`,
      `/api/threads/${THREAD_A.id}/approvals/ap-1/decide`,
      `/api/threads/${THREAD_A.id}/questions/q-99/answer`,
      `/api/threads/${THREAD_A.id}/plans/pl-1/decide`,
    ]);
  });

  test('send and steer say when a message waits for the running turn', async () => {
    const { runtime, output } = createTestRuntime(({ method, path }) => {
      if (path === '/api/threads') return { body: [THREAD_A] };
      return method === 'POST' ? { status: 202, body: { queued: { id: 'qm-1', message: 'go' } } } : { status: 404, body: {} };
    });
    for (const verb of ['send', 'steer']) {
      output.stdout = '';
      expect(await runCli(['node', 'ton', 'threads', verb, '2e12067d', 'go'], '/repo', runtime)).toBe(0);
      expect(output.stdout).toContain('Queued on thread 2e12067d');
      expect(output.stdout).toContain('id=qm-1');
    }
  });

  test('refuses non-interactive delete without --yes', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/threads' ? { body: [THREAD_A] } : { status: 204 }
    );
    const code = await runCli(['node', 'ton', 'threads', 'delete', '2e12067d'], '/repo', runtime);
    expect(code).toBe(1);
    expect(output.stderr).toContain('without --yes');
  });

  test('`ton threads watch` polls until thread leaves running state', async () => {
    let polls = 0;
    const { runtime, output } = createTestRuntime(({ path }) => {
      if (path === '/api/threads') return { body: [THREAD_A] };
      if (path === `/api/threads/${THREAD_A.id}`) {
        polls += 1;
        return {
          body: {
            ...THREAD_DETAIL_A,
            liveActive: polls < 2,
            thread: { ...THREAD_A, status: polls < 2 ? 'running' : 'idle' },
          },
        };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    const code = await runCli(
      ['node', 'ton', 'threads', 'watch', '2e12067d', '--interval', '1', '--json'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(polls).toBe(2);
    expect(JSON.parse(output.stdout)).toMatchObject({
      timedOut: false,
      status: 'idle',
    });
  });

  test('`ton threads list` shows BRANCH and WORKTREE columns', async () => {
    const inWorktree: Thread = {
      ...THREAD_A,
      id: '44444444-4444-4444-4444-444444444444',
      title: 'Login worker',
      branch: 'feat/login',
      worktreePath: '/home/dev/.ton618/worktrees/repo/wt-login',
    };
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/threads'
        ? { body: [THREAD_A, inWorktree] }
        : { status: 404, body: { error: 'not found' } }
    );
    expect(await runCli(['node', 'ton', 'threads', 'list'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toMatch(/MODEL\s+BRANCH\s+WORKTREE\s+ROLE/);
    expect(output.stdout).toMatch(/Reinstall Cage\s+claude-code\s+claude-opus-5-5\s+main\s+-\s+crew:/);
    expect(output.stdout).toMatch(/Login worker\s+claude-code\s+claude-opus-5-5\s+feat\/login\s+wt-login\s+crew:/);
  });

  test('`ton threads whoami` reads $TON618_THREAD_ID and prints identity + location', async () => {
    const self: Thread = {
      ...THREAD_A,
      projectId: 'proj-1',
      branch: 'feat/login',
      worktreePath: '/home/dev/wt-login',
      status: 'running',
    };
    const { runtime, output, requests } = createTestRuntime(
      ({ path }) => {
        if (path === `/api/threads/${THREAD_A.id}`) {
          return { body: { ...THREAD_DETAIL_A, thread: self } };
        }
        if (path === `/api/threads/${THREAD_A.id}/git`) {
          return {
            body: {
              threadId: THREAD_A.id,
              targetId: 'local-target',
              projectId: 'proj-1',
              cwd: '/repo',
              worktreePath: '/home/dev/wt-login',
              effectiveCwd: '/home/dev/wt-login',
              branch: 'feat/login',
              head: { cwd: '/home/dev/wt-login', isRepo: true, branch: 'feat/login', isWorktree: true },
            },
          };
        }
        return { status: 404, body: { error: 'not found' } };
      },
      {
        env: {
          TON618_THREAD_ID: THREAD_A.id,
          TON618_CAPTAIN_ID: 'cap-1111-1111-1111-111111111111',
        },
      }
    );

    expect(await runCli(['node', 'ton', 'threads', 'whoami'], '/repo', runtime)).toBe(0);
    expect(requests.every((r) => r.path.startsWith(`/api/threads/${THREAD_A.id}`))).toBe(true);
    const out = output.stdout;
    expect(out).toContain(`Thread:        ${THREAD_A.id}`);
    expect(out).toContain('Title:         Reinstall Cage');
    expect(out).toContain('Status:        running');
    expect(out).toContain('Role:          crew');
    expect(out).toContain('Harness:       claude-code (claude-opus-5-5)');
    expect(out).toContain('Target:        local-target');
    expect(out).toContain('Project:       proj-1');
    expect(out).toContain('Cwd:           /repo');
    expect(out).toContain('Branch:        feat/login');
    expect(out).toContain('Worktree:      /home/dev/wt-login');
    expect(out).toContain('Effective cwd: /home/dev/wt-login');
    expect(out).toContain('Captain:       cap-1111-1111-1111-111111111111');

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'th', 'whoami', '--json'], '/repo', runtime)).toBe(0);
    const parsed = JSON.parse(output.stdout);
    expect(parsed.thread.id).toBe(THREAD_A.id);
    expect(parsed.git.effectiveCwd).toBe('/home/dev/wt-login');
    expect(parsed.captainId).toBe('cap-1111-1111-1111-111111111111');
  });

  test('`ton threads whoami` errors clearly outside a ton618 thread', async () => {
    const { runtime, output } = createTestRuntime(
      () => ({ status: 404, body: { error: 'not found' } }),
      { env: { TON618_CAPTAIN_ID: 'cap-1111-1111-1111-111111111111' } }
    );
    expect(await runCli(['node', 'ton', 'threads', 'whoami'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Not inside a ton618 thread');
  });

  test('`ton threads git <id|me>` prints branch, cwd, worktree, dirty state', async () => {
    const git = {
      threadId: THREAD_A.id,
      targetId: 'local-target',
      cwd: '/repo',
      effectiveCwd: '/repo',
      branch: 'main',
      head: { cwd: '/repo', isRepo: true, repoRoot: '/repo', branch: 'main' },
      status: { dirty: false, files: 0, staged: 0, untracked: 0, upstream: 'origin/main', ahead: 0, behind: 3 },
    };
    const { runtime, output, requests } = createTestRuntime(
      ({ path }) => {
        if (path === '/api/threads') return { body: [THREAD_A] };
        if (path === `/api/threads/${THREAD_A.id}/git`) return { body: git };
        return { status: 404, body: { error: 'not found' } };
      },
      { env: { TON618_THREAD_ID: THREAD_A.id } }
    );

    expect(await runCli(['node', 'ton', 'threads', 'git', 'me'], '/repo', runtime)).toBe(0);
    expect(requests.map((r) => r.path)).toEqual([`/api/threads/${THREAD_A.id}/git`]);
    expect(output.stdout).toContain('Branch:     main');
    expect(output.stdout).toContain('Cwd:        /repo');
    expect(output.stdout).toContain('Worktree:   no');
    expect(output.stdout).toContain('Dirty:      no');
    expect(output.stdout).toContain('Sync:       ahead 0, behind 3 (origin/main)');

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'threads', 'git', '2e12067d', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(git);
  });

  test('parseAnswerPairs supports single and repeated keys', () => {
    expect(parseAnswerPairs(['a=1', 'b=two', 'a=2'])).toEqual({
      a: ['1', '2'],
      b: 'two',
    });
  });
});
