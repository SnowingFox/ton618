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

  test('parseAnswerPairs supports single and repeated keys', () => {
    expect(parseAnswerPairs(['a=1', 'b=two', 'a=2'])).toEqual({
      a: ['1', '2'],
      b: 'two',
    });
  });
});
