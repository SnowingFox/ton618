import { describe, expect, test } from 'bun:test';
import type { Issue, IssueDetail } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import {
  formatIssueDetailText,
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
      repo: 'acme/ton618',
      prNumber: 42,
      prUrl: 'https://github.com/acme/ton618/pull/42',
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
  priority: 'medium',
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

const notFound = { status: 404, body: { error: 'not found' } };

describe('ton issues command', () => {
  test('`ton issues list` renders table columns and forwards filters; aliases `issue` and `iss` work', async () => {
    const { runtime, output, requests } = createTestRuntime(({ path }) => {
      if (path === '/api/projects') {
        return {
          body: [{ id: PROJ_ID, name: 'Ton618', slug: 'ton618', targetId: 'local-target', cwd: '/repo', createdAt: '', updatedAt: '' }],
        };
      }
      if (path === `/api/issues/TON-12`) return { body: DETAIL_1 };
      if (path === '/api/issues') return { body: [ISSUE_1, ISSUE_2] };
      return notFound;
    }, { env: { TON618_CAPTAIN_ID: BOT_ID, TON618_THREAD_ID: THREAD_ID } });

    const code = await runCli(
      [
        'node',
        'ton',
        'issues',
        'list',
        '--project',
        'ton618',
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
    expect(plain).toMatch(/TON-13\s+done\s+medium\s+Add dry-run output\s+-\s+-\s+-/);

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
    expect(await runCli(['node', 'ton', 'iss', 'ls', '--ai'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('TON-12');

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'issue', 'list', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toHaveLength(2);
  });

  test('`ton issues show` displays metadata, description, sub-issues, links, and comments', async () => {
    const { runtime, output, requests } = createTestRuntime(({ path }) => {
      if (path === '/api/issues/TON-12') return { body: DETAIL_1 };
      if (path === '/api/issues') return { body: [ISSUE_1, ISSUE_2] };
      if (path === `/api/issues/${ISSUE_1_ID}`) return { body: DETAIL_1 };
      return notFound;
    });

    expect(await runCli(['node', 'ton', 'issues', 'show', 'ton-12'], '/repo', runtime)).toBe(0);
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
    expect(plain).toContain('[pr] acme/ton618#42 https://github.com/acme/ton618/pull/42');
    expect(plain).toContain('Comments (1):');
    expect(plain).toContain('Ops Bot');
    expect(plain).toContain('Tracking PR #42.');

    // Short UUID prefix lookup resolves via listIssues
    output.stdout = '';
    expect(await runCli(['node', 'ton', 'issues', 'get', 'aaaa1111', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).issue.code).toBe('TON-12');
    expect(requests.map((r) => r.path)).toEqual([
      '/api/issues/TON-12',
      '/api/issues',
      `/api/issues/${ISSUE_1_ID}`,
    ]);
  });

  test('`ton issues create` defaults --project from $TON618_PROJECT_ID and --captain from $TON618_BOT_ID', async () => {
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
          TON618_PROJECT_ID: PROJ_ID,
          TON618_BOT_ID: BOT_ID,
          TON618_THREAD_ID: THREAD_ID,
        },
      }
    );

    const code = await runCli(
      [
        'node',
        'ton',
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

  test('`ton issues update` patches fields and supports clearing parent/assign with "none"', async () => {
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
        'ton',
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
    expect(await runCli(['node', 'ton', 'issues', 'update', 'TON-12'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No update fields specified');
  });

  test('`ton issues delete` / `rm` deletes issue by code', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'DELETE' && path === '/api/issues/TON-12') return { status: 204 };
      return notFound;
    });

    expect(await runCli(['node', 'ton', 'issues', 'rm', 'TON-12'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Deleted issue TON-12.');
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({ method: 'DELETE', path: '/api/issues/TON-12' });

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'issues', 'delete', 'TON-12', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual({ ok: true, issue: 'TON-12', action: 'delete' });
  });

  test('`ton issues link` & `unlink` support threads, PR URLs, and repo+pr-number', async () => {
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
        return notFound;
      },
      { env: { TON618_THREAD_ID: THREAD_ID } }
    );

    expect(await runCli(['node', 'ton', 'issues', 'link', 'TON-12', '--thread', 'me'], '/repo', runtime)).toBe(0);
    expect(requests[0]?.body).toEqual({ kind: 'thread', threadId: THREAD_ID });

    expect(
      await runCli(
        ['node', 'ton', 'issues', 'link', 'TON-12', '--pr', 'https://github.com/acme/ton618/pull/55'],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests[1]?.body).toEqual({
      kind: 'pr',
      prUrl: 'https://github.com/acme/ton618/pull/55',
      repo: 'acme/ton618',
      prNumber: 55,
    });

    expect(
      await runCli(
        ['node', 'ton', 'issues', 'link', 'TON-12', '--repo', 'acme/ton618', '--pr-number', '77'],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests[2]?.body).toEqual({
      kind: 'pr',
      prUrl: 'https://github.com/acme/ton618/pull/77',
      repo: 'acme/ton618',
      prNumber: 77,
    });

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'issues', 'unlink', 'TON-12', 'lnk-99'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Removed link lnk-99 from issue TON-12.');

    // Rejects passing both --thread and --pr
    output.stderr = '';
    expect(
      await runCli(
        ['node', 'ton', 'issues', 'link', 'TON-12', '--thread', 'me', '--pr', 'https://github.com/acme/ton618/pull/1'],
        '/repo',
        runtime
      )
    ).toBe(1);
    expect(output.stderr).toContain('not both');
  });

  test('`ton issues comment` posts comment and attaches thread/bot author when in session', async () => {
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
      { env: { TON618_THREAD_ID: THREAD_ID } }
    );

    expect(
      await runCli(['node', 'ton', 'issues', 'comment', 'TON-12', 'All', 'checks', 'passing'], '/repo', runtime)
    ).toBe(0);
    expect(output.stdout).toContain('Added comment cmt-1234 on issue TON-12.');
    expect(requests[0]?.body).toEqual({
      body: 'All checks passing',
      authorKind: 'thread',
      authorId: THREAD_ID,
    });
  });

  test('`ton issues import-github` parses numbers/state and prints imported table', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/projects') {
        return {
          body: [{ id: PROJ_ID, name: 'Ton618', slug: 'ton618', targetId: 'local-target', cwd: '/repo', createdAt: '', updatedAt: '' }],
        };
      }
      if (method === 'POST' && path === '/api/issues/import-github') {
        return { status: 201, body: [ISSUE_1] };
      }
      return notFound;
    }, { env: { TON618_CAPTAIN_ID: BOT_ID } });

    const code = await runCli(
      [
        'node',
        'ton',
        'issues',
        'import-github',
        '--project',
        'ton618',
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
    expect(await runCli(['node', 'ton', 'issues', 'list', '--status', 'bogus'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--status must be one of');

    output.stderr = '';
    expect(
      await runCli(['node', 'ton', 'issues', 'create', '--title', 'X', '--priority', 'p0'], '/repo', runtime)
    ).toBe(1);
    expect(output.stderr).toContain('--priority must be one of');

    output.stderr = '';
    expect(
      await runCli(['node', 'ton', 'issues', 'import-github', '--project', PROJ_ID, '--numbers', '1,abc'], '/repo', runtime)
    ).toBe(1);
    expect(output.stderr).toContain('--numbers must be a comma-separated list');
  });
});
