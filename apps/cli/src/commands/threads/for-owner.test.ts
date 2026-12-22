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
