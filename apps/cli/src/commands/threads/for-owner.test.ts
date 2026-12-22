import { describe, expect, test } from 'bun:test';
import { runCli } from '../../cli/app';
import { stripAnsi } from '../../ui/format';
import { createTestRuntime } from '../../../tests/unit/helpers';

const SELF_ID = '33333333-3333-4333-8333-333333333333';
const run = (ctx: ReturnType<typeof createTestRuntime>, ...rest: string[]) =>
  runCli(['node', 'ton', 'threads', 'for-owner', ...rest], '/repo', ctx.runtime);

describe('ton threads for-owner', () => {
  test('marks the running turn of the calling captain', async () => {
    const ctx = createTestRuntime(() => ({ status: 204, body: undefined }), { env: { TON618_THREAD_ID: SELF_ID } });
    expect(await run(ctx)).toBe(0);
    expect(ctx.requests.map((r) => `${r.method} ${r.path}`)).toEqual([`POST /api/threads/${SELF_ID}/for-owner`]);
    expect(stripAnsi(ctx.output.stdout)).toContain('Marked for your owner');
  });

  test('names the turn it calls from, so a late call never marks the next one', async () => {
    const sent: Array<string | null> = [];
    const original = globalThis.fetch;
    globalThis.fetch = (async (_url: unknown, init?: RequestInit) => {
      sent.push(new Headers(init?.headers).get('X-Ton618-Acting-Turn'));
      return new Response(null, { status: 204 });
    }) as typeof fetch;
    try {
      const { createTonCommandRuntime } = await import('../../runtime');
      const runtime = createTonCommandRuntime('/repo', { env: { TON618_THREAD_ID: SELF_ID, TON618_TURN_ID: 'turn-9', TON618_API_URL: 'http://127.0.0.1:1' } });
      await runtime.createClient().markTurnForOwner(SELF_ID);
    } finally {
      globalThis.fetch = original;
    }
    expect(sent).toEqual(['turn-9']);
  });

  test('says why it did not work', async () => {
    const ctx = createTestRuntime(
      () => ({ status: 403, body: { code: 'forbidden', message: 'only a captain can mark its own turn for its owner' } }),
      { env: { TON618_THREAD_ID: SELF_ID } }
    );
    expect(await run(ctx)).toBe(1);
    expect(ctx.output.stderr).toContain('only a captain');
    expect(ctx.output.stdout).not.toContain('Marked');
  });

  test('takes no text, and works only inside a thread', async () => {
    const inside = createTestRuntime(() => ({ status: 204, body: undefined }), { env: { TON618_THREAD_ID: SELF_ID } });
    expect(await run(inside, 'the', 'news')).toBe(1);
    expect(inside.output.stderr).toContain('your last message');
    const outside = createTestRuntime(() => ({ status: 204, body: undefined }), { env: {} });
    expect(await run(outside)).toBe(1);
    expect([...inside.requests, ...outside.requests]).toEqual([]);
  });
});
