import { describe, expect, test } from 'bun:test';
import type { Issue, IssueDetail, IssueEvent } from '@galaxia/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import {
  describeIssueEvent,
  findIssueLink,
  formatIssueChildrenText,
  formatIssueDetailText,
  formatIssueDue,
  formatIssueListText,
  parseGitHubPRUrl,
} from './issues';

const PROJ_ID = '11111111-1111-4111-8111-111111111111';
const BOT_ID = '22222222-2222-4222-8222-222222222222';
const THREAD_ID = '33333333-3333-4333-8333-333333333333';
const ISSUE_1_ID = 'aaaa1111-0000-4000-8000-000000000001';
const ISSUE_2_ID = 'bbbb2222-0000-4000-8000-000000000002';

const ISSUE_1: Issue = {
  id: ISSUE_1_ID,
  projectId: PROJ_ID,
  captainId: BOT_ID,
  code: 'TON-12',
  number: 12,
  title: 'Implement stacked diff restack',
  description: 'Support bottom-up topological restacking for PR stacks.',
  status: 'in_progress',
  priority: 'high',
  assignedThreadId: THREAD_ID,
  labels: ['cli', 'git'],
  subIssueCount: 2,
  subIssueDoneCount: 1,
  links: [
    {
      id: 'lnk-thread-1',
      issueId: ISSUE_1_ID,
      kind: 'thread',
      threadId: THREAD_ID,
      threadCode: 'TH-7',
      threadTitle: 'Stack worker',
      threadStatus: 'running',
      createdAt: '2026-12-09T23:00:00Z',
    },
    {
      id: 'lnk-pr-1',
      issueId: ISSUE_1_ID,
      kind: 'pr',
      repo: 'acme/galaxia',
      prNumber: 42,
      prUrl: 'https://github.com/acme/galaxia/pull/42',
      createdAt: '2026-12-09T23:10:00Z',
    },
  ],
  createdAt: '2026-12-09T22:00:00Z',
  updatedAt: '2026-12-09T23:30:00Z',
};

const ISSUE_2: Issue = {
  id: ISSUE_2_ID,
  projectId: PROJ_ID,
  code: 'TON-13',
  number: 13,
  title: 'Add dry-run output',
  status: 'done',
  priority: 'normal',
  parentIssueId: ISSUE_1_ID,
  createdAt: '2026-12-09T22:30:00Z',
  updatedAt: '2026-12-09T23:15:00Z',
};

const DETAIL_1: IssueDetail = {
  issue: ISSUE_1,
  links: ISSUE_1.links ?? [],
  subIssues: [ISSUE_2],
  comments: [
    {
      id: 'cmt-1',
      issueId: ISSUE_1_ID,
      authorKind: 'bot',
      authorId: BOT_ID,
      authorName: 'Ops Bot',
      body: 'Assigned to crew thread TH-7.\nTracking PR #42.',
      createdAt: '2026-12-09T23:20:00Z',
      updatedAt: '2026-12-09T23:20:00Z',
    },
  ],
};

const EVENTS_1: IssueEvent[] = [
  {
    id: 'ev-1',
    issueId: ISSUE_1_ID,
    kind: 'created',
    actorKind: 'bot',
    actorId: BOT_ID,
    actorName: 'Scout',
    createdAt: '2026-12-09T22:00:00Z',
  },
  {
    id: 'ev-2',
    issueId: ISSUE_1_ID,
    kind: 'status_changed',
    actorKind: 'bot',
    actorId: BOT_ID,
    actorName: 'Scout',
    from: 'todo',
    to: 'in_progress',
    createdAt: '2026-12-09T22:05:00Z',
  },
  {
    id: 'ev-3',
    issueId: ISSUE_1_ID,
    kind: 'assignee_changed',
    actorKind: 'bot',
    actorId: BOT_ID,
    actorName: 'Scout',
    to: THREAD_ID,
    data: { threadCode: 'TH-7', threadTitle: 'Stack worker' },
    createdAt: '2026-12-09T22:06:00Z',
  },
  {
    id: 'ev-4',
    issueId: ISSUE_1_ID,
    kind: 'commented',
    actorKind: 'thread',
    actorId: THREAD_ID,
    actorName: 'TH-7',
    commentId: 'cmt-1',
    createdAt: '2026-12-09T23:20:00Z',
  },
  {
    id: 'ev-5',
    issueId: ISSUE_1_ID,
    kind: 'linked',
    actorKind: 'thread',
    actorId: THREAD_ID,
    actorName: 'TH-7',
    data: { prUrl: 'https://github.com/acme/galaxia/pull/42', repo: 'acme/galaxia', prNumber: 42 },
    createdAt: '2026-12-09T23:30:00Z',
  },
  {
    id: 'ev-6',
    issueId: ISSUE_1_ID,
    kind: 'due_changed',
    actorKind: 'user',
    actorName: 'Owner',
    to: '2026-12-20T00:00:00Z',
    createdAt: '2026-12-09T23:40:00Z',
  },
];

