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
  // The title looks like another code; it must never take precedence over that code.
  { id: '74074074-0740-4740-8740-740740740740', code: 'TH-740', title: 'TH-74', status: 'idle', targetId: 't' },
];

const fixture: MockRouteHandler = ({ method, path }) => {
  if (method === 'GET' && path === '/api/threads') return { body: THREADS };
  const target = THREADS.find((t) => path === `/api/threads/${t.code}/activity`);
  if (method === 'GET' && target) {
    return { body: { threadId: target.id, code: target.code, role: target.isCaptain ? 'bot' : 'crew' } };
  }
  return notFound;
};

const run = (args: string[], handler: MockRouteHandler, env: Record<string, string> = { TON618_THREAD_ID: SELF_ID }) => {
  const ctx = createTestRuntime(handler, { env });
  return { ctx, exit: runCli(['node', 'ton', ...args], '/repo', ctx.runtime) };
};

describe('thread codes in every thread verb', () => {
  test('tell --issue names the assignment separately from the words of the brief', async () => {
    const { ctx, exit } = run(
      ['threads', 'tell', 'TH-2660', 'Recheck', '--issue', 'EX-1'],
      (req) => req.method === 'POST' && req.path === `/api/threads/${CREW_ID}/messages`
        ? { status: 202, body: { queued: { id: 'next' } } }
        : fixture(req),
      { TON618_THREAD_ID: CAPTAIN_ID }
    );
    expect(await exit).toBe(0);
    expect(ctx.requests.at(-1)?.body).toEqual({
      message: 'Recheck',
      attachments: [{ id: 'dispatch-issue', kind: 'issue', name: 'EX-1', ref: 'EX-1' }],
    });
  });

  test('tell refuses conflicting assignments and one-way dispatches before sending', async () => {
    for (const flags of [['--issue', 'EX-2'], ['--no-reply'], ['--done']]) {
      const { ctx, exit } = run(['threads', 'tell', 'TH-2660', 'Recheck', '--issue', 'EX-1', ...flags], fixture);
      expect(await exit).toBe(1);
      expect(ctx.output.stderr).toContain('one assigned --issue');
      expect(ctx.requests).toHaveLength(0);
    }
  });

  test('tell TH-74 (the captain) posts to the captain id; lower case works too', async () => {
    for (const ref of ['TH-74', 'th-74']) {
      const { ctx, exit } = run(['threads', 'tell', ref, 'ready', 'for', 'review'], (req) =>
        req.method === 'POST' && req.path === `/api/threads/${CAPTAIN_ID}/messages`
          ? { status: 202, body: { steered: true, steerId: 's-1', turnId: 'turn-7', status: 'queued' } }
          : fixture(req)
      );
      expect(await exit).toBe(0);
      const post = ctx.requests.find((r) => r.method === 'POST');
      expect(post?.path).toBe(`/api/threads/${CAPTAIN_ID}/messages`);
      expect(post?.body).toEqual({ message: 'ready for review' });
      expect(ctx.requests.map((r) => r.path)).toEqual(['/api/threads/TH-74/activity', post!.path]);
      expect(stripAnsi(ctx.output.stdout)).toContain('steered running turn turn-7');
    }
  });

  test('show, cancel and update resolve the code to the id', async () => {
    const show = run(['threads', 'show', 'TH-2660', '--json'], (req) =>
      req.path === `/api/threads/${CREW_ID}`
        ? { body: { thread: THREADS[1], turns: [], blocks: [], pendingApprovals: [], pendingQuestions: [], tasks: [] } }
        : fixture(req)
    );
    expect(await show.exit).toBe(0);
    expect(JSON.parse(show.ctx.output.stdout).thread.id).toBe(CREW_ID);

    const cancel = run(['threads', 'cancel', 'th-2660'], (req) =>
      req.method === 'POST' && req.path === `/api/threads/${CREW_ID}/cancel` ? { status: 204 } : fixture(req)
    );
    expect(await cancel.exit).toBe(0);
    expect(cancel.ctx.requests.at(-1)?.path).toBe(`/api/threads/${CREW_ID}/cancel`);

    const update = run(['threads', 'update', 'TH-2660', '--title', 'renamed'], (req) =>
      req.method === 'PATCH' && req.path === `/api/threads/${CREW_ID}`
        ? { body: { ...THREADS[1], title: 'renamed' } }
        : fixture(req)
    );
    expect(await update.exit).toBe(0);
    expect(update.ctx.requests.at(-1)).toMatchObject({ method: 'PATCH', path: `/api/threads/${CREW_ID}` });
  });

  test('bots release TH-n uses the crew id', async () => {
    const release = run(['bots', 'release', 'th-2660', CAPTAIN_ID], (req) =>
      req.method === 'DELETE' && req.path === `/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}` ? { status: 204 } : fixture(req)
    );
    expect(await release.exit).toBe(0);
    expect(release.ctx.requests.at(-1)).toMatchObject({ method: 'DELETE', path: `/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}` });
    expect(stripAnsi(release.ctx.output.stdout)).toContain(`Released thread ${CREW_ID.slice(0, 8)}`);
  });

  test('only the exact code matches: TH-7 is not TH-74 or TH-740', async () => {
    const { ctx, exit } = run(['threads', 'cancel', 'TH-7'], fixture);
    expect(await exit).toBe(1);
    expect(ctx.output.stderr).toContain('Thread TH-7 not found');
    expect(ctx.requests.some((r) => r.method === 'POST')).toBe(false);
  });

  test('a code outside the first 500 results resolves without fetching any list pages', async () => {
    const { ctx, exit } = run(['threads', 'cancel', 'TH-51'], (req) => {
      if (req.path === '/api/threads/TH-51/activity') return { body: { threadId: SIDE_ID, code: 'TH-51', title: 'side', status: 'idle' } };
      if (req.method === 'POST' && req.path === `/api/threads/${SIDE_ID}/cancel`) return { status: 204 };
      return notFound;
    });
    expect(await exit).toBe(0);
    expect(ctx.requests.map((r) => r.path)).toEqual(['/api/threads/TH-51/activity', `/api/threads/${SIDE_ID}/cancel`]);
  });

  test('an unknown or invisible code fails with a clear error naming it, and sends nothing', async () => {
    for (const verb of [['tell', 'th-999', 'x'], ['show', 'TH-999'], ['cancel', 'TH-999']]) {
      const { ctx, exit } = run(['threads', ...verb], fixture);
      expect(await exit).toBe(1);
      expect(ctx.output.stderr).toContain('Thread TH-999 not found (404)');
      expect(ctx.output.stderr).toContain('ton threads list');
      expect(ctx.requests.some((r) => r.method !== 'GET')).toBe(false);
    }
    const { ctx, exit } = run(['bots', 'release', 'TH-999', CAPTAIN_ID], fixture);
    expect(await exit).toBe(1);
    expect(ctx.output.stderr).toContain('Thread TH-999 not found');
    expect(ctx.requests.some((r) => r.method === 'DELETE')).toBe(false);
  });

  test('captain codes resolve in filters, bodies, and both crew command aliases', async () => {
    const handler: MockRouteHandler = (req) => {
      if (req.method === 'POST' && req.path === '/api/threads') return { status: 201, body: THREADS[1] };
      if (req.method === 'DELETE' && req.path === `/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}`) return { status: 204 };
      if (req.method === 'POST' && req.path === `/api/captains/${CAPTAIN_ID}/crew`) return { body: THREADS[1] };
      if (req.path === '/api/issues') return { body: [] };
      return fixture(req);
    };
    for (const command of ['threads', 'issues']) {
      const list = run([command, 'list', '--captain', 'th-74', '--json'], handler);
      expect(await list.exit).toBe(0);
      expect(new URLSearchParams(list.ctx.requests.at(-1)?.query).get('captainId')).toBe(CAPTAIN_ID);
    }
    const create = run(['threads', 'create', '--crew', '--captain', 'TH-74'], handler);
    expect(await create.exit).toBe(0);
    expect(create.ctx.requests.at(-1)?.body).toMatchObject({ captainId: CAPTAIN_ID });
    const recruit = run(['threads', 'recruit', 'TH-2660', 'th-74'], handler);
    expect(await recruit.exit).toBe(0);
    expect(recruit.ctx.requests.at(-1)?.body).toEqual({ threadId: CREW_ID });
    const release = run(['threads', 'release', 'th-2660', '--captain', 'TH-74'], handler);
    expect(await release.exit).toBe(0);
    expect(release.ctx.requests.at(-1)?.path).toBe(`/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}`);
    const invalid = run(['threads', 'create', '--crew', '--captain', 'TH-2660'], handler);
    expect(await invalid.exit).toBe(1);
    expect(invalid.ctx.requests.every((r) => r.method === 'GET')).toBe(true);
  });

  test('tell never writes for a mismatched code response or a code naming the sender', async () => {
    for (const [code, threadId] of [['TH-740', CREW_ID], ['TH-74', SELF_ID]]) {
      const { ctx, exit } = run(['threads', 'tell', 'TH-74', 'ready'], () => ({ body: { threadId, code } }));
      expect(await exit).toBe(1);
      expect(ctx.requests.map((r) => r.method)).toEqual(['GET']);
    }
  });

  test('tell checks later pages for ambiguous prefixes and titles before sending', async () => {
    const firstPage = [THREADS[0], ...Array.from({ length: 499 }, (_, i) => ({ id: `other-${i}`, title: 'other' }))];
    const lastPage = [{ id: '74747474-aaaa-4444-8888-000000000000', title: 'TON618' }];
    for (const ref of ['74747474', 'ton618']) {
      const { ctx, exit } = run(['threads', 'tell', ref, 'ready'], ({ query }) => ({
        body: query.get('offset') === '500' ? lastPage : firstPage,
      }));
      expect(await exit).toBe(1);
      expect(ctx.output.stderr).toContain('Ambiguous thread');
      expect(ctx.requests.map((r) => r.method)).toEqual(['GET', 'GET']);
    }
  });

  test('unique match on page 2 resolves, cross-ambiguity (prefix vs title) fails, and stagnant pagination terminates', async () => {
    const filler = Array.from({ length: 500 }, (_, i) => ({ id: `other-${i}`, title: 'other' }));
    const deep = { id: '99887766-5544-4333-8222-111111111111', code: 'TH-901', title: 'deep thread' };
    for (const ref of ['99887766', 'deep thread']) {
      const { ctx, exit } = run(['threads', 'cancel', ref], ({ method, path, query }) => {
        if (method === 'GET' && path === '/api/threads') {
          return { body: query.get('offset') === '500' ? [deep] : filler };
        }
        if (method === 'POST' && path === `/api/threads/${deep.id}/cancel`) return { status: 204 };
        return notFound;
      });
      expect(await exit).toBe(0);
      expect(ctx.requests.at(-1)?.path).toBe(`/api/threads/${deep.id}/cancel`);
    }

    // Prefix on one thread + exact title on another must refuse rather than guess.
    const cross = [
      { id: 'abcd1234-0000-4000-8000-000000000001', code: 'TH-1', title: 'alpha' },
      { id: 'ffff0000-0000-4000-8000-000000000002', code: 'TH-2', title: 'abcd1234' },
    ];
    const ambig = run(['threads', 'tell', 'abcd1234', 'hi'], ({ method, path }) =>
      method === 'GET' && path === '/api/threads' ? { body: cross } : notFound
    );
    expect(await ambig.exit).toBe(1);
    expect(ambig.ctx.output.stderr).toContain('Ambiguous thread');
    expect(ambig.ctx.requests.map((r) => r.method)).toEqual(['GET']);

    // An offset-ignoring server returning 500 identical rows terminates instead of looping forever.
    const stagnant = run(['threads', 'cancel', 'missing-prefix'], ({ method, path }) =>
      method === 'GET' && path === '/api/threads' ? { body: filler } : notFound
    );
    expect(await stagnant.exit).toBe(1);
    expect(stagnant.ctx.output.stderr).toContain('not found');
    expect(stagnant.ctx.requests.length).toBe(2);
  });

  test('ambiguous bot names and prefix-vs-name collisions are refused before writing', async () => {
    const bots = [
      { id: 'b0b01111-0000-4000-8000-000000000001', code: 'TH-10', title: 'ops' },
      { id: 'c0c02222-0000-4000-8000-000000000002', code: 'TH-11', title: 'ops' },
      { id: 'd0d03333-0000-4000-8000-000000000003', code: 'TH-12', title: 'b0b01111' },
    ];
    for (const ref of ['ops', 'b0b01111']) {
      const { ctx, exit } = run(['threads', 'create', '--crew', '--captain', ref], ({ method, path }) =>
        method === 'GET' && path === '/api/captains' ? { body: bots } : notFound
      );
      expect(await exit).toBe(1);
      expect(ctx.output.stderr).toContain('Ambiguous bot');
      expect(ctx.requests.every((r) => r.method === 'GET')).toBe(true);
    }
  });

  test('watch and me-with-captain-code resolve codes through the shared resolver', async () => {
    const watch = run(['threads', 'watch', 'th-2660', '--json'], (req) =>
      req.path === `/api/threads/${CREW_ID}`
        ? { body: { thread: THREADS[1], turns: [], blocks: [], pendingApprovals: [], pendingQuestions: [], tasks: [] } }
        : fixture(req)
    );
    expect(await watch.exit).toBe(0);
    expect(JSON.parse(watch.ctx.output.stdout).threadId).toBe(CREW_ID);

    const meCaptain = run(['threads', 'show', 'me', '--captain', 'th-74', '--json'], (req) =>
      req.path === `/api/threads/${CAPTAIN_ID}`
        ? { body: { thread: THREADS[0], turns: [], blocks: [], pendingApprovals: [], pendingQuestions: [], tasks: [] } }
        : fixture(req),
      {}
    );
    expect(await meCaptain.exit).toBe(0);
    expect(JSON.parse(meCaptain.ctx.output.stdout).thread.id).toBe(CAPTAIN_ID);

    const meNonBot = run(['threads', 'show', 'me', '--captain', 'TH-2660'], fixture, {});
    expect(await meNonBot.exit).toBe(1);
    expect(meNonBot.ctx.output.stderr).toContain('Bot TH-2660 not found');

    const selfByCode = run(['threads', 'tell', 'TH-2660', 'hi'], fixture, { TON618_THREAD_ID: 'th-2660' });
    expect(await selfByCode.exit).toBe(1);
    expect(selfByCode.ctx.output.stderr).toContain('own thread');
    expect(selfByCode.ctx.requests.every((r) => r.method === 'GET')).toBe(true);
  });

  test('--captain fallback resolves bot name and prefix; exact ID beats earlier duplicate titles', async () => {
    const bots = [{ id: CAPTAIN_ID, code: 'TH-74', title: 'ton618', status: 'running', targetId: 't', isCaptain: true }];
    const byName = run(
      ['threads', 'release', 'TH-2660', '--captain', 'ton618'],
      (req) => {
        if (req.method === 'GET' && req.path === '/api/captains') return { body: bots };
        if (req.method === 'DELETE' && req.path === `/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}`) return { status: 204 };
        return fixture(req);
      },
      {}
    );
    expect(await byName.exit).toBe(0);
    expect(byName.ctx.requests.at(-1)?.path).toBe(`/api/captains/${CAPTAIN_ID}/crew/${CREW_ID}`);

    const mePrefix = run(
      ['threads', 'show', 'me', '--captain', CAPTAIN_ID.slice(0, 8), '--json'],
      (req) => {
        if (req.method === 'GET' && req.path === '/api/captains') return { body: bots };
        if (req.path === `/api/threads/${CAPTAIN_ID}`) {
          return { body: { thread: THREADS[0], turns: [], blocks: [], pendingApprovals: [], pendingQuestions: [], tasks: [] } };
        }
        return notFound;
      },
      {}
    );
    expect(await mePrefix.exit).toBe(0);
    expect(JSON.parse(mePrefix.ctx.output.stdout).thread.id).toBe(CAPTAIN_ID);

    // Exact non-UUID ID appearing after two duplicate title matches still wins.
    const exactWins = run(['threads', 'cancel', 'ops'], (req) => {
      if (req.method === 'GET' && req.path === '/api/threads') {
        return {
          body: [
            { id: '11111111-0000-4000-8000-000000000001', code: 'TH-1', title: 'ops' },
            { id: '22222222-0000-4000-8000-000000000002', code: 'TH-2', title: 'ops' },
            { id: 'ops', code: 'TH-3', title: 'main' },
          ],
        };
      }
      if (req.method === 'POST' && req.path === '/api/threads/ops/cancel') return { status: 204 };
      return notFound;
    });
    expect(await exactWins.exit).toBe(0);
    expect(exactWins.ctx.requests.at(-1)?.path).toBe('/api/threads/ops/cancel');
  });

  test('write-only API key (403 insufficient_scope on /activity) falls back to server-side TH-n code', async () => {
    const { ctx, exit } = run(['threads', 'cancel', 'th-2660'], (req) => {
      if (req.method === 'GET' && req.path === '/api/threads/TH-2660/activity') {
        return { status: 403, body: { code: 'insufficient_scope', error: 'this API key lacks the read scope' } };
      }
      if (req.method === 'POST' && req.path === '/api/threads/TH-2660/cancel') return { status: 204 };
      return notFound;
    });
    expect(await exit).toBe(0);
    expect(ctx.requests.at(-1)).toMatchObject({ method: 'POST', path: '/api/threads/TH-2660/cancel' });
  });

  test('issues list --mentions passes non-thread tokens and deleted codes to the server, while rejecting ambiguity', async () => {
    for (const [input, want] of [['alice', 'alice'], ['th-999', 'TH-999']] as const) {
      const { ctx, exit } = run(['issues', 'list', '--mentions', input, '--json'], (req) =>
        req.path === '/api/issues' ? { body: [] } : fixture(req)
      );
      expect(await exit).toBe(0);
      expect(new URLSearchParams(ctx.requests.at(-1)?.query).get('mentions')).toBe(want);
    }

    const ambig = run(['issues', 'list', '--mentions', 'ops'], (req) =>
      req.path === '/api/threads'
        ? {
            body: [
              { id: '11111111-0000-4000-8000-000000000001', code: 'TH-1', title: 'ops' },
              { id: '22222222-0000-4000-8000-000000000002', code: 'TH-2', title: 'ops' },
            ],
          }
        : notFound
    );
    expect(await ambig.exit).toBe(1);
    expect(ambig.ctx.output.stderr).toContain('Ambiguous thread');
  });

  test('ids, prefixes, titles and me still resolve as before', async () => {
    const tell = run(['threads', 'tell', 'me', 'x'], fixture);
    expect(await tell.exit).toBe(1);
    expect(tell.ctx.output.stderr).toContain('own thread');

    const byPrefix = run(['threads', 'cancel', CREW_ID.slice(0, 8)], (req) =>
      req.method === 'POST' && req.path === `/api/threads/${CREW_ID}/cancel` ? { status: 204 } : fixture(req)
    );
    expect(await byPrefix.exit).toBe(0);

    const byTitle = run(['threads', 'cancel', 'ton618'], (req) =>
      req.method === 'POST' && req.path === `/api/threads/${CAPTAIN_ID}/cancel` ? { status: 204 } : fixture(req)
    );
    expect(await byTitle.exit).toBe(0);
  });
});
