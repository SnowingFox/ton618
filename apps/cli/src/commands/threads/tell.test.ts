import { describe, expect, test } from 'bun:test';
import { runCli } from '../../cli/app';
import { stripAnsi } from '../../ui/format';
import { createTestRuntime } from '../../../tests/unit/helpers';

const SELF_ID = '33333333-3333-4333-8333-333333333333';
const TARGET_ID = '44444444-4444-4444-8444-444444444444';
const notFound = { status: 404, body: { error: 'not found' } };

describe('galaxia threads tell', () => {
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
      { env: { GALAXIA_THREAD_ID: SELF_ID } }
    );
    expect(
      await runCli(['node', 'galaxia', 'threads', 'tell', TARGET_ID, 'ready', 'for', 'review'], '/repo', ctx.runtime)
    ).toBe(0);
    const req = ctx.requests.find((r) => r.path === `/api/threads/${TARGET_ID}/messages`);
    expect(req?.method).toBe('POST');
    expect(req?.body).toEqual({ message: 'ready for review' });
    expect(stripAnsi(ctx.output.stdout)).toContain('started turn turn-1');
  });

  test('reports a steer when the recipient is running', async () => {
    const ctx = createTestRuntime(
      ({ path }) =>
        path === `/api/threads/${TARGET_ID}/messages`
          ? { status: 202, body: { steered: true, steerId: 's-1', turnId: 'turn-7', status: 'queued' } }
          : notFound,
      { env: { GALAXIA_THREAD_ID: SELF_ID } }
    );
    expect(
      await runCli(['node', 'galaxia', 'th', 'tell', TARGET_ID, '-m', 'heads up'], '/repo', ctx.runtime)
    ).toBe(0);
    expect(stripAnsi(ctx.output.stdout)).toContain('steered running turn turn-7');
  });

  test('refuses outside a galaxia thread and points to `send`', async () => {
    const ctx = createTestRuntime(() => notFound, { env: {} });
    expect(
      await runCli(['node', 'galaxia', 'threads', 'tell', TARGET_ID, 'hello'], '/repo', ctx.runtime)
    ).toBe(1);
    expect(ctx.output.stderr).toContain('galaxia threads send');
    expect(ctx.requests.length).toBe(0);
  });

  test('refuses to tell its own thread', async () => {
    const ctx = createTestRuntime(() => notFound, { env: { GALAXIA_THREAD_ID: SELF_ID } });
    expect(
      await runCli(['node', 'galaxia', 'threads', 'tell', SELF_ID, 'hello'], '/repo', ctx.runtime)
    ).toBe(1);
    expect(ctx.output.stderr).toContain('own thread');
  });
});
