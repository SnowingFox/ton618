import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { stripAnsi } from '../../src/ui/format';
import { createTestRuntime, type MockRouteHandler } from './helpers';

// TON-211: every thread verb takes a thread code (TH-n, any case) through one resolver.
const SELF_ID = '33333333-3333-4333-8333-333333333333';
const CAPTAIN_ID = '74747474-7474-4747-8747-747474747474';
const CREW_ID = '26602660-2660-4266-8266-266026602660';
const SIDE_ID = '51515151-5151-4515-8515-515151515151';
const notFound = { status: 404, body: { code: 'not_found', error: 'thread not found' } };

const THREADS = [
  { id: CAPTAIN_ID, code: 'TH-74', title: 'ton618', status: 'running', targetId: 't', isCaptain: true },
  { id: CREW_ID, code: 'TH-2660', title: 'crew', status: 'idle', targetId: 't', captainId: CAPTAIN_ID },
  // The server's `q` matches codes as substrings: TH-7 also returns TH-74 and TH-740.
  { id: '74074074-0740-4740-8740-740740740740', code: 'TH-740', title: 'other', status: 'idle', targetId: 't' },
];

const listThreads: MockRouteHandler = ({ method, path, query }) => {
  if (method === 'GET' && path === '/api/threads') {
    const q = (query.get('q') ?? '').toUpperCase();
    return { body: THREADS.filter((t) => !q || t.code.includes(q) || t.title.toUpperCase().includes(q)) };
  }
  return notFound;
};

const run = (args: string[], handler: MockRouteHandler, env: Record<string, string> = { TON618_THREAD_ID: SELF_ID }) => {
  const ctx = createTestRuntime(handler, { env });
  return { ctx, exit: runCli(['node', 'ton', ...args], '/repo', ctx.runtime) };
};

describe('thread codes in every thread verb', () => {
  test('tell TH-74 (the captain) posts to the captain id; lower case works too', async () => {
    for (const ref of ['TH-74', 'th-74']) {
      const { ctx, exit } = run(['threads', 'tell', ref, 'ready', 'for', 'review'], (req) =>
        req.method === 'POST' && req.path === `/api/threads/${CAPTAIN_ID}/messages`
          ? { status: 202, body: { steered: true, steerId: 's-1', turnId: 'turn-7', status: 'queued' } }
          : listThreads(req)
      );
      expect(await exit).toBe(0);
      const post = ctx.requests.find((r) => r.method === 'POST');
      expect(post?.path).toBe(`/api/threads/${CAPTAIN_ID}/messages`);
      expect(post?.body).toEqual({ message: 'ready for review' });
      expect(ctx.requests.find((r) => r.path === '/api/threads')?.query).toContain('q=TH-74');
      expect(stripAnsi(ctx.output.stdout)).toContain('steered running turn turn-7');
    }
  });

  test('show, cancel and update resolve the code to the id', async () => {
    const show = run(['threads', 'show', 'TH-2660', '--json'], (req) =>
      req.path === `/api/threads/${CREW_ID}`
        ? { body: { thread: THREADS[1], turns: [], blocks: [], pendingApprovals: [], pendingQuestions: [], tasks: [] } }
        : listThreads(req)
    );
    expect(await show.exit).toBe(0);
    expect(JSON.parse(show.ctx.output.stdout).thread.id).toBe(CREW_ID);

    const cancel = run(['threads', 'cancel', 'th-2660'], (req) =>
      req.method === 'POST' && req.path === `/api/threads/${CREW_ID}/cancel` ? { status: 204 } : listThreads(req)
    );
    expect(await cancel.exit).toBe(0);
    expect(cancel.ctx.requests.at(-1)?.path).toBe(`/api/threads/${CREW_ID}/cancel`);

    const update = run(['threads', 'update', 'TH-2660', '--title', 'renamed'], (req) =>
      req.method === 'PATCH' && req.path === `/api/threads/${CREW_ID}`
        ? { body: { ...THREADS[1], title: 'renamed' } }
        : listThreads(req)
    );
    expect(await update.exit).toBe(0);
    expect(update.ctx.requests.at(-1)).toMatchObject({ method: 'PATCH', path: `/api/threads/${CREW_ID}` });
  });

  test('bots release TH-n uses the crew id', async () => {
    const release = run(['bots', 'release', 'th-2660', CAPTAIN_ID], (req) =>
      req.method === 'DELETE' && req.path === `/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}` ? { status: 204 } : listThreads(req)
    );
    expect(await release.exit).toBe(0);
    expect(release.ctx.requests.at(-1)).toMatchObject({ method: 'DELETE', path: `/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}` });
    expect(stripAnsi(release.ctx.output.stdout)).toContain(`Released thread ${CREW_ID.slice(0, 8)}`);
  });

  test('only the exact code matches: TH-7 is not TH-74 or TH-740', async () => {
    const { ctx, exit } = run(['threads', 'cancel', 'TH-7'], listThreads);
    expect(await exit).toBe(1);
    expect(ctx.output.stderr).toContain('Thread TH-7 not found');
    expect(ctx.requests.some((r) => r.method === 'POST')).toBe(false);
  });

  test('a thread missing from lists (a side thread) resolves through the activity endpoint', async () => {
    const { ctx, exit } = run(['threads', 'cancel', 'TH-51'], (req) => {
      if (req.path === '/api/threads/TH-51/activity') return { body: { threadId: SIDE_ID, code: 'TH-51', title: 'side', status: 'idle' } };
      if (req.method === 'POST' && req.path === `/api/threads/${SIDE_ID}/cancel`) return { status: 204 };
      return listThreads(req);
    });
    expect(await exit).toBe(0);
    expect(ctx.requests.at(-1)?.path).toBe(`/api/threads/${SIDE_ID}/cancel`);
  });

  test('an unknown or invisible code fails with a clear error naming it, and sends nothing', async () => {
    for (const verb of [['tell', 'th-999', 'x'], ['show', 'TH-999'], ['cancel', 'TH-999']]) {
      const { ctx, exit } = run(['threads', ...verb], listThreads);
      expect(await exit).toBe(1);
      expect(ctx.output.stderr).toContain('Thread TH-999 not found');
      expect(ctx.output.stderr).toContain('ton threads list');
      expect(ctx.requests.some((r) => r.method !== 'GET')).toBe(false);
    }
    const { ctx, exit } = run(['bots', 'release', 'TH-999', CAPTAIN_ID], listThreads);
    expect(await exit).toBe(1);
    expect(ctx.output.stderr).toContain('Thread TH-999 not found');
    expect(ctx.requests.some((r) => r.method === 'DELETE')).toBe(false);
  });

  test('ids, prefixes, titles and me still resolve as before', async () => {
    const tell = run(['threads', 'tell', 'me', 'x'], listThreads);
    expect(await tell.exit).toBe(1);
    expect(tell.ctx.output.stderr).toContain('own thread');

    const byPrefix = run(['threads', 'cancel', CREW_ID.slice(0, 8)], (req) =>
      req.method === 'POST' && req.path === `/api/threads/${CREW_ID}/cancel` ? { status: 204 } : listThreads(req)
    );
    expect(await byPrefix.exit).toBe(0);

    const byTitle = run(['threads', 'cancel', 'ton618'], (req) =>
      req.method === 'POST' && req.path === `/api/threads/${CAPTAIN_ID}/cancel` ? { status: 204 } : listThreads(req)
    );
    expect(await byTitle.exit).toBe(0);
  });
});
