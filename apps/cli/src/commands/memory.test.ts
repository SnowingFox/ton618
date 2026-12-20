import { describe, expect, test } from 'bun:test';
import type {
  CaptainMemory,
  CaptainMemoryCounts,
  CaptainMemoryListResponse,
} from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { createTestRuntime, type MockRouteHandler } from '../../tests/unit/helpers';

const CAP_ID = '33333333-3333-4333-8333-333333333333';
const CREW_ID = '44444444-4444-4444-8444-444444444444';

const COUNTS: CaptainMemoryCounts = {
  total: 2,
  active: 2,
  pinned: 1,
  archived: 0,
  byKind: {
    decision: 1,
    convention: 0,
    preference: 1,
    learning: 0,
    fact: 0,
  },
};

const SAMPLE_ENTRY: CaptainMemory = {
  id: '1111aaaa-2222-4333-8444-555566667777',
  workspaceId: 'ws-1',
  captainId: CAP_ID,
  kind: 'decision',
  text: 'Postgres is the durable source of truth for captain memory',
  detail: 'Survives Cloud sandbox reclaim and mirrors back to MEMORY.md.',
  source: 'agent',
  sourceThreadId: CREW_ID,
  authorName: 'TH-2711',
  pinned: true,
  archived: false,
  createdAt: '2026-12-20T10:00:00Z',
  updatedAt: '2026-12-20T10:05:00Z',
};

describe('ton memory commands', () => {
  test('ls, add, show, edit, rm round-trip and default to $TON618_CAPTAIN_ID', async () => {
    const seen: { method: string; path: string; query: URLSearchParams }[] = [];
    const handler: MockRouteHandler = (req) => {
      seen.push({ method: req.method, path: req.path, query: req.query });
      if (req.method === 'GET' && req.path === `/api/captains/${CAP_ID}/memory`) {
        const res: CaptainMemoryListResponse = {
          captainId: CAP_ID,
          entries: [SAMPLE_ENTRY],
          counts: COUNTS,
          canEdit: true,
        };
        return { body: res };
      }
      if (req.method === 'POST' && req.path === `/api/captains/${CAP_ID}/memory`) {
        return {
          status: 201,
          body: { entry: SAMPLE_ENTRY, created: true, counts: COUNTS },
        };
      }
      if (req.method === 'GET' && req.path === `/api/captains/${CAP_ID}/memory/1111aaaa`) {
        return { body: SAMPLE_ENTRY };
      }
      if (req.method === 'PATCH' && req.path === `/api/captains/${CAP_ID}/memory/1111aaaa`) {
        return {
          body: {
            entry: { ...SAMPLE_ENTRY, archived: true },
            counts: { ...COUNTS, active: 1, archived: 1 },
          },
        };
      }
      if (req.method === 'DELETE' && req.path === `/api/captains/${CAP_ID}/memory/1111aaaa`) {
        return {
          body: { deleted: true, id: SAMPLE_ENTRY.id, counts: { ...COUNTS, active: 1 } },
        };
      }
      return { status: 404, body: { error: `not_found ${req.method} ${req.path}` } };
    };

    const env = { TON618_CAPTAIN_ID: CAP_ID, TON618_THREAD_ID: CREW_ID };
    const run = async (argv: string[]) => {
      const harness = createTestRuntime(handler, { env });
      const code = await runCli(['node', 'ton', ...argv], '/tmp', harness.runtime);
      return { code, out: harness.output.stdout, err: harness.output.stderr };
    };

    const ls = await run(['memory', 'ls', '--kind', 'decision', '-q', 'Postgres', '--ai']);
    expect(ls.code).toBe(0);
    expect(ls.out).toContain('Captain Memory');
    expect(ls.out).toContain('1111aaaa');
    expect(ls.out).toContain('Postgres is the durable source of truth');

    const added = await run([
      'memory',
      'add',
      'Postgres is the durable source of truth',
      '--kind',
      'decision',
      '--pin',
      '--detail',
      'Rationale',
      '--ai',
    ]);
    expect(added.code).toBe(0);
    expect(added.out).toContain('Saved decision memory 1111aaaa [pinned]');

    const shown = await run(['memory', 'show', '1111aaaa', '--ai']);
    expect(shown.code).toBe(0);
    expect(shown.out).toContain('Survives Cloud sandbox reclaim');

    const edited = await run(['memory', 'edit', '1111aaaa', '--archive', '--ai']);
    expect(edited.code).toBe(0);
    expect(edited.out).toContain('Updated memory 1111aaaa');
    expect(edited.out).toContain('archived');

    const removed = await run(['memory', 'rm', '1111aaaa', '--ai']);
    expect(removed.code).toBe(0);
    expect(removed.out).toContain('Deleted memory 1111aaaa');

    const botAlias = await run(['bot', 'memory', 'ls', '--ai']);
    expect(botAlias.code).toBe(0);
    expect(botAlias.out).toContain('Captain Memory');

    expect(seen.some((r) => r.query.get('kind') === 'decision' && r.query.get('q') === 'Postgres')).toBe(true);
  });

  test('crew resolves parent captain from $TON618_THREAD_ID when $TON618_CAPTAIN_ID is unset', async () => {
    const handler: MockRouteHandler = (req) => {
      if (req.method === 'GET' && req.path === `/api/threads/${CREW_ID}`) {
        return {
          body: {
            thread: { id: CREW_ID, captainId: CAP_ID, isCaptain: false },
            turns: [],
          },
        };
      }
      if (req.method === 'POST' && req.path === `/api/captains/${CAP_ID}/memory`) {
        return {
          status: 201,
          body: { entry: SAMPLE_ENTRY, created: true, counts: COUNTS },
        };
      }
      return { status: 404, body: { error: `nf ${req.path}` } };
    };

    const harness = createTestRuntime(handler, {
      env: { TON618_THREAD_ID: CREW_ID },
    });
    const code = await runCli(
      ['node', 'ton', 'memory', 'add', 'Crew learning', '--kind', 'learning', '--ai'],
      '/tmp',
      harness.runtime,
    );
    expect(code).toBe(0);
    expect(harness.output.stdout).toContain('Saved decision memory');
  });

  test('rejects invalid --kind cleanly', async () => {
    const harness = createTestRuntime(() => ({ status: 200, body: {} }), {
      env: { TON618_CAPTAIN_ID: CAP_ID },
    });
    const code = await runCli(
      ['node', 'ton', 'memory', 'add', 'Note', '--kind', 'bogus', '--ai'],
      '/tmp',
      harness.runtime,
    );
    expect(code).toBe(1);
    expect(harness.output.stderr).toContain('Invalid memory kind "bogus"');
  });
});