const notFound = { status: 404, body: { error: 'not found' } };

describe('galaxia issues command', () => {
  test('`galaxia issues list` renders table columns and forwards filters; aliases `issue` and `iss` work', async () => {
    const { runtime, output, requests } = createTestRuntime(({ path }) => {
      if (path === '/api/projects') {
        return {
          body: [{ id: PROJ_ID, name: 'Galaxia', slug: 'galaxia', targetId: 'local-target', cwd: '/repo', createdAt: '', updatedAt: '' }],
        };
      }
      if (path === `/api/issues/TON-12`) return { body: DETAIL_1 };
      if (path === '/api/issues') return { body: [ISSUE_1, ISSUE_2] };
      return notFound;
    }, { env: { GALAXIA_CAPTAIN_ID: BOT_ID, GALAXIA_THREAD_ID: THREAD_ID } });

    const code = await runCli(
      [
        'node',
        'galaxia',
        'issues',
        'list',
        '--project',
        'galaxia',
        '--captain',
        'me',
        '--status',
        'open',
        '--parent',
        'TON-12',
        '--root',
        '--thread',
        'me',
        '-q',
        'restack',
        '--limit',
        '25',
      ],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    const plain = stripAnsi(output.stdout);
    expect(plain).toContain('Issues (2):');
    expect(plain).toMatch(/CODE\s+STATUS\s+PRI\s+TITLE\s+SUBS\s+THREAD\s+PRS/);
    expect(plain).toMatch(/TON-12\s+in_progress\s+high\s+Implement stacked diff restack\s+1\/2\s+TH-7\s+#42/);
    expect(plain).toMatch(/TON-13\s+done\s+normal\s+Add dry-run output\s+-\s+-\s+-/);

    const listReq = requests.find((r) => r.path === '/api/issues');
    const q = new URLSearchParams(listReq?.query);
    expect(q.get('projectId')).toBe(PROJ_ID);
    expect(q.get('captainId')).toBe(BOT_ID);
    expect(q.get('status')).toBe('open');
    expect(q.get('parentIssueId')).toBe(ISSUE_1_ID);
    expect(q.get('rootOnly')).toBe('true');
    expect(q.get('threadId')).toBe(THREAD_ID);
    expect(q.get('q')).toBe('restack');
    expect(q.get('limit')).toBe('25');

    // Aliases `iss ls` and `issue --json`
    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'iss', 'ls', '--ai'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('TON-12');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'issue', 'list', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toHaveLength(2);
  });

  test('`galaxia issues show` displays metadata, description, sub-issues, links, and comments', async () => {
    const { runtime, output, requests } = createTestRuntime(({ path }) => {
      if (path === '/api/issues/TON-12') return { body: DETAIL_1 };
      if (path === '/api/issues') return { body: [ISSUE_1, ISSUE_2] };
      if (path === `/api/issues/${ISSUE_1_ID}`) return { body: DETAIL_1 };
      return notFound;
    });

    expect(await runCli(['node', 'galaxia', 'issues', 'show', 'ton-12'], '/repo', runtime)).toBe(0);
    const plain = stripAnsi(output.stdout);
    expect(plain).toContain('TON-12  Implement stacked diff restack');
    expect(plain).toContain(`ID:        ${ISSUE_1_ID}`);
    expect(plain).toContain('Status:    in_progress');
    expect(plain).toContain('Priority:  high');
    expect(plain).toContain('Labels:    cli, git');
    expect(plain).toContain('Description:');
    expect(plain).toContain('Support bottom-up topological restacking');
    expect(plain).toContain('Sub-issues (1/1 done):');
    expect(plain).toContain('TON-13');
    expect(plain).toContain('Links (2):');
    expect(plain).toContain('[thread] TH-7');
    expect(plain).toContain('id=lnk-thread-1');
    expect(plain).toContain('[pr] acme/galaxia#42 https://github.com/acme/galaxia/pull/42');
    expect(plain).toContain('Comments (1):');
    expect(plain).toContain('Ops Bot');
    expect(plain).toContain('Tracking PR #42.');

    // Short UUID prefix lookup resolves via listIssues
    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'get', 'aaaa1111', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).issue.code).toBe('TON-12');
    expect(requests.map((r) => r.path)).toEqual([
      '/api/issues/TON-12',
      '/api/issues',
      `/api/issues/${ISSUE_1_ID}`,
    ]);
  });

  test('`galaxia issues create` defaults --project from $GALAXIA_PROJECT_ID and --captain from $GALAXIA_BOT_ID', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'GET' && path === '/api/issues/TON-12') return { body: DETAIL_1 };
        if (method === 'POST' && path === '/api/issues') {
          const input = body as Record<string, unknown>;
          return {
            status: 201,
            body: {
              ...ISSUE_2,
              title: String(input.title),
              projectId: input.projectId,
              captainId: input.captainId,
              status: input.status ?? 'todo',
              priority: input.priority ?? 'none',
            },
          };
        }
        return notFound;
      },
      {
        env: {
          GALAXIA_PROJECT_ID: PROJ_ID,
          GALAXIA_BOT_ID: BOT_ID,
          GALAXIA_THREAD_ID: THREAD_ID,
        },
      }
    );

    const code = await runCli(
      [
        'node',
        'galaxia',
        'issues',
        'create',
        '--title',
        'Ship PR restack',
        '--description',
        'Rebase stacks cleanly',
        '--status',
        'in_progress',
        '--priority',
        'urgent',
        '--parent',
        'TON-12',
        '--assign',
        'me',
        '--labels',
        'cli,prs',
      ],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(output.stdout).toContain('Created issue TON-13');
    expect(output.stdout).toContain('status=in_progress');
    expect(output.stdout).toContain('priority=urgent');

    const post = requests.find((r) => r.method === 'POST' && r.path === '/api/issues');
    expect(post?.body).toEqual({
      title: 'Ship PR restack',
      projectId: PROJ_ID,
      captainId: BOT_ID,
      description: 'Rebase stacks cleanly',
      status: 'in_progress',
      priority: 'urgent',
      parentIssueId: ISSUE_1_ID,
      assignedThreadId: THREAD_ID,
      labels: ['cli', 'prs'],
    });
  });

  test('`galaxia issues update` patches fields and supports clearing parent/assign with "none"', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path, body }) => {
      if (method === 'PATCH' && path === '/api/issues/TON-12') {
        const patch = body as Record<string, unknown>;
        return {
          body: {
            ...ISSUE_1,
            status: (patch.status as Issue['status']) ?? ISSUE_1.status,
            priority: (patch.priority as Issue['priority']) ?? ISSUE_1.priority,
            title: (patch.title as string) ?? ISSUE_1.title,
          },
        };
      }
      return notFound;
    });

    const code = await runCli(
      [
        'node',
        'galaxia',
        'issues',
        'update',
        'TON-12',
        '--status',
        'in_review',
        '--priority',
        'low',
        '--parent',
        'none',
        '--assign',
        'none',
        '--labels',
        'reviewed,ready',
      ],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(output.stdout).toContain('Updated issue TON-12');
    expect(requests[0]?.body).toEqual({
      status: 'in_review',
      priority: 'low',
      parentIssueId: null,
      assignedThreadId: null,
      labels: ['reviewed', 'ready'],
    });

    // Rejects update with no fields
    output.stderr = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'update', 'TON-12'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No update fields specified');
  });

  test('`galaxia issues delete` / `rm` deletes issue by code', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'DELETE' && path === '/api/issues/TON-12') return { status: 204 };
      return notFound;
    });

    expect(await runCli(['node', 'galaxia', 'issues', 'rm', 'TON-12'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Deleted issue TON-12.');
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({ method: 'DELETE', path: '/api/issues/TON-12' });

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'delete', 'TON-12', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual({ ok: true, issue: 'TON-12', action: 'delete' });
  });

  test('`galaxia issues link` & `unlink` support threads, PR URLs, and repo+pr-number', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'POST' && path === '/api/issues/TON-12/links') {
          const input = body as Record<string, unknown>;
          return {
            status: 201,
            body: {
              id: 'lnk-99',
              issueId: ISSUE_1_ID,
              kind: input.kind,
              threadId: input.threadId,
              repo: input.repo,
              prNumber: input.prNumber,
              prUrl: input.prUrl,
              createdAt: '2026-12-10T00:00:00Z',
            },
          };
        }
        if (method === 'DELETE' && path === '/api/issues/TON-12/links/lnk-99') {
          return { status: 204 };
        }
        if (method === 'GET' && path === '/api/issues/TON-12') {
          const prLink = {
            id: 'lnk-99',
            issueId: ISSUE_1_ID,
            kind: 'pr' as const,
            repo: 'acme/galaxia',
            prNumber: 55,
            prUrl: 'https://github.com/acme/galaxia/pull/55',
            createdAt: '2026-12-10T00:00:00Z',
          };
          return { body: { ...DETAIL_1, links: [...DETAIL_1.links, prLink] } };
        }
        return notFound;
      },
      { env: { GALAXIA_THREAD_ID: THREAD_ID } }
    );

    expect(await runCli(['node', 'galaxia', 'issues', 'link', 'TON-12', '--thread', 'me'], '/repo', runtime)).toBe(0);
    expect(requests[0]?.body).toEqual({ kind: 'thread', threadId: THREAD_ID });

    expect(
      await runCli(
        ['node', 'galaxia', 'issues', 'link', 'TON-12', '--pr', 'https://github.com/acme/galaxia/pull/55'],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests[1]?.body).toEqual({
      kind: 'pr',
      prUrl: 'https://github.com/acme/galaxia/pull/55',
      repo: 'acme/galaxia',
      prNumber: 55,
    });

    expect(
      await runCli(
        ['node', 'galaxia', 'issues', 'link', 'TON-12', '--repo', 'acme/galaxia', '--pr-number', '77'],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests[2]?.body).toEqual({
      kind: 'pr',
      prUrl: 'https://github.com/acme/galaxia/pull/77',
      repo: 'acme/galaxia',
      prNumber: 77,
    });

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'unlink', 'TON-12', 'lnk-99'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Removed link lnk-99 (PR #55) from issue TON-12.');

    // Rejects passing both --thread and --pr
    output.stderr = '';
    expect(
      await runCli(
        ['node', 'galaxia', 'issues', 'link', 'TON-12', '--thread', 'me', '--pr', 'https://github.com/acme/galaxia/pull/1'],
        '/repo',
        runtime
      )
    ).toBe(1);
    expect(output.stderr).toContain('not both');
  });

  test('`galaxia issues comment` posts comment and attaches thread/bot author when in session', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'POST' && path === '/api/issues/TON-12/comments') {
          return {
            status: 201,
            body: {
              id: 'cmt-12345678',
              issueId: ISSUE_1_ID,
              authorKind: 'thread',
              authorId: THREAD_ID,
              body: (body as { body: string }).body,
              createdAt: '2026-12-10T00:00:00Z',
              updatedAt: '2026-12-10T00:00:00Z',
            },
          };
        }
        return notFound;
      },
      { env: { GALAXIA_THREAD_ID: THREAD_ID } }
    );

    expect(
      await runCli(['node', 'galaxia', 'issues', 'comment', 'TON-12', 'All', 'checks', 'passing'], '/repo', runtime)
    ).toBe(0);
    expect(output.stdout).toContain('Added comment cmt-1234 on issue TON-12.');
    expect(requests[0]?.body).toEqual({
      body: 'All checks passing',
      authorKind: 'thread',
      authorId: THREAD_ID,
    });
  });

  test('`galaxia issues import-github` parses numbers/state and prints imported table', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/projects') {
        return {
          body: [{ id: PROJ_ID, name: 'Galaxia', slug: 'galaxia', targetId: 'local-target', cwd: '/repo', createdAt: '', updatedAt: '' }],
        };
      }
      if (method === 'POST' && path === '/api/issues/import-github') {
        return { status: 201, body: [ISSUE_1] };
      }
      return notFound;
    }, { env: { GALAXIA_CAPTAIN_ID: BOT_ID } });

    const code = await runCli(
      [
        'node',
        'galaxia',
        'issues',
        'import-github',
        '--project',
        'galaxia',
        '--captain',
        'me',
        '--state',
        'open',
        '--numbers',
        '10,12,15',
      ],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(output.stdout).toContain('Imported 1 GitHub issue:');
    expect(output.stdout).toContain('TON-12');
    const post = requests.find((r) => r.method === 'POST');
    expect(post?.body).toEqual({
      projectId: PROJ_ID,
      captainId: BOT_ID,
      state: 'open',
      numbers: [10, 12, 15],
    });
  });

  test('validates status/priority/numbers and formats helpers cleanly', async () => {
    expect(parseGitHubPRUrl('https://github.com/org/app/pull/123')).toEqual({
      repo: 'org/app',
      prNumber: 123,
    });
    expect(parseGitHubPRUrl('https://example.com/not-a-pr')).toEqual({});
    expect(formatIssueListText([], false)).toContain('(no issues found)');
    expect(formatIssueDetailText(DETAIL_1, false, new Date('2026-12-10T00:00:00Z'))).toContain('TON-12');

    const { runtime, output } = createTestRuntime(() => notFound);
    expect(await runCli(['node', 'galaxia', 'issues', 'list', '--status', 'bogus'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--status must be one of');

    output.stderr = '';
    expect(
      await runCli(['node', 'galaxia', 'issues', 'create', '--title', 'X', '--priority', 'p0'], '/repo', runtime)
    ).toBe(1);
    expect(output.stderr).toContain('--priority must be one of');

    output.stderr = '';
    expect(
      await runCli(['node', 'galaxia', 'issues', 'import-github', '--project', PROJ_ID, '--numbers', '1,abc'], '/repo', runtime)
    ).toBe(1);
    expect(output.stderr).toContain('--numbers must be a comma-separated list');
  });
  test('`galaxia issues list` defaults to the current bot; --all, --captain and --project lift it', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ path }) => {
        if (path === '/api/projects') {
          return {
            body: [{ id: PROJ_ID, name: 'Galaxia', slug: 'galaxia', targetId: 'local-target', cwd: '/repo', createdAt: '', updatedAt: '' }],
          };
        }
        if (path === '/api/issues') return { body: [ISSUE_1] };
        return notFound;
      },
      { env: { GALAXIA_BOT_ID: BOT_ID, GALAXIA_CAPTAIN_ID: BOT_ID, GALAXIA_THREAD_ID: BOT_ID } }
    );
    const lastListQuery = () =>
      new URLSearchParams(requests.filter((r) => r.path === '/api/issues').at(-1)?.query);

    expect(await runCli(['node', 'galaxia', 'issues', 'list'], '/repo', runtime)).toBe(0);
    expect(lastListQuery().get('captainId')).toBe(BOT_ID);
    expect(stripAnsi(output.stdout)).toContain("this bot's issues; pass --all for every issue");

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'list', '--all'], '/repo', runtime)).toBe(0);
    expect(lastListQuery().has('captainId')).toBe(false);
    expect(output.stdout).not.toContain('pass --all');

    expect(await runCli(['node', 'galaxia', 'issues', 'list', '--project', 'galaxia'], '/repo', runtime)).toBe(0);
    expect(lastListQuery().has('captainId')).toBe(false);
    expect(lastListQuery().get('projectId')).toBe(PROJ_ID);

    const OTHER_BOT = '44444444-4444-4444-8444-444444444444';
    expect(await runCli(['node', 'galaxia', 'issues', 'list', '--captain', OTHER_BOT], '/repo', runtime)).toBe(0);
    expect(lastListQuery().get('captainId')).toBe(OTHER_BOT);
  });

  test('`galaxia issues list` in a bot that only exports $GALAXIA_CAPTAIN_ID (= its thread) still defaults; crew threads do not', async () => {
    const bot = createTestRuntime(
      ({ path }) => (path === '/api/issues' ? { body: [] } : notFound),
      { env: { GALAXIA_CAPTAIN_ID: BOT_ID, GALAXIA_THREAD_ID: BOT_ID } }
    );
    expect(await runCli(['node', 'galaxia', 'issues', 'list'], '/repo', bot.runtime)).toBe(0);
    expect(new URLSearchParams(bot.requests[0]?.query).get('captainId')).toBe(BOT_ID);

    // A crew thread's $GALAXIA_CAPTAIN_ID is its bot, not itself: no default scope.
    const crew = createTestRuntime(
      ({ path }) => (path === '/api/issues' ? { body: [] } : notFound),
      { env: { GALAXIA_CAPTAIN_ID: BOT_ID, GALAXIA_THREAD_ID: THREAD_ID } }
    );
    expect(await runCli(['node', 'galaxia', 'issues', 'list'], '/repo', crew.runtime)).toBe(0);
    expect(new URLSearchParams(crew.requests[0]?.query).has('captainId')).toBe(false);
  });

  test('`galaxia issues list --assignee me --mentions me` sends the calling thread; codes resolve', async () => {
    const { runtime, requests } = createTestRuntime(
      ({ path }) => {
        if (path === '/api/issues') return { body: [ISSUE_1] };
        if (path === '/api/threads/TH-7/activity') return { body: { threadId: THREAD_ID, code: 'TH-7' } };
        return notFound;
      },
      { env: { GALAXIA_THREAD_ID: THREAD_ID, GALAXIA_CAPTAIN_ID: BOT_ID } }
    );
    expect(
      await runCli(['node', 'galaxia', 'issues', 'list', '--assignee', 'me', '--mentions', 'me'], '/repo', runtime)
    ).toBe(0);
    let q = new URLSearchParams(requests.find((r) => r.path === '/api/issues')?.query);
    expect(q.get('assignee')).toBe(THREAD_ID);
    expect(q.get('mentions')).toBe(THREAD_ID);
    expect(q.has('captainId')).toBe(false);

    // --assignee keeps a thread code for the server; --mentions resolves it to the thread id.
    requests.length = 0;
    expect(
      await runCli(['node', 'galaxia', 'issues', 'list', '--assignee', 'th-7', '--mentions', 'TH-7'], '/repo', runtime)
    ).toBe(0);
    q = new URLSearchParams(requests.find((r) => r.path === '/api/issues')?.query);
    expect(q.get('assignee')).toBe('TH-7');
    expect(q.get('mentions')).toBe(THREAD_ID);
  });

  test('`galaxia issues create --assign me` inside a bot assigns the bot; --due and needs_you are sent', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'POST' && path === '/api/issues') {
          const input = body as Record<string, unknown>;
          return {
            status: 201,
            body: { ...ISSUE_2, status: input.status, priority: input.priority ?? 'normal', dueAt: '2026-12-20T00:00:00Z' },
          };
        }
        return notFound;
      },
      { env: { GALAXIA_BOT_ID: BOT_ID, GALAXIA_CAPTAIN_ID: BOT_ID, GALAXIA_THREAD_ID: BOT_ID } }
    );
    expect(
      await runCli(
        ['node', 'galaxia', 'issues', 'create', '--title', 'Pick a region', '--assign', 'me', '--status', 'needs-you', '--priority', 'normal', '--due', '2026-12-20'],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests[0]?.body).toEqual({
      title: 'Pick a region',
      captainId: BOT_ID,
      status: 'needs_you',
      priority: 'normal',
      assignedThreadId: BOT_ID,
      dueAt: '2026-12-20',
    });
    expect(output.stdout).toContain('status=needs_you');
    expect(output.stdout).toContain('due=2026-12-20');

    // RFC3339 passes through as typed; junk is rejected before any request.
    expect(
      await runCli(['node', 'galaxia', 'issues', 'create', '--title', 'X', '--due', '2026-12-20T17:00:00+08:00'], '/repo', runtime)
    ).toBe(0);
    expect((requests[1]?.body as Record<string, unknown>).dueAt).toBe('2026-12-20T17:00:00+08:00');
    output.stderr = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'create', '--title', 'X', '--due', 'friday'], '/repo', runtime)).toBe(1);
    expect(await runCli(['node', 'galaxia', 'issues', 'create', '--title', 'X', '--due', '2026-02-30'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--due must be YYYY-MM-DD');
    expect(requests).toHaveLength(2);
  });

  test('`galaxia issues update` sets and clears --due and accepts needs_you aliases and legacy priorities', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path, body }) => {
      if (method === 'PATCH' && path === '/api/issues/TON-12') {
        return { body: { ...ISSUE_1, ...(body as Partial<Issue>) } };
      }
      if (method === 'GET' && path === '/api/issues') return { body: [] };
      return notFound;
    });
    expect(await runCli(['node', 'galaxia', 'issues', 'update', 'TON-12', '--due', '2026-12-31'], '/repo', runtime)).toBe(0);
    expect(requests[0]?.body).toEqual({ dueAt: '2026-12-31' });

    expect(await runCli(['node', 'galaxia', 'issues', 'update', 'TON-12', '--due', 'none'], '/repo', runtime)).toBe(0);
    expect(requests[1]?.body).toEqual({ dueAt: null });

    expect(
      await runCli(['node', 'galaxia', 'issues', 'update', 'TON-12', '--status', 'needs_you', '--priority', 'medium'], '/repo', runtime)
    ).toBe(0);
    expect(requests[2]?.body).toEqual({ status: 'needs_you', priority: 'normal' });

    expect(await runCli(['node', 'galaxia', 'issues', 'update', 'TON-12', '--status', 'blocked'], '/repo', runtime)).toBe(0);
    expect(requests[3]?.body).toEqual({ status: 'needs_you' });

    expect(await runCli(['node', 'galaxia', 'issues', 'list', '--status', 'needs-you'], '/repo', runtime)).toBe(0);
    expect(new URLSearchParams(requests[4]?.query).get('status')).toBe('needs_you');
  });

  test('`galaxia issues events` prints a compact timeline and --json passes events through', async () => {
    const { runtime, output, requests } = createTestRuntime(({ path, query }) => {
      if (path === '/api/issues/TON-12/events') {
        return { body: query.get('filter') === 'comments' ? EVENTS_1.filter((e) => e.kind === 'commented') : EVENTS_1 };
      }
      if (path === '/api/issues/TON-12') return { body: DETAIL_1 };
      return notFound;
    });

    expect(await runCli(['node', 'galaxia', 'issues', 'events', 'ton-12'], '/repo', runtime)).toBe(0);
    const plain = stripAnsi(output.stdout);
    expect(plain).toContain('Events for TON-12 (6):');
    expect(plain).toMatch(/2h ago\s+Scout\s+created the issue/);
    expect(plain).toMatch(/Scout\s+changed status todo \u2192 in_progress/);
    expect(plain).toMatch(/Scout\s+assigned TH-7/);
    // The comment body comes from the issue detail when the event has no excerpt.
    expect(plain).toMatch(/TH-7\s+commented: Assigned to crew thread TH-7\. Tracking PR #42\./);
    expect(plain).toMatch(/TH-7\s+linked PR acme\/galaxia#42/);
    expect(plain).toMatch(/Owner\s+set due 2026-12-20/);
    expect(requests.map((r) => r.path)).toEqual(['/api/issues/TON-12/events', '/api/issues/TON-12']);
    expect(new URLSearchParams(requests[0]?.query).has('filter')).toBe(false);

    output.stdout = '';
    requests.length = 0;
    expect(
      await runCli(['node', 'galaxia', 'issues', 'events', 'TON-12', '--filter', 'comments', '--json'], '/repo', runtime)
    ).toBe(0);
    expect(new URLSearchParams(requests[0]?.query).get('filter')).toBe('comments');
    expect(JSON.parse(output.stdout)).toEqual(EVENTS_1.filter((e) => e.kind === 'commented'));
    expect(requests).toHaveLength(1);

    output.stderr = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'events', 'TON-12', '--filter', 'bots'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--filter must be one of all, comments, agents');
  });

  test('`galaxia issues show` prints due date, needs-you and the last five events', async () => {
    const detail: IssueDetail = {
      ...DETAIL_1,
      issue: { ...ISSUE_1, status: 'needs_you', needsYou: true, dueAt: '2026-12-08T00:00:00Z' },
      events: EVENTS_1,
    };
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/issues/TON-12' ? { body: detail } : notFound
    );
    expect(await runCli(['node', 'galaxia', 'issues', 'show', 'TON-12'], '/repo', runtime)).toBe(0);
    const plain = stripAnsi(output.stdout);
    expect(plain).toContain('Status:    needs_you');
    expect(plain).toContain('Needs you: yes');
    expect(plain).toContain('Due:       2026-12-08 (2d overdue)');
    expect(plain).toContain('Recent activity (last 5 of 6; `galaxia issues events TON-12` for all):');
    expect(plain).not.toContain('created the issue');
    expect(plain).toContain('changed status todo \u2192 in_progress');
    expect(plain).toContain('set due 2026-12-20');

    // Derived needs-you (its thread waits on the owner) says why.
    const waiting = formatIssueDetailText(
      { ...DETAIL_1, issue: { ...ISSUE_1, needsYou: true } },
      false,
      new Date('2026-12-10T00:00:00Z')
    );
    expect(waiting).toContain('Needs you: yes (its thread is waiting on the owner)');
    expect(waiting).not.toContain('Recent activity');
  });

  test('list shows a DUE column only when an issue has a due date; event and due helpers', () => {
    expect(formatIssueListText([ISSUE_1, ISSUE_2], false)).not.toContain('DUE');
    const withDue = formatIssueListText([{ ...ISSUE_1, dueAt: '2026-12-20T00:00:00Z' }, ISSUE_2], false);
    expect(withDue).toMatch(/CODE\s+STATUS\s+PRI\s+TITLE\s+SUBS\s+THREAD\s+PRS\s+DUE/);
    expect(withDue).toMatch(/TON-12\s+.*#42\s+2026-12-20/);
    expect(withDue).toMatch(/TON-13\s+.*-\s+-$/m);

    const now = new Date('2026-12-10T12:00:00Z');
    expect(formatIssueDue('2026-12-10', now)).toBe('2026-12-10 (today)');
    expect(formatIssueDue('2026-12-20T00:00:00Z', now)).toBe('2026-12-20 (in 10d)');
    expect(formatIssueDue('2026-12-20T00:00:00Z', now, 'done')).toBe('2026-12-20');

    const base = { id: 'e', issueId: ISSUE_1_ID, actorKind: 'bot', createdAt: '2026-12-10T00:00:00Z' };
    expect(describeIssueEvent({ ...base, kind: 'unlinked', data: { threadCode: 'TH-3' } })).toBe('unlinked thread TH-3');
    expect(describeIssueEvent({ ...base, kind: 'commented', data: { excerpt: 'LGTM\nship it' } })).toBe('commented: LGTM ship it');
    expect(describeIssueEvent({ ...base, kind: 'due_changed', from: '2026-12-20T00:00:00Z' })).toBe('cleared the due date');
    expect(describeIssueEvent({ ...base, kind: 'priority_changed', from: 'normal', to: 'urgent' })).toBe(
      'changed priority normal \u2192 urgent'
    );
    expect(describeIssueEvent({ ...base, kind: 'something_new' })).toBe('something new');
  });
});

