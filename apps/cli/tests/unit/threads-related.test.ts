import { describe, expect, test } from 'bun:test';
import type { RelatedThreads } from '@galaxia/core/protocol';
import { runCli } from '../../src/cli/app';
import { buildAgentContext, RELATED_HINT } from '../../src/cli/agent-context';
import { formatRelatedThreadsText } from '../../src/commands/threads/related';
import { createTestRuntime } from './helpers';

const NOW = new Date('2026-12-10T00:00:00.000Z');
const SELF_ID = '5e1f0000-1111-4111-8111-111111111111';

const RELATED: RelatedThreads = {
  threadId: SELF_ID,
  code: 'TH-12',
  items: [
    {
      threadId: 'a0000000-0000-4000-8000-000000000001',
      code: 'TH-14',
      title: 'Auth API layer',
      status: 'running',
      liveActive: true,
      role: 'crew',
      relations: ['fellow crew', 'sub-issue TON-9'],
      branch: 'galaxia/ton-9-auth',
      issueCode: 'TON-9',
      nowDoing: 'Bash: go test ./internal/auth',
    },
    {
      threadId: 'a0000000-0000-4000-8000-000000000002',
      code: 'TH-15',
      title: 'Docs pass',
      status: 'awaiting_question',
      needsYou: true,
      liveActive: false,
      role: 'crew',
      relations: ['fellow crew'],
      issueCode: 'TON-11',
      nowDoing: 'Which docs site should I update?',
    },
    {
      threadId: 'a0000000-0000-4000-8000-000000000003',
      code: 'TH-3',
      title: 'Lead bot',
      status: 'idle',
      liveActive: false,
      role: 'bot',
      relations: ['captain'],
      branch: 'main',
      lastActivityAt: '2026-12-09T23:40:00Z',
    },
  ],
  truncated: true,
};

describe('galaxia threads related', () => {
  test('formatter: one line per thread, relations, issue, branch, now doing', () => {
    expect(formatRelatedThreadsText(RELATED, false, NOW).split('\n')).toEqual([
      'Related to TH-12 (3+), running first:',
      '  TH-14 [running] Auth API layer (fellow crew, sub-issue TON-9; galaxia/ton-9-auth) - Bash: go test ./internal/auth',
      '  TH-15 [needs you (awaiting_question)] Docs pass (fellow crew; TON-11) - Which docs site should I update?',
      '  TH-3 [idle] Lead bot (captain) - active 20m ago',
      'Peek at one with `galaxia threads peek <code>`; message it with `galaxia threads tell <code> "..."`.',
    ]);
    expect(formatRelatedThreadsText({ threadId: SELF_ID, code: 'TH-12', items: [] }, false, NOW)).toBe(
      'Related to TH-12 (0): none (no captain, fellow crew, shared issue or branch)'
    );
  });

  test('defaults to $GALAXIA_THREAD_ID, forwards --limit, prints --json raw', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ path }) => (path === `/api/threads/${SELF_ID}/related` || path === '/api/threads/TH-12/related'
        ? { body: RELATED }
        : { status: 404, body: { code: 'not_found', error: 'thread not found' } }),
      { env: { GALAXIA_THREAD_ID: SELF_ID } }
    );
    expect(await runCli(['node', 'galaxia', 'threads', 'related', '--ai', '--limit', '5'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Related to TH-12 (3+), running first:');
    expect(requests[0]).toMatchObject({ path: `/api/threads/${SELF_ID}/related`, query: '?limit=5' });

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'threads', 'related', 'TH-12', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).items).toHaveLength(3);
    expect(requests.at(-1)?.path).toBe('/api/threads/TH-12/related');

    expect(await runCli(['node', 'galaxia', 'threads', 'related', '--limit', '0'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--limit must be a whole number 1..50');
  });

  test('outside a thread it asks for a thread', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: RELATED }));
    expect(await runCli(['node', 'galaxia', 'threads', 'related'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('$GALAXIA_THREAD_ID is unset');
    expect(requests).toHaveLength(0);
  });
});

describe('agent-context related section', () => {
  test('inside a thread it carries the related threads', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ path }) => (path === `/api/threads/${SELF_ID}/related` ? { body: RELATED } : { status: 500, body: {} }),
      { env: { GALAXIA_THREAD_ID: SELF_ID } }
    );
    expect(await runCli(['node', 'galaxia', 'agent-context'], '/repo', runtime)).toBe(0);
    expect(requests).toEqual([expect.objectContaining({ path: `/api/threads/${SELF_ID}/related`, query: '?limit=8' })]);
    const schema = JSON.parse(output.stdout) as ReturnType<typeof buildAgentContext>;
    expect(schema.related).toEqual({
      hint: RELATED_HINT,
      thread: 'TH-12',
      threads: [
        { code: 'TH-14', title: 'Auth API layer', status: 'running', relations: ['fellow crew', 'sub-issue TON-9'], nowDoing: 'Bash: go test ./internal/auth' },
        { code: 'TH-15', title: 'Docs pass', status: 'needs_you:awaiting_question', relations: ['fellow crew'], nowDoing: 'Which docs site should I update?' },
        { code: 'TH-3', title: 'Lead bot', status: 'idle', relations: ['captain'] },
      ],
      truncated: true,
    });
    const threads = schema.commands.find((c) => c.command === 'threads');
    expect(threads?.subcommands.map((s) => s.name)).toEqual(expect.arrayContaining(['peek', 'related']));
  });

  test('a server error or --offline leaves related out', async () => {
    const failing = createTestRuntime(() => ({ status: 500, body: { error: 'boom' } }), {
      env: { GALAXIA_THREAD_ID: SELF_ID },
    });
    expect(await runCli(['node', 'galaxia', 'agent-context'], '/repo', failing.runtime)).toBe(0);
    expect('related' in JSON.parse(failing.output.stdout)).toBe(false);

    const offline = createTestRuntime(() => ({ body: RELATED }), { env: { GALAXIA_THREAD_ID: SELF_ID } });
    expect(await runCli(['node', 'galaxia', 'agent-context', '--offline'], '/repo', offline.runtime)).toBe(0);
    expect(offline.requests).toHaveLength(0);
    expect('related' in JSON.parse(offline.output.stdout)).toBe(false);
  });
});
