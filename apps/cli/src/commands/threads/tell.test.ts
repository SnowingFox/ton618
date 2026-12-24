import { describe, expect, test } from 'bun:test';
import { runCli } from '../../cli/app';
import { stripAnsi } from '../../ui/format';
import { createTestRuntime } from '../../../tests/unit/helpers';

const SELF_ID = '33333333-3333-4333-8333-333333333333';
const TARGET_ID = '44444444-4444-4444-8444-444444444444';
const notFound = { status: 404, body: { error: 'not found' } };

describe('ton threads tell', () => {
  test('posts to /messages as the calling thread and reports a started turn', async () => {
    const ctx = createTestRuntime(
      ({ method, path }) =>
        method === 'POST' && path === `/api/threads/${TARGET_ID}/messages`
          ? {
              status: 201,
              body: {
                id: 'turn-1',
                threadId: TARGET_ID,
                userMessage: '[message from TH-9 "crew"]\nready for review',
                harness: 'claude-code',
                modelKey: '',
                routeId: '',
                status: 'running',
                startedAt: '2026-12-13T00:00:00Z',
              },
            }
          : notFound,
      { env: { TON618_THREAD_ID: SELF_ID } }
    );
    expect(
      await runCli(['node', 'ton', 'threads', 'tell', TARGET_ID, 'ready', 'for', 'review'], '/repo', ctx.runtime)
    ).toBe(0);
    const req = ctx.requests.find((r) => r.path === `/api/threads/${TARGET_ID}/messages`);
    expect(req?.method).toBe('POST');
    expect(req?.body).toEqual({ message: 'ready for review' });
    expect(stripAnsi(ctx.output.stdout)).toContain('started turn turn-1');
  });

  test('--done says that the whole job is finished', async () => {
    const ctx = createTestRuntime(
      ({ path }) =>
        path === `/api/threads/${TARGET_ID}/messages`
          ? { status: 202, body: { steered: true, steerId: 's-1', turnId: 'turn-7', status: 'queued' } }
          : notFound,
      { env: { TON618_THREAD_ID: SELF_ID } }
    );
    expect(await runCli(['node', 'ton', 'threads', 'tell', TARGET_ID, '--done', 'PR is ready'], '/repo', ctx.runtime)).toBe(0);
    expect(ctx.requests.find((r) => r.path.endsWith('/messages'))?.body).toEqual({ message: 'PR is ready', done: true });
  });

  test('--no-reply and --now', async () => {
    const saved = (waits: string) => ({ status: 202, body: { queued: { id: 'q-1', threadId: TARGET_ID, senderUserId: '', message: 'x', createdAt: '', waits } } });
    for (const [flag, body, said] of [
      ['--no-reply', { message: 'it is live', noReply: true }, 'with its next turn'],
      ['--now', { message: 'it is live', now: true }, 'within two minutes'],
    ] as const) {
      const ctx = createTestRuntime(
        ({ path }) => (path === `/api/threads/${TARGET_ID}/messages` ? saved(flag === '--now' ? 'window' : 'next_turn') : notFound),
        { env: { TON618_THREAD_ID: SELF_ID } }
      );
      expect(await runCli(['node', 'ton', 'threads', 'tell', TARGET_ID, 'it is live', flag], '/repo', ctx.runtime)).toBe(0);
      expect(ctx.requests.find((r) => r.path.endsWith('/messages'))?.body).toEqual(body);
      expect(stripAnsi(ctx.output.stdout)).toContain(said);
    }
    for (const other of [['--done'], ['--now'], ['--quote', 'x']]) {
      const ctx = createTestRuntime(() => notFound, { env: { TON618_THREAD_ID: SELF_ID } });
      expect(await runCli(['node', 'ton', 'threads', 'tell', TARGET_ID, 'x', '--no-reply', ...other], '/repo', ctx.runtime)).toBe(1);
      expect(ctx.requests.length).toBe(0);
    }
  });

  test('reports a steer when the recipient is running', async () => {
    const ctx = createTestRuntime(
      ({ path }) =>
        path === `/api/threads/${TARGET_ID}/messages`
          ? { status: 202, body: { steered: true, steerId: 's-1', turnId: 'turn-7', status: 'queued' } }
          : notFound,
      { env: { TON618_THREAD_ID: SELF_ID } }
    );
    expect(
      await runCli(['node', 'ton', 'th', 'tell', TARGET_ID, '-m', 'heads up'], '/repo', ctx.runtime)
    ).toBe(0);
    expect(stripAnsi(ctx.output.stdout)).toContain('steered running turn turn-7');
  });

  test('refuses outside a ton618 thread and points to `send`', async () => {
    const ctx = createTestRuntime(() => notFound, { env: {} });
    expect(
      await runCli(['node', 'ton', 'threads', 'tell', TARGET_ID, 'hello'], '/repo', ctx.runtime)
    ).toBe(1);
    expect(ctx.output.stderr).toContain('ton threads send');
    expect(ctx.requests.length).toBe(0);
  });

  test('refuses to tell its own thread', async () => {
    const ctx = createTestRuntime(() => notFound, { env: { TON618_THREAD_ID: SELF_ID } });
    expect(
      await runCli(['node', 'ton', 'threads', 'tell', SELF_ID, 'hello'], '/repo', ctx.runtime)
    ).toBe(1);
    expect(ctx.output.stderr).toContain('own thread');
  });
});
