import type { ChatBlock, ThreadDetail } from '@ton618/core/protocol';
import { describe, expect, test } from 'bun:test';
import { runCli } from '../../cli/app';
import { createTestRuntime } from '../../../tests/unit/helpers';

const ID = '2e12067d-0000-4000-8000-000000000001';
const thread = { id: ID, code: 'TH-7', title: 'Long chat', status: 'idle', harness: 'claude-code', targetId: 't' };
const text = (n: number) => ({ id: `b${n}`, turnId: `turn-${n}`, seq: n * 10, kind: 'text', content: `Answer ${n}` });
const question = { id: 'q', turnId: 'turn-1', seq: 1, kind: 'question', questionId: 'q-1', status: 'pending', questions: [{ id: 'a', prompt: 'Which account?', options: [] }] };
const task = { id: 't', turnId: 'turn-2', seq: 2, kind: 'task', task: { taskId: 'shell-1', kind: 'shell', title: 'Dev server', status: 'running' } };

/** A thread of 100 turns, answered the way the server does; `old` = one that doesn't know `includeOpen`. */
function server(old = false, openBlocks: unknown[] = [question, task]) {
  const all = Array.from({ length: 100 }, (_, i) => i + 1);
  const asked: string[] = [];
  const made = createTestRuntime(({ path, query: q }) => {
    if (path === '/api/threads') return { body: [thread] };
    if (path === `/api/threads/${ID}/git`) return { status: 404, body: {} };
    if (path !== `/api/threads/${ID}`) return { status: 404, body: { error: 'not found' } };
    asked.push(q.toString());
    const limit = Number(q.get('limitTurns') ?? 0);
    const shown = limit ? all.slice(-limit) : all;
    const blocks = [...(limit ? [] : [question, task]), ...shown.map(text)] as unknown as ChatBlock[];
    const open = q.get('includeOpen') && !old ? { openBlocks, totalBlocks: 102, totalTasks: 1 } : {};
    const turns = shown.map((n) => ({ id: `turn-${n}`, threadId: ID, turnIndex: n, userMessage: `Go ${n}`, status: 'completed' }));
    return { body: { thread, turns, blocks, latestSeq: 1000, totalTurns: 100, hasMoreTurns: shown.length < 100, ...open } as unknown as ThreadDetail };
  });
  return { ...made, asked };
}
const ton = (s: ReturnType<typeof server>, ...args: string[]) => runCli(['node', 'ton', ...args], '/repo', s.runtime);

describe('commands on a long thread ask for its last turns (TON-540)', () => {
  test('show names what is left out, and what waits or runs in older turns', async () => {
    const s = server();
    expect(await ton(s, 'threads', 'show', ID)).toBe(0);
    expect(s.asked).toHaveLength(1);
    expect(s.asked[0]).toContain('limitTurns=20');
    for (const part of ['turns=100  blocks=102', 'the last 20 of 100; all with --full', 'Which account?', 'Dev server', '1 active / 1 total', 'Answer 100', '12/20 key blocks of these turns']) {
      expect(s.output.stdout).toContain(part);
    }
  });

  test('show draws no empty table when only older turns had tasks', async () => {
    const s = server(false, []);
    expect(await ton(s, 'threads', 'show', ID)).toBe(0);
    expect(s.output.stdout).toContain('Tasks (0 active / 1 total; all with ton tasks list --thread 2e12067d --all):');
    expect(s.output.stdout).not.toContain('TASK_ID');
  });

  test('show reads all turns for --full, for more blocks than the last turns have, and for --json', async () => {
    for (const args of [['--full'], ['--tail', '50'], ['--json']]) {
      const s = server();
      expect(await ton(s, 'threads', 'show', ID, ...args)).toBe(0);
      expect(s.asked.at(-1)).not.toContain('limitTurns');
      expect(s.output.stdout).toContain('Answer 51');
    }
  });

  test('watch, whoami and tasks', async () => {
    const watch = server();
    expect(await ton(watch, 'threads', 'watch', ID, '--json')).toBe(0);
    expect(JSON.parse(watch.output.stdout)).toMatchObject({ turnsCount: 100, blocksCount: 102, lastTextPreview: 'Answer 100' });
    const whoami = server();
    expect(await ton(whoami, 'threads', 'whoami', ID)).toBe(0);
    const tasks = server();
    expect(await ton(tasks, 'tasks', 'list', '--thread', ID, '--json')).toBe(0);
    expect(JSON.parse(tasks.output.stdout)).toMatchObject([{ taskId: 'shell-1', threadId: ID }]);
    for (const s of [watch, whoami, tasks]) expect(s.asked.every((q) => q.includes('limitTurns='))).toBe(true);
  });

  test('watch finds the last text in an older turn', async () => {
    const pages: string[] = [];
    const turn = (n: number) => ({ id: `turn-${n}`, threadId: ID, turnIndex: n, userMessage: 'Go', status: 'failed' });
    const { runtime, output } = createTestRuntime(({ path, query: q }) => {
      if (path === '/api/threads') return { body: [thread] };
      if (path === `/api/threads/${ID}`) return { body: { thread, turns: [turn(94)], blocks: [], latestSeq: 9, totalTurns: 100, totalBlocks: 2, hasMoreTurns: true, oldestTurnIndex: 94 } };
      const before = Number(q.get('beforeTurnIndex'));
      pages.push(`${before}`);
      return { body: { turns: [turn(before - 50)], blocks: before === 44 ? [text(1)] : [], totalTurns: 100, hasMoreTurns: before !== 44, oldestTurnIndex: before - 50 } };
    });
    expect(await runCli(['node', 'ton', 'threads', 'watch', ID, '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toMatchObject({ lastTextPreview: 'Answer 1' });
    expect(pages).toEqual(['94', '44']);
  });

  test('pictures: true, false and no choice are three requests', async () => {
    const s = server();
    const client = s.runtime.createClient({});
    for (const compactAttachments of [true, false, undefined]) await client.getThread(ID, undefined, { compactAttachments });
    expect(s.asked.map((q) => new URLSearchParams(q).get('compactAttachments'))).toEqual(['1', '0', null]);
  });

  test('a server that does not know what older turns hold is asked for all of them', async () => {
    const s = server(true);
    expect(await ton(s, 'tasks', 'list', '--thread', ID, '--json')).toBe(0);
    expect(s.asked).toHaveLength(2);
    expect(JSON.parse(s.output.stdout)).toMatchObject([{ taskId: 'shell-1' }]);
  });
});
