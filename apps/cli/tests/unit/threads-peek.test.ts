import { describe, expect, test } from 'bun:test';
import type { ThreadActivity } from '@galaxia/core/protocol';
import { runCli } from '../../src/cli/app';
import {
  describeThreadState,
  formatThreadActivityText,
} from '../../src/commands/threads/peek';
import { createTestRuntime } from './helpers';

const NOW = new Date('2026-12-10T00:00:00.000Z');
const CREW_ID = '4d2f9a10-1111-4111-8111-111111111111';

export const ACTIVITY: ThreadActivity = {
  threadId: CREW_ID,
  code: 'TH-12',
  title: 'Thread activity endpoint',
  status: 'running',
  liveActive: true,
  role: 'crew',
  captainId: 'bot-0000-0000',
  captainCode: 'TH-3',
  harness: 'claude-code',
  branch: 'feat/peek',
  worktreePath: '/home/dev/wt/feat-peek',
  turnCount: 4,
  lastActivityAt: '2026-12-09T23:59:50Z',
  turn: {
    id: 'turn-4',
    index: 4,
    status: 'running',
    startedAt: '2026-12-09T23:57:55Z',
    elapsedMs: 125_000,
    prompt: 'Implement the activity endpoint and add tests',
    from: 'TH-3',
  },
  lastText: 'Handler done; writing the tests now.',
  steps: [
    { tool: 'Bash', summary: 'Bash: go vet ./...', status: 'completed' },
    { tool: 'Write', summary: 'Write: handlers_thread_activity.go', status: 'running' },
  ],
  todos: [
    { content: 'Write handler', status: 'completed' },
    { content: 'Write tests', status: 'in_progress' },
    { content: 'Open PR', status: 'pending' },
  ],
  tasks: [{ kind: 'subagent', title: 'Explore callers', status: 'running', activity: 'Grep: loadAccessibleThread' }],
  issues: [{ code: 'TON-7', title: 'Peer awareness', status: 'in_progress', assigned: true }],
  pr: { number: 42, url: 'https://github.com/example-org/demo/pull/42', state: 'open', isDraft: true },
};

describe('galaxia threads peek', () => {
  test('formatter prints a compact plain-text summary', () => {
    const text = formatThreadActivityText(ACTIVITY, false, NOW, '/home/dev');
    expect(text.split('\n')).toEqual([
      'TH-12 Thread activity endpoint  [running, turn 4 running 2m 5s]',
      'Where:   crew of TH-3 | branch feat/peek | worktree ~/wt/feat-peek',
      'Issue:   TON-7 (in_progress) Peer awareness',
      'PR:      #42 draft open https://github.com/example-org/demo/pull/42',
      'Asked:   Implement the activity endpoint and add tests (from TH-3)',
      'Said:    Handler done; writing the tests now.',
      'Recent steps (2):',
      '  - Bash: go vet ./...',
      '  - Write: handlers_thread_activity.go [running]',
      'Todos (1/3 done):',
      '  [x] Write handler',
      '  [~] Write tests',
      '  [ ] Open PR',
      'Background (1):',
      '  - subagent: Explore callers (Grep: loadAccessibleThread)',
    ]);
  });

  test('idle, waiting and empty threads', () => {
    const idle = formatThreadActivityText(
      {
        ...ACTIVITY,
        status: 'awaiting_approval',
        needsYou: true,
        liveActive: false,
        turn: { id: 't', index: 2, status: 'completed', elapsedMs: 4000, completedAt: '2026-12-09T23:50:00Z' },
        steps: [],
        todos: [],
        tasks: [],
        issues: [],
        pr: undefined,
        pending: [{ kind: 'approval', id: 'ap-1', summary: 'Bash: rm -rf build (destructive)' }],
      },
      false,
      NOW
    );
    expect(idle).toContain('[needs you (awaiting_approval), last turn completed in 4s 10m ago]');
    expect(idle).toContain('Waiting on the owner (1):\n  - approval ap-1: Bash: rm -rf build (destructive)');
    expect(idle).not.toContain('Recent steps');
    expect(idle).not.toContain('PR:');

    const empty = formatThreadActivityText(
      { threadId: CREW_ID, title: '', status: 'idle', liveActive: false, role: 'standalone', turnCount: 0 },
      false,
      NOW
    );
    expect(empty).toBe('4d2f9a10 untitled  [idle, no turns yet]\nWhere:   standalone');
    expect(describeThreadState('error', true)).toBe('error');
    expect(describeThreadState('idle')).toBe('idle');
  });

  test('passes codes to the server, resolves me, and prints --json raw', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ path }) => {
        if (path === '/api/threads/TH-12/activity' || path === `/api/threads/${CREW_ID}/activity`) {
          return { body: ACTIVITY };
        }
        return { status: 404, body: { code: 'not_found', error: 'thread not found' } };
      },
      { env: { GALAXIA_THREAD_ID: CREW_ID } }
    );
    expect(await runCli(['node', 'galaxia', 'threads', 'peek', 'th-12', '--ai'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('TH-12 Thread activity endpoint');
    expect(requests.map((r) => r.path)).toEqual(['/api/threads/TH-12/activity']);

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'th', 'peek', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).code).toBe('TH-12');
    expect(requests.at(-1)?.path).toBe(`/api/threads/${CREW_ID}/activity`);
  });

  test('unknown thread and missing argument give actionable errors', async () => {
    const { runtime, output } = createTestRuntime(() => ({
      status: 404,
      body: { code: 'not_found', error: 'thread not found' },
    }));
    expect(await runCli(['node', 'galaxia', 'threads', 'peek', 'TH-999'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Thread "TH-999" not found');
    expect(output.stderr).toContain('galaxia threads list');

    output.stderr = '';
    expect(await runCli(['node', 'galaxia', 'threads', 'peek'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia threads peek');
  });
});
