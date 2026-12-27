import { describe, expect, test } from 'bun:test';
import { createTestRuntime } from '../../../tests/unit/helpers';
import { runCli } from '../../cli/app';

const CAPTAIN = '0a7f1c22-3b44-4d55-8e66-7f8899aabbcc';
const CREW = '5d3e2f10-1111-4222-8333-444455556666';

const create = async (args: string[], crewSandbox?: object, ownRunning?: object, firstMessage: object | undefined = { stored: true }) => {
  const ctx = createTestRuntime(
    ({ path, method }) =>
      method === 'POST' && path === '/api/threads'
        ? { status: 201, body: { id: CREW, code: 'TH-13', title: 'crew', status: 'idle', harness: 'claude-code', captainId: CAPTAIN, crewSandbox, ownRunning, firstMessage } }
        : { status: 200, body: { id: CAPTAIN, isCaptain: true, title: 'captain' } },
    { env: { TON618_CAPTAIN_ID: CAPTAIN } }
  );
  const code = await runCli(['node', 'ton', 'threads', 'create', ...args], process.cwd(), ctx.runtime);
  return { code, out: ctx.output.stdout, sent: ctx.requests.find((r) => r.method === 'POST' && r.path === '/api/threads')?.body as Record<string, unknown> | undefined };
};

describe('where a new crew works', () => {
  test('its own sandbox unless the captain asks for a shared one', async () => {
    const { code, sent, out } = await create(['--crew', '--message', 'Build it']);
    expect(code).toBe(0);
    expect(sent && 'sandbox' in sent && sent.sandbox !== undefined).toBe(false);
    expect(out).not.toContain('sandbox');
  });

  test('share, or the sandbox of one crew thread', async () => {
    const any = await create(['--crew', '--sandbox', 'share', '--message', 'Review it'], { shared: true, with: 'TH-12' });
    expect(any.sent?.sandbox).toBe('share');
    expect(any.out).toContain('Shares the sandbox of TH-12.');
    for (const ref of ['TH-12', '12']) {
      expect((await create(['--crew', '--sandbox', ref, '--message', 'Review it'], { shared: true, with: 'TH-12' })).sent?.sandbox).toBe('TH-12');
    }
  });

  test('says why it gets its own', async () => {
    const { code, out } = await create(['--crew', '--sandbox', 'share', '--message', 'Review it'], { shared: false, why: 'the sandbox already uses 72% of its memory' });
    expect(code).toBe(0);
    expect(out).toContain('Gets a sandbox of its own: the sandbox already uses 72% of its memory.');
  });

  test('says how many sandboxes run, and what to do at the limit', async () => {
    const some = await create(['--crew', '--message', 'Build it'], undefined, { running: 3, allowed: 16 });
    expect(some.out).toContain('Before this one: 3 of 16 sandboxes running.');
    expect(some.out).not.toContain('--sandbox share');
    const full = await create(['--crew', '--message', 'Build it'], undefined, { running: 16, allowed: 16 });
    expect(full.code).toBe(0);
    expect(full.out).toContain('Before this one: 16 of 16 sandboxes running. It starts when one of them is idle or done. Share a sandbox (--sandbox share) or wait instead of starting more.');
  });

  test('only for crew', async () => {
    const { code, sent } = await create(['--sandbox', 'share', '--message', 'Hi']);
    expect(code).toBe(1);
    expect(sent).toBeUndefined();
  });
});

describe('the first message of a new thread', () => {
  test('says when it waits, and nothing when it has started', async () => {
    const waits = await create(['--message', 'Build it'], undefined, undefined, { stored: true, waits: 'its computer is offline' });
    expect(waits.code).toBe(0);
    expect(waits.out).toContain('Its first message waits: its computer is offline.');
    expect((await create(['--message', 'Build it'])).out).not.toContain('first message');
  });

  test('says when the server does not confirm it', async () => {
    const lost = await create(['--message', 'Build it'], undefined, undefined, { stored: false });
    expect(lost.out).toContain("didn't confirm that it has the first message");
    expect(lost.out).toContain('ton threads show TH-13');
    expect((await create([], undefined, undefined, { stored: false })).out).not.toContain('first message');
  });
});
