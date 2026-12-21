import { describe, expect, test } from 'bun:test';
import { runCli } from '../../cli/app';
import { stripAnsi } from '../../ui/format';
import { createTestRuntime } from '../../../tests/unit/helpers';

const CAPTAIN_ID = '11111111-1111-4111-8111-111111111111';
const OTHER_ID = '22222222-2222-4222-8222-222222222222';
const notFound = { status: 404, body: { error: 'not found' } };

describe('ton threads react', () => {
  test('defaults to $TON618_THREAD_ID, $TON618_TURN_ID, and messageKey=user with a single PUT', async () => {
    const ctx = createTestRuntime(
      ({ method, path }) =>
        method === 'PUT' && path === `/api/threads/${CAPTAIN_ID}/turns/turn-42/reactions`
          ? {
              status: 200,
              body: {
                reactions: [
                  {
                    turnId: 'turn-42',
                    threadId: CAPTAIN_ID,
                    messageKey: 'user',
                    actorKind: 'bot',
                    botId: CAPTAIN_ID,
                    userName: 'aaa',
                    emoji: '👍',
                    createdAt: '2026-12-21T00:00:00Z',
                    updatedAt: '2026-12-21T00:00:00Z',
                  },
                ],
                viewerEmoji: '👍',
                viewerEmojis: ['👍'],
              },
            }
          : notFound,
      { env: { TON618_THREAD_ID: CAPTAIN_ID, TON618_TURN_ID: 'turn-42' } }
    );

    expect(
      await runCli(['node', 'ton', 'threads', 'react', '👍'], '/repo', ctx.runtime)
    ).toBe(0);

    expect(ctx.requests).toHaveLength(1);
    expect(ctx.requests[0]?.method).toBe('PUT');
    expect(ctx.requests[0]?.path).toBe(`/api/threads/${CAPTAIN_ID}/turns/turn-42/reactions`);
    expect(ctx.requests[0]?.body).toEqual({
      emoji: '👍',
      messageKey: 'user',
      toggle: false,
    });
    expect(stripAnsi(ctx.output.stdout).trim()).toBe('Reacted 👍 on turn-42 (user)');
  });

  test('falls back to GET thread activeTurnId / latest turn when $TON618_TURN_ID is unset', async () => {
    const ctx = createTestRuntime(
      ({ method, path }) => {
        if (method === 'GET' && path === `/api/threads/${CAPTAIN_ID}`) {
          return {
            status: 200,
            body: {
              thread: { id: CAPTAIN_ID, title: 'aaa' },
              turns: [{ id: 'turn-old' }, { id: 'turn-latest' }],
              blocks: [],
              activeTurnId: 'turn-live',
            },
          };
        }
        if (method === 'PUT' && path === `/api/threads/${CAPTAIN_ID}/turns/turn-live/reactions`) {
          return {
            status: 200,
            body: { reactions: [], viewerEmoji: '🎉', viewerEmojis: ['🎉'] },
          };
        }
        return notFound;
      },
      { env: { TON618_THREAD_ID: CAPTAIN_ID } }
    );

    expect(
      await runCli(
        ['node', 'ton', 'th', 'react', '🎉', '--message-key', 'assistant', '--json'],
        '/repo',
        ctx.runtime
      )
    ).toBe(0);

    expect(ctx.requests.map((r) => `${r.method} ${r.path}`)).toEqual([
      `GET /api/threads/${CAPTAIN_ID}`,
      `PUT /api/threads/${CAPTAIN_ID}/turns/turn-live/reactions`,
    ]);
    expect(ctx.requests[1]?.body).toEqual({
      emoji: '🎉',
      messageKey: 'assistant',
      toggle: false,
    });
    const parsed = JSON.parse(ctx.output.stdout);
    expect(parsed.threadId).toBe(CAPTAIN_ID);
    expect(parsed.turnId).toBe('turn-live');
    expect(parsed.messageKey).toBe('assistant');
    expect(parsed.emoji).toBe('🎉');
  });

  test('supports explicit --turn, --thread, --toggle removal, and --clear', async () => {
    const ctx = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'PUT' && path === `/api/threads/${OTHER_ID}/turns/turn-9/reactions`) {
          const payload = body as { emoji: string; toggle?: boolean };
          return {
            status: 200,
            body: {
              reactions: [],
              viewerEmoji: payload.toggle ? '' : payload.emoji,
              viewerEmojis: [],
            },
          };
        }
        return notFound;
      },
      { env: { TON618_THREAD_ID: CAPTAIN_ID, TON618_TURN_ID: 'turn-42' } }
    );

    // Explicit --thread + --turn + --toggle (toggling off reports Removed)
    expect(
      await runCli(
        ['node', 'ton', 'threads', 'react', '👀', '--thread', OTHER_ID, '--turn', 'turn-9', '--toggle'],
        '/repo',
        ctx.runtime
      )
    ).toBe(0);
    expect(ctx.requests[0]?.body).toEqual({
      emoji: '👀',
      messageKey: 'user',
      toggle: true,
    });
    expect(stripAnsi(ctx.output.stdout)).toContain('Removed 👀 on turn-9 (user)');

    // --clear sends empty emoji
    expect(
      await runCli(
        ['node', 'ton', 'threads', 'react', '--clear', '--thread', OTHER_ID, '--turn', 'turn-9'],
        '/repo',
        ctx.runtime
      )
    ).toBe(0);
    expect(ctx.requests[1]?.body).toEqual({
      emoji: '',
      messageKey: 'user',
      toggle: false,
    });
    expect(stripAnsi(ctx.output.stdout)).toContain('Cleared reaction on turn-9 (user)');
  });

  test('fails cleanly outside a thread without --thread and on missing emoji', async () => {
    const outside = createTestRuntime(() => notFound, { env: {} });
    expect(
      await runCli(['node', 'ton', 'threads', 'react', '👍'], '/repo', outside.runtime)
    ).toBe(1);
    expect(outside.output.stderr).toContain('$TON618_THREAD_ID');

    const noEmoji = createTestRuntime(() => notFound, { env: { TON618_THREAD_ID: CAPTAIN_ID } });
    expect(
      await runCli(['node', 'ton', 'threads', 'react'], '/repo', noEmoji.runtime)
    ).toBe(1);
    expect(noEmoji.output.stderr).toContain('Usage: ton threads react');

    const emptyThread = createTestRuntime(
      ({ method, path }) =>
        method === 'GET' && path === `/api/threads/${CAPTAIN_ID}`
          ? { status: 200, body: { thread: { id: CAPTAIN_ID }, turns: [], blocks: [] } }
          : notFound,
      { env: { TON618_THREAD_ID: CAPTAIN_ID } }
    );
    expect(
      await runCli(['node', 'ton', 'threads', 'react', '👍'], '/repo', emptyThread.runtime)
    ).toBe(1);
    expect(emptyThread.output.stderr).toContain('no turns');
  });
});
