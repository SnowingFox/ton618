import { describe, expect, test } from 'bun:test';
import type { Issue, IssueDetail, IssueEvent } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import { describeIssueEvent, formatIssueDetailText } from './issues';

const ISSUE_ID = 'aaaa1111-0000-4000-8000-000000000221';

function makeAskedIssue(overrides: Partial<Issue> = {}): Issue {
  return {
    id: ISSUE_ID,
    code: 'TON-221',
    number: 221,
    title: 'Storage providers: local / R2 / S3',
    status: 'needs_you',
    priority: 'high',
    needsYou: true,
    activeAsk: {
      id: 'ask-1',
      issueId: ISSUE_ID,
      question: 'Which storage backend should staging use?',
      context: 'MinIO passes locally; R2 needs an S3 API token.',
      options: [{ label: 'Cloudflare R2' }, { label: 'Local disk, keep simple' }],
      allowOther: true,
      for: 'Alice',
      status: 'pending',
      previousStatus: 'in_progress',
      createdAt: '2026-12-20T10:00:00Z',
    },
    createdAt: '2026-12-19T10:00:00Z',
    updatedAt: '2026-12-20T10:00:00Z',
    ...overrides,
  };
}

describe('ton issues ask', () => {
  test('sends repeated --option values verbatim (preserving commas) plus --context and --for', async () => {
    const { runtime, output, requests } = createTestRuntime((req) => {
      if (req.method === 'POST' && req.path === '/api/issues/TON-221/ask') {
        return { status: 201, body: makeAskedIssue() };
      }
      return { status: 404 };
    });

    const code = await runCli(
      [
        'node',
        'ton',
        'issues',
        'ask',
        'TON-221',
        '--question',
        'Which storage backend should staging use?',
        '--option',
        'Cloudflare R2',
        '--option',
        'Local disk, keep simple',
        '--context',
        'MinIO passes locally; R2 needs an S3 API token.',
        '--for',
        'Alice',
      ],
      '/repo',
      runtime
    );

    expect(code).toBe(0);
    expect(requests).toEqual([
      {
        method: 'POST',
        path: '/api/issues/TON-221/ask',
        query: '',
        body: {
          question: 'Which storage backend should staging use?',
          context: 'MinIO passes locally; R2 needs an S3 API token.',
          options: [{ label: 'Cloudflare R2' }, { label: 'Local disk, keep simple' }],
          for: 'Alice',
        },
      },
    ]);
    expect(stripAnsi(output.stdout)).toContain('Asked on TON-221 (status=needs_you)');
    expect(stripAnsi(output.stdout)).toContain('[2 options]');
  });

  test('supports --confirm and --no-other and rejects >4 options or missing question', async () => {
    const { runtime, requests } = createTestRuntime((req) => {
      if (req.method === 'POST' && req.path === '/api/issues/TON-221/ask') {
        return {
          status: 201,
          body: makeAskedIssue({
            activeAsk: {
              ...makeAskedIssue().activeAsk!,
              question: 'Saved R2 token?',
              options: [{ label: 'Done' }],
              allowOther: false,
            },
          }),
        };
      }
      return { status: 404 };
    });

    const ok = await runCli(
      ['node', 'ton', 'issues', 'ask', 'TON-221', '--question', 'Saved R2 token?', '--confirm', '--no-other'],
      '/repo',
      runtime
    );
    expect(ok).toBe(0);
    expect(requests[0]?.body).toEqual({
      question: 'Saved R2 token?',
      options: [{ label: 'Done' }],
      allowOther: false,
    });

    const tooMany = await runCli(
      [
        'node', 'ton', 'issues', 'ask', 'TON-221',
        '--question', 'Pick one?',
        '--option', '1', '--option', '2', '--option', '3', '--option', '4', '--option', '5',
      ],
      '/repo',
      runtime
    );
    expect(tooMany).toBe(1);

    const missingQ = await runCli(['node', 'ton', 'issues', 'ask', 'TON-221'], '/repo', runtime);
    expect(missingQ).toBe(1);
  });

  test('setting needs_you without a question warns on stderr and points to `ton issues ask`', async () => {
    let issue = makeAskedIssue({ activeAsk: undefined });
    const { runtime, output } = createTestRuntime(() => ({ status: 200, body: issue }));
    const run = async (...args: string[]) => {
      output.stdout = '';
      output.stderr = '';
      expect(await runCli(['node', 'ton', 'issues', ...args], '/repo', runtime)).toBe(0);
      return output.stderr;
    };
    for (const args of [
      ['status', 'TON-221', 'needs_you'],
      ['update', 'TON-221', '--status', 'blocked'],
      ['assign', 'TON-221', 'none', '--status', 'needs_you'],
      ['create', '--title', 'Pick a region', '--status', 'needs_you'],
    ]) {
      expect(await run(...args)).toContain('ton issues ask TON-221 --question');
    }
    // JSON on stdout stays parseable, and a comment is not a question.
    issue = makeAskedIssue({ activeAsk: { ...makeAskedIssue().activeAsk!, legacy: true } });
    expect(await run('status', 'TON-221', 'needs_you', '--json')).toContain('ton issues ask TON-221');
    expect(JSON.parse(output.stdout).code).toBe('TON-221');

    expect(await run('update', 'TON-221', '--title', 'Renamed')).toBe('');
    expect(await run('status', 'TON-221', 'in_progress')).toBe('');
    issue = makeAskedIssue();
    expect(await run('status', 'TON-221', 'needs_you')).toBe('');
  });

  test('formatIssueDetailText and describeIssueEvent render ask and answer cleanly', () => {
    const detail: IssueDetail = {
      issue: makeAskedIssue(),
      links: [],
      comments: [],
      subIssues: [],
      events: [
        {
          id: 'ev-1',
          issueId: ISSUE_ID,
          kind: 'asked',
          actorKind: 'bot',
          actorName: 'ton618',
          data: { question: 'Which storage backend should staging use?' },
          createdAt: '2026-12-20T10:00:00Z',
        },
        {
          id: 'ev-2',
          issueId: ISSUE_ID,
          kind: 'answered',
          actorKind: 'user',
          actorName: 'Alice',
          data: { question: 'Which storage backend should staging use?', answer: 'Cloudflare R2' },
          createdAt: '2026-12-20T10:05:00Z',
        },
      ],
    };

    const text = formatIssueDetailText(detail, false, new Date('2026-12-20T10:10:00Z'));
    expect(text).toContain('Question:  Which storage backend should staging use?');
    expect(text).toContain('For:       Alice');
    expect(text).toContain('Context:   MinIO passes locally; R2 needs an S3 API token.');
    expect(text).toContain('Options:   1. Cloudflare R2 | 2. Local disk, keep simple');
    expect(describeIssueEvent(detail.events![0] as IssueEvent)).toBe(
      'asked: Which storage backend should staging use?'
    );
    expect(describeIssueEvent(detail.events![1] as IssueEvent)).toContain('→ Cloudflare R2');
    expect(describeIssueEvent({ ...detail.events![0]!, kind: 'skipped' } as IssueEvent)).toBe(
      'skipped: Which storage backend should staging use?'
    );
  });
});