describe('galaxia issues: assign, status, children, unlink by target, create --parent', () => {
  const routes = ({ method, path, body, query }: { method: string; path: string; body?: unknown; query: URLSearchParams }) => {
    if (method === 'PATCH' && path === '/api/issues/TON-12') {
      const patch = body as Record<string, unknown>;
      return {
        body: {
          ...ISSUE_1,
          status: (patch.status as string) ?? ISSUE_1.status,
          assignedThreadId: patch.assignedThreadId === null ? undefined : ISSUE_1.assignedThreadId,
        },
      };
    }
    if (method === 'GET' && path === '/api/issues' && query.get('parentIssueId') === 'TON-12') {
      return { body: [ISSUE_2, { ...ISSUE_2, id: 'c3', code: 'TON-14', title: 'Docs', status: 'todo' }] };
    }
    if (method === 'GET' && path === '/api/issues/TON-12') return { body: DETAIL_1 };
    if (method === 'DELETE' && path.startsWith('/api/issues/TON-12/links/')) return { status: 204 };
    if (method === 'POST' && path === '/api/issues') {
      return { status: 201, body: { ...ISSUE_2, ...(body as object), code: 'TON-15' } };
    }
    return notFound;
  };

  test('`assign` takes TH-n, me and none; codes pass straight to the server', async () => {
    const { runtime, output, requests } = createTestRuntime(routes, { env: { GALAXIA_THREAD_ID: THREAD_ID } });
    expect(await runCli(['node', 'galaxia', 'issues', 'assign', 'ton-12', 'th-7'], '/repo', runtime)).toBe(0);
    expect(requests).toEqual([expect.objectContaining({ method: 'PATCH', path: '/api/issues/TON-12', body: { assignedThreadId: 'TH-7' } })]);
    expect(stripAnsi(output.stdout)).toContain('Assigned issue TON-12');
    expect(stripAnsi(output.stdout)).toContain('assignee=TH-7');

    expect(await runCli(['node', 'galaxia', 'issues', 'assign', 'TON-12', 'me', '--status', 'in-progress'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ assignedThreadId: THREAD_ID, status: 'in_progress' });

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'issues', 'assign', 'TON-12', 'none', '--json'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ assignedThreadId: null });
    expect(JSON.parse(output.stdout).code).toBe('TON-12');

    expect(await runCli(['node', 'galaxia', 'issues', 'assign', 'TON-12'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia issues assign <code|id> <TH-n|threadId|me|none>');
  });

  test('`status` sets one status and validates it', async () => {
    const { runtime, output, requests } = createTestRuntime(routes);
    expect(await runCli(['node', 'galaxia', 'issues', 'status', 'TON-12', 'needs-you'], '/repo', runtime)).toBe(0);
    expect(requests[0]).toMatchObject({ method: 'PATCH', body: { status: 'needs_you' } });
    expect(stripAnsi(output.stdout)).toContain('Updated issue TON-12');
    expect(stripAnsi(output.stdout)).toContain('status=needs_you');

    expect(await runCli(['node', 'galaxia', 'issues', 'status', 'TON-12', 'shipped'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--status must be one of needs_you, todo, in_progress, in_review, done, cancelled');
    expect(await runCli(['node', 'galaxia', 'issues', 'status', 'TON-12'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia issues status <code|id>');
    expect(requests).toHaveLength(1);
  });

  test('`children` lists sub-issues with a done count and forwards --status', async () => {
    const { runtime, output, requests } = createTestRuntime(routes);
    expect(await runCli(['node', 'galaxia', 'issues', 'children', 'TON-12', '--status', 'open'], '/repo', runtime)).toBe(0);
    const q = new URLSearchParams(requests[0]?.query);
    expect(q.get('parentIssueId')).toBe('TON-12');
    expect(q.get('status')).toBe('open');
    const plain = stripAnsi(output.stdout);
    expect(plain).toContain('Sub-issues of TON-12 (1/2 done):');
    expect(plain).toMatch(/TON-14\s+todo/);
    expect(formatIssueChildrenText('TON-9', [], false)).toContain('galaxia issues create --parent TON-9 --title "..."');
  });

  test('`create --parent` sends the parent id; `unlink` finds links by thread or PR', async () => {
    const { runtime, output, requests } = createTestRuntime(routes);
    expect(
      await runCli(['node', 'galaxia', 'issues', 'create', '--title', 'Child piece', '--parent', ISSUE_1_ID], '/repo', runtime)
    ).toBe(0);
    expect(requests[0]?.body).toMatchObject({ title: 'Child piece', parentIssueId: ISSUE_1_ID });
    expect(output.stdout).toContain('Created issue TON-15');

    expect(await runCli(['node', 'galaxia', 'issues', 'unlink', 'TON-12', '--thread', 'TH-7'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'DELETE', path: '/api/issues/TON-12/links/lnk-thread-1' });
    expect(output.stdout).toContain('Removed link lnk-thread-1 (thread TH-7) from issue TON-12. It is still assigned');

    expect(await runCli(['node', 'galaxia', 'issues', 'unlink', 'TON-12', '--pr', '#42'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.path).toBe('/api/issues/TON-12/links/lnk-pr-1');
    expect(await runCli(['node', 'galaxia', 'issues', 'unlink', 'TON-12', 'lnk-p'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.path).toBe('/api/issues/TON-12/links/lnk-pr-1');

    expect(await runCli(['node', 'galaxia', 'issues', 'unlink', 'TON-12', '--pr', '#7'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No matching link. Links on TON-12: lnk-thread-1 (thread TH-7), lnk-pr-1 (PR #42).');
    expect(await runCli(['node', 'galaxia', 'issues', 'unlink', 'TON-12', 'lnk-pr-1', '--pr', '#42'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia issues unlink');
  });

  test('findIssueLink matches ids, prefixes, threads and PR URLs', () => {
    const links = DETAIL_1.links;
    expect(findIssueLink(links, 'TON-12', { linkId: 'LNK-PR-1' }).id).toBe('lnk-pr-1');
    expect(findIssueLink(links, 'TON-12', { threadId: THREAD_ID }).id).toBe('lnk-thread-1');
    expect(findIssueLink(links, 'TON-12', { pr: 'https://github.com/acme/galaxia/pull/42/' }).id).toBe('lnk-pr-1');
    expect(() => findIssueLink(links, 'TON-12', { linkId: 'lnk-' })).toThrow('More than one link matches');
    expect(() => findIssueLink([], 'TON-12', { pr: '1' })).toThrow('Issue TON-12 has no links.');
  });
});
