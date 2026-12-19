import { describe, expect, test } from 'bun:test';
import type { PullRequestInfo } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import type { RunGh, RunGit } from '../runtime';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import {
  computeRestackPlan,
  formatPRListText,
  formatPRStacksText,
  groupPRStacks,
  sortStackBottomUp,
} from './prs';

const BOT_ID = '22222222-2222-4222-8222-222222222222';
const THREAD_ID = '33333333-3333-4333-8333-333333333333';
const PROJ_ID = '11111111-1111-4111-8111-111111111111';

const PR_1: PullRequestInfo = {
  number: 10,
  repo: 'ton618',
  fullRepo: 'acme/ton618',
  title: 'Part 1: protocol types',
  url: 'https://github.com/acme/ton618/pull/10',
  state: 'open',
  headBranch: 'feat/part-1',
  baseBranch: 'main',
  additions: 120,
  deletions: 10,
  stackId: 'stk-auth',
  stackPosition: 1,
  stackSize: 3,
  checksState: 'passing',
};

const PR_2: PullRequestInfo = {
  number: 11,
  repo: 'ton618',
  fullRepo: 'acme/ton618',
  title: 'Part 2: API handlers',
  url: 'https://github.com/acme/ton618/pull/11',
  state: 'open',
  headBranch: 'feat/part-2',
  baseBranch: 'feat/part-1',
  additions: 240,
  deletions: 35,
  stackId: 'stk-auth',
  stackPosition: 2,
  stackSize: 3,
  stackParentNumber: 10,
  checksState: 'pending',
};

const PR_3: PullRequestInfo = {
  number: 12,
  repo: 'ton618',
  fullRepo: 'acme/ton618',
  title: 'Part 3: CLI commands',
  url: 'https://github.com/acme/ton618/pull/12',
  state: 'draft',
  isDraft: true,
  headBranch: 'feat/part-3',
  baseBranch: 'feat/part-2',
  additions: 310,
  deletions: 0,
  stackId: 'stk-auth',
  stackPosition: 3,
  stackSize: 3,
  stackParentNumber: 11,
  checksState: 'none',
};

const PR_SOLO: PullRequestInfo = {
  number: 25,
  repo: 'ton618',
  fullRepo: 'acme/ton618',
  title: 'Fix typo in README',
  url: 'https://github.com/acme/ton618/pull/25',
  state: 'open',
  headBranch: 'fix/readme',
  baseBranch: 'main',
  additions: 2,
  deletions: 2,
  checksState: 'failing',
};

const notFound = { status: 404, body: { error: 'not found' } };

describe('ton prs formatting & stack helpers', () => {
  test('formatPRListText renders PR, STATE, STACK, CHECKS, BRANCHES, DIFF, TITLE columns', () => {
    const text = formatPRListText([PR_1, PR_2, PR_3, PR_SOLO], false);
    expect(text).toContain('Pull Requests (4):');
    expect(text).toMatch(/PR\s+STATE\s+STACK\s+CHECKS\s+BRANCHES\s+DIFF\s+TITLE/);
    expect(text).toMatch(/ton618#10\s+open\s+1\/3\s+passing\s+main <- feat\/part-1\s+\+120\/-10\s+Part 1: protocol types/);
    expect(text).toMatch(/ton618#12\s+draft\s+3\/3\s+-\s+feat\/part-2 <- feat\/part-3\s+\+310\/-0\s+Part 3: CLI commands/);
    expect(text).toMatch(/ton618#25\s+open\s+-\s+failing\s+main <- fix\/readme\s+\+2\/-2\s+Fix typo in README/);
  });

  test('sortStackBottomUp orders scrambled stacks bottom-up and handles branching', () => {
    const ordered = sortStackBottomUp([PR_3, PR_1, PR_2]);
    expect(ordered.map((p) => p.number)).toEqual([10, 11, 12]);

    const branchB: PullRequestInfo = {
      ...PR_2,
      number: 13,
      headBranch: 'feat/part-2b',
      baseBranch: 'feat/part-1',
      stackPosition: 2,
      stackParentNumber: 10,
    };
    const branched = sortStackBottomUp([branchB, PR_3, PR_2, PR_1]);
    expect(branched[0]?.number).toBe(10);
    expect(branched.indexOf(PR_2)).toBeLessThan(branched.indexOf(PR_3));
    expect(branched.map((p) => p.number)).toContain(13);
  });

  test('groupPRStacks groups by stackId and discovers unannotated branch-linked stacks', () => {
    const { stacks, standalone } = groupPRStacks([PR_3, PR_SOLO, PR_1, PR_2]);
    expect(stacks).toHaveLength(1);
    expect(stacks[0]?.stackId).toBe('stk-auth');
    expect(stacks[0]?.prs.map((p) => p.number)).toEqual([10, 11, 12]);
    expect(standalone.map((p) => p.number)).toEqual([25]);

    // Without stackId, links via baseBranch === headBranch
    const unannotated = [
      { ...PR_2, stackId: undefined, stackPosition: undefined, stackSize: undefined, stackParentNumber: undefined },
      { ...PR_1, stackId: undefined, stackPosition: undefined, stackSize: undefined },
    ];
    const inferred = groupPRStacks(unannotated);
    expect(inferred.stacks).toHaveLength(1);
    expect(inferred.stacks[0]?.prs.map((p) => p.number)).toEqual([10, 11]);
  });

  test('formatPRStacksText prints 1/3, 2/3, 3/3 chains with branches, state, checks, and URL', () => {
    const text = formatPRStacksText([PR_3, PR_1, PR_2, PR_SOLO], false);
    expect(text).toContain('Stack stk-auth');
    expect(text).toContain('1/3');
    expect(text).toContain('2/3');
    expect(text).toContain('3/3');
    expect(text).toContain('main <- feat/part-1');
    expect(text).toContain('feat/part-1 <- feat/part-2');
    expect(text).toContain('feat/part-2 <- feat/part-3');
    expect(text).toContain(PR_1.url);
    expect(text).toContain(PR_3.url);
    expect(text).toContain('Standalone PRs not in a stack: 1');
  });

  test('computeRestackPlan handles current-branch stack, --base stacks, and merged parents', () => {
    // 1. Current branch inside stack -> rebases child branches onto their parent PRs
    const branchPlan = computeRestackPlan([PR_3, PR_1, PR_2, PR_SOLO], {
      currentBranch: 'feat/part-2',
    });
    expect(branchPlan.steps).toEqual([
      { prNumber: 11, branch: 'feat/part-2', onto: 'feat/part-1', stackId: 'stk-auth', stackPosition: 2, stackSize: 3 },
      { prNumber: 12, branch: 'feat/part-3', onto: 'feat/part-2', stackId: 'stk-auth', stackPosition: 3, stackSize: 3 },
    ]);

    // 2. Explicit --base main -> rebases all open stacks targeting main starting from root onto main
    const basePlan = computeRestackPlan([PR_3, PR_1, PR_2, PR_SOLO], {
      baseRef: 'main',
    });
    expect(basePlan.steps.map((s) => `${s.prNumber}:${s.branch}->${s.onto}`)).toEqual([
      '10:feat/part-1->main',
      '11:feat/part-2->feat/part-1',
      '12:feat/part-3->feat/part-2',
      '25:fix/readme->main',
    ]);

    // 3. Root PR merged -> child rebases --onto main <merged-branch> <child>
    const mergedRoot: PullRequestInfo = { ...PR_1, state: 'merged' };
    const mergedPlan = computeRestackPlan([mergedRoot, PR_2, PR_3], {
      currentBranch: 'feat/part-2',
    });
    expect(mergedPlan.steps).toEqual([
      {
        prNumber: 11,
        branch: 'feat/part-2',
        onto: 'main',
        oldUpstream: 'feat/part-1',
        stackId: 'stk-auth',
        stackPosition: 1,
        stackSize: 2,
      },
      {
        prNumber: 12,
        branch: 'feat/part-3',
        onto: 'feat/part-2',
        stackId: 'stk-auth',
        stackPosition: 2,
        stackSize: 2,
      },
    ]);
  });
});

describe('ton prs CLI commands', () => {
  test('`ton prs list` & `stack` pick smart env defaults ($TON618_BOT_ID > $TON618_THREAD_ID > $TON618_PROJECT_ID)', async () => {
    const botCtx = createTestRuntime(
      ({ path }) =>
        path === `/api/bots/${BOT_ID}/prs`
          ? { body: { botId: BOT_ID, pullRequests: [PR_1, PR_2, PR_3] } }
          : notFound,
      { env: { TON618_BOT_ID: BOT_ID, TON618_THREAD_ID: THREAD_ID, TON618_PROJECT_ID: PROJ_ID } }
    );
    expect(await runCli(['node', 'ton', 'prs', 'ls', '--refresh'], '/repo', botCtx.runtime)).toBe(0);
    expect(botCtx.requests[0]).toMatchObject({ path: `/api/bots/${BOT_ID}/prs`, query: '?refresh=1' });
    expect(stripAnsi(botCtx.output.stdout)).toContain('ton618#10');

    const threadCtx = createTestRuntime(
      ({ path }) =>
        path === `/api/threads/${THREAD_ID}/prs`
          ? { body: { threadId: THREAD_ID, branch: 'feat/part-2', pullRequests: [PR_1, PR_2, PR_3] } }
          : notFound,
      { env: { TON618_THREAD_ID: THREAD_ID, TON618_PROJECT_ID: PROJ_ID } }
    );
    expect(await runCli(['node', 'ton', 'pr', 'stack'], '/repo', threadCtx.runtime)).toBe(0);
    expect(threadCtx.requests[0]?.path).toBe(`/api/threads/${THREAD_ID}/prs`);
    expect(stripAnsi(threadCtx.output.stdout)).toContain('Stack stk-auth');
    expect(stripAnsi(threadCtx.output.stdout)).toContain('2/3');

    const projCtx = createTestRuntime(
      ({ path }) =>
        path === `/api/projects/${PROJ_ID}/prs`
          ? { body: { projectId: PROJ_ID, pullRequests: [PR_SOLO] } }
          : notFound,
      { env: { TON618_PROJECT_ID: PROJ_ID } }
    );
    expect(await runCli(['node', 'ton', 'prs', 'list', '--json'], '/repo', projCtx.runtime)).toBe(0);
    expect(JSON.parse(projCtx.output.stdout).projectId).toBe(PROJ_ID);
  });

  test('`ton prs create` resolves --stack-on PR number, pushes if needed, invokes gh, and links --issue', async () => {
    const gitCalls: Array<{ args: string[]; cwd: string }> = [];
    const ghCalls: Array<{ args: string[]; cwd: string }> = [];

    const runGit: RunGit = async (args, cwd) => {
      gitCalls.push({ args, cwd });
      if (args[0] === 'rev-parse') {
        return { stdout: '', stderr: 'no upstream', exitCode: 128 };
      }
      if (args[0] === 'push') {
        return { stdout: 'pushed', stderr: '', exitCode: 0 };
      }
      return { stdout: '', stderr: '', exitCode: 0 };
    };

    const runGh: RunGh = async (args, cwd) => {
      ghCalls.push({ args, cwd });
      return {
        stdout: 'https://github.com/acme/ton618/pull/99\n',
        stderr: '',
        exitCode: 0,
      };
    };

    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'GET' && path === `/api/threads/${THREAD_ID}/prs`) {
          return { body: { threadId: THREAD_ID, pullRequests: [PR_1, PR_2] } };
        }
        if (method === 'POST' && path === '/api/issues/TON-12/links') {
          return {
            status: 201,
            body: { id: 'lnk-pr-99', issueId: 'iss-1', kind: 'pr', ...(body as object), createdAt: '' },
          };
        }
        if (method === 'PATCH' && path === '/api/issues/TON-12') {
          return { body: { id: 'iss-1', code: 'TON-12', status: 'in_review', title: 'X', priority: 'high', number: 12, createdAt: '', updatedAt: '' } };
        }
        return notFound;
      },
      {
        cwd: '/repo/wt-part3',
        env: { TON618_THREAD_ID: THREAD_ID },
        runGit,
        runGh,
      }
    );

    const code = await runCli(
      [
        'node',
        'ton',
        'prs',
        'create',
        '--title',
        'Part 3: CLI commands',
        '--body',
        'Adds ton prs',
        '--stack-on',
        '11',
        '--draft',
        '--issue',
        'TON-12',
      ],
      '/repo/wt-part3',
      runtime
    );
    expect(code).toBe(0);
    // After gh, --stack-on records the layer parent in git config (covered by prs-layers tests).
    expect(gitCalls.slice(0, 2)).toEqual([
      { args: ['rev-parse', '--abbrev-ref', '--symbolic-full-name', '@{u}'], cwd: '/repo/wt-part3' },
      { args: ['push', '-u', 'origin', 'HEAD'], cwd: '/repo/wt-part3' },
    ]);
    expect(gitCalls.some((c) => c.args[0] === 'symbolic-ref')).toBe(true);
    expect(ghCalls).toEqual([
      {
        args: [
          'pr',
          'create',
          '--title',
          'Part 3: CLI commands',
          '--body',
          'Adds ton prs',
          '--base',
          'feat/part-2',
          '--draft',
        ],
        cwd: '/repo/wt-part3',
      },
    ]);

    const linkReq = requests.find((r) => r.method === 'POST' && r.path === '/api/issues/TON-12/links');
    expect(linkReq?.body).toEqual({
      kind: 'pr',
      prUrl: 'https://github.com/acme/ton618/pull/99',
      repo: 'acme/ton618',
      prNumber: 99,
    });
    const patchReq = requests.find((r) => r.method === 'PATCH' && r.path === '/api/issues/TON-12');
    expect(patchReq?.body).toEqual({ status: 'in_review' });

    expect(output.stdout).toContain('Created PR (draft): https://github.com/acme/ton618/pull/99');
    expect(output.stdout).toContain('Base: feat/part-2');
    expect(output.stdout).toContain('Linked to issue TON-12 (status -> in_review).');
  });

  test('`ton prs create` accepts branch name for --stack-on, skips push when up to date, and uses $TON618_ISSUE_CODE', async () => {
    const gitCalls: string[][] = [];
    const ghCalls: string[][] = [];
    const runGit: RunGit = async (args) => {
      gitCalls.push(args);
      if (args[0] === 'rev-parse') return { stdout: 'origin/feat/x\n', stderr: '', exitCode: 0 };
      if (args[0] === 'rev-list') return { stdout: '0\n', stderr: '', exitCode: 0 };
      return { stdout: '', stderr: '', exitCode: 0 };
    };
    const runGh: RunGh = async (args) => {
      ghCalls.push(args);
      return { stdout: 'https://github.com/acme/ton618/pull/100\n', stderr: '', exitCode: 0 };
    };

    const { runtime, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/issues/TON-7/links') {
          return { status: 201, body: { id: 'lnk-1', issueId: 'iss-7', kind: 'pr', createdAt: '' } };
        }
        if (method === 'PATCH' && path === '/api/issues/TON-7') {
          return { body: { id: 'iss-7', code: 'TON-7', status: 'in_review', title: 'Y', priority: 'none', number: 7, createdAt: '', updatedAt: '' } };
        }
        return notFound;
      },
      { env: { TON618_ISSUE_CODE: 'TON-7' }, runGit, runGh }
    );

    expect(
      await runCli(
        ['node', 'ton', 'prs', 'new', '--title', 'Quick fix', '--stack-on', 'feat/custom-base', '--ready', '--json'],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(gitCalls.some((a) => a[0] === 'push')).toBe(false);
    expect(ghCalls[0]).toEqual([
      'pr',
      'create',
      '--title',
      'Quick fix',
      '--body',
      '',
      '--base',
      'feat/custom-base',
    ]);
    expect(requests.some((r) => r.method === 'PATCH' && r.path === '/api/issues/TON-7')).toBe(true);
  });

  test('`ton prs restack --dry-run` prints exact rebase plan without mutating git', async () => {
    const gitCalls: string[][] = [];
    const runGit: RunGit = async (args) => {
      gitCalls.push(args);
      if (args[0] === 'symbolic-ref') return { stdout: 'feat/part-1\n', stderr: '', exitCode: 0 };
      return { stdout: '', stderr: '', exitCode: 0 };
    };

    const { runtime, output } = createTestRuntime(
      ({ path }) =>
        path === `/api/threads/${THREAD_ID}/prs`
          ? { body: { threadId: THREAD_ID, pullRequests: [PR_3, PR_1, PR_2] } }
          : notFound,
      { env: { TON618_THREAD_ID: THREAD_ID }, runGit }
    );

    expect(
      await runCli(['node', 'ton', 'prs', 'restack', '--dry-run', '--push'], '/repo', runtime)
    ).toBe(0);
    expect(gitCalls.filter((a) => a[0] !== 'config')).toEqual([['symbolic-ref', '-q', '--short', 'HEAD']]);
    expect(output.stdout).toContain('Restack plan (dry-run, 2 steps):');
    expect(output.stdout).toContain('1. PR #11 (2/3): git rebase feat/part-1 feat/part-2');
    expect(output.stdout).toContain('git push --force-with-lease origin feat/part-2');
    expect(output.stdout).toContain('2. PR #12 (3/3): git rebase feat/part-2 feat/part-3');
    expect(output.stdout).toContain('git push --force-with-lease origin feat/part-3');
  });

  test('`ton prs restack --push` rebases bottom-up using pre-rebase tip for children, pushes, and restores branch', async () => {
    const gitCalls: string[][] = [];
    const runGit: RunGit = async (args) => {
      gitCalls.push(args);
      if (args[0] === 'symbolic-ref') return { stdout: 'feat/part-1\n', stderr: '', exitCode: 0 };
      if (args[0] === 'rev-parse' && args[3] === 'feat/part-2') {
        return { stdout: 'sha-old-part-2\n', stderr: '', exitCode: 0 };
      }
      if (args[0] === 'rev-parse' && args[3] === 'feat/part-3') {
        return { stdout: 'sha-old-part-3\n', stderr: '', exitCode: 0 };
      }
      return { stdout: '', stderr: '', exitCode: 0 };
    };

    const { runtime, output } = createTestRuntime(
      ({ path }) =>
        path === `/api/threads/${THREAD_ID}/prs`
          ? { body: { threadId: THREAD_ID, pullRequests: [PR_3, PR_1, PR_2] } }
          : notFound,
      { env: { TON618_THREAD_ID: THREAD_ID }, runGit }
    );

    expect(await runCli(['node', 'ton', 'prs', 'restack', '--push'], '/repo', runtime)).toBe(0);
    // No branch layers recorded (the config probe returns nothing): the PR-based plan runs.
    expect(gitCalls.filter((a) => a[0] !== 'config')).toEqual([
      ['symbolic-ref', '-q', '--short', 'HEAD'],
      ['rev-parse', '-q', '--verify', 'feat/part-2'],
      ['rebase', 'feat/part-1', 'feat/part-2'],
      ['rev-parse', '-q', '--verify', 'feat/part-3'],
      ['rebase', '--onto', 'feat/part-2', 'sha-old-part-2', 'feat/part-3'],
      ['push', '--force-with-lease', 'origin', 'feat/part-2'],
      ['push', '--force-with-lease', 'origin', 'feat/part-3'],
      ['checkout', 'feat/part-1'],
    ]);
    expect(output.stdout).toContain('Restacked 2 branches and pushed with --force-with-lease:');
    expect(output.stdout).toContain('PR #11: feat/part-2 -> onto feat/part-1 (pushed)');
    expect(output.stdout).toContain('PR #12: feat/part-3 -> onto feat/part-2 (pushed)');
  });

  test('`ton prs restack` stops cleanly on rebase conflict with actionable message', async () => {
    const runGit: RunGit = async (args) => {
      if (args[0] === 'symbolic-ref') return { stdout: 'feat/part-1\n', stderr: '', exitCode: 0 };
      if (args[0] === 'rev-parse') return { stdout: 'sha-1\n', stderr: '', exitCode: 0 };
      if (args[0] === 'rebase') {
        return { stdout: '', stderr: 'CONFLICT (content): Merge conflict in app.ts', exitCode: 1 };
      }
      return { stdout: '', stderr: '', exitCode: 0 };
    };

    const { runtime, output } = createTestRuntime(
      ({ path }) =>
        path === `/api/threads/${THREAD_ID}/prs`
          ? { body: { threadId: THREAD_ID, pullRequests: [PR_1, PR_2] } }
          : notFound,
      { env: { TON618_THREAD_ID: THREAD_ID }, runGit }
    );

    expect(await runCli(['node', 'ton', 'prs', 'restack'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Rebase failed for PR #11');
    expect(output.stderr).toContain('git rebase --continue');
    expect(output.stderr).toContain('git rebase --abort');
  });

  test('`ton prs create` opens the PR server-side through the GitHub App (no gh) when origin is on GitHub', async () => {
    const ghCalls: string[][] = [];
    const runGit: RunGit = async (args) => {
      if (args[0] === 'rev-parse') return { stdout: 'origin/feat/app\n', stderr: '', exitCode: 0 };
      if (args[0] === 'rev-list') return { stdout: '0\n', stderr: '', exitCode: 0 };
      if (args[0] === 'symbolic-ref' && args.includes('HEAD')) return { stdout: 'feat/app\n', stderr: '', exitCode: 0 };
      if (args[0] === 'symbolic-ref') return { stdout: 'origin/main\n', stderr: '', exitCode: 0 };
      if (args[0] === 'remote') return { stdout: 'https://github.com/acme/ton618.git\n', stderr: '', exitCode: 0 };
      return { stdout: '', stderr: '', exitCode: 0 };
    };
    const runGh: RunGh = async (args) => {
      ghCalls.push(args);
      return { stdout: '', stderr: 'gh: not logged in', exitCode: 1 };
    };
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (method === 'POST' && path === '/api/github/pulls') {
          const b = body as Record<string, unknown>;
          return {
            status: 201,
            body: {
              repo: 'acme/ton618',
              via: 'user',
              pullRequest: { number: 7, title: b.title, htmlUrl: 'https://github.com/acme/ton618/pull/7', state: 'open', draft: false, merged: false, headRef: b.head, baseRef: b.base },
            },
          };
        }
        return notFound;
      },
      { env: { TON618_THREAD_ID: THREAD_ID }, runGit, runGh }
    );
    expect(await runCli(['node', 'ton', 'prs', 'create', '--title', 'App PR', '--json'], '/repo', runtime)).toBe(0);
    expect(ghCalls).toEqual([]);
    const req = requests.find((r) => r.method === 'POST' && r.path === '/api/github/pulls');
    expect(req?.body).toMatchObject({ repo: 'acme/ton618', threadId: THREAD_ID, head: 'feat/app', base: 'main', title: 'App PR', draft: false });
    const out = JSON.parse(output.stdout);
    expect(out.url).toBe('https://github.com/acme/ton618/pull/7');
    expect(out.via).toBe('user');
  });

  test('`ton prs create` falls back to gh when the GitHub App does not cover the repository', async () => {
    const ghCalls: string[][] = [];
    const runGit: RunGit = async (args) => {
      if (args[0] === 'rev-parse') return { stdout: 'origin/feat/x\n', stderr: '', exitCode: 0 };
      if (args[0] === 'rev-list') return { stdout: '0\n', stderr: '', exitCode: 0 };
      if (args[0] === 'symbolic-ref' && args.includes('HEAD')) return { stdout: 'feat/x\n', stderr: '', exitCode: 0 };
      if (args[0] === 'remote') return { stdout: 'git@github.com:acme/private.git\n', stderr: '', exitCode: 0 };
      return { stdout: '', stderr: '', exitCode: 1 };
    };
    const runGh: RunGh = async (args) => {
      ghCalls.push(args);
      return { stdout: 'https://github.com/acme/private/pull/3\n', stderr: '', exitCode: 0 };
    };
    const { runtime, output } = createTestRuntime(
      ({ method, path }) =>
        method === 'POST' && path === '/api/github/pulls'
          ? { status: 409, body: { code: 'github_app_missing', error: 'not covered' } }
          : notFound,
      { runGit, runGh }
    );
    expect(await runCli(['node', 'ton', 'prs', 'create', '--title', 'Fallback', '--json'], '/repo', runtime)).toBe(0);
    expect(ghCalls[0]?.slice(0, 2)).toEqual(['pr', 'create']);
    expect(JSON.parse(output.stdout).via).toBe('gh');
  });

  test('`ton prs create` routes GitLab / self-hosted origins through /api/git-hosts/pulls', async () => {
    const ghCalls: string[][] = [];
    const runGit: RunGit = async (args) => {
      if (args[0] === 'rev-parse') return { stdout: 'origin/feat/gl\n', stderr: '', exitCode: 0 };
      if (args[0] === 'rev-list') return { stdout: '0\n', stderr: '', exitCode: 0 };
      if (args[0] === 'symbolic-ref' && args.includes('HEAD')) return { stdout: 'feat/gl\n', stderr: '', exitCode: 0 };
      if (args[0] === 'symbolic-ref') return { stdout: 'origin/main\n', stderr: '', exitCode: 0 };
      if (args[0] === 'remote') return { stdout: 'https://gitlab.com/team/sub/service.git\n', stderr: '', exitCode: 0 };
      return { stdout: '', stderr: '', exitCode: 1 };
    };
    const runGh: RunGh = async (args) => {
      ghCalls.push(args);
      return { stdout: '', stderr: '', exitCode: 1 };
    };
    const { runtime, requests, output } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/git-hosts/pulls') {
          return {
            status: 201,
            body: {
              via: 'gitlab',
              repo: 'team/sub/service',
              host: 'gitlab.com',
              hostKind: 'gitlab',
              pullRequest: {
                number: 19,
                hostKind: 'gitlab',
                host: 'gitlab.com',
                kind: 'mr',
                repoPath: 'team/sub/service',
                repoName: 'service',
                title: 'Draft: GitLab MR',
                htmlUrl: 'https://gitlab.com/team/sub/service/-/merge_requests/19',
                state: 'open',
                draft: true,
                merged: false,
                headRef: 'feat/gl',
                baseRef: 'main',
              },
            },
          };
        }
        return notFound;
      },
      { env: { TON618_THREAD_ID: THREAD_ID }, runGit, runGh }
    );
    expect(await runCli(['node', 'ton', 'prs', 'create', '--title', 'GitLab MR', '--draft', '--json'], '/repo', runtime)).toBe(0);
    expect(ghCalls).toEqual([]);
    const req = requests.find((r) => r.method === 'POST' && r.path === '/api/git-hosts/pulls');
    expect(req?.body).toMatchObject({
      repoUrl: 'https://gitlab.com/team/sub/service.git',
      threadId: THREAD_ID,
      head: 'feat/gl',
      base: 'main',
      title: 'GitLab MR',
      draft: true,
    });
    const out = JSON.parse(output.stdout);
    expect(out.url).toBe('https://gitlab.com/team/sub/service/-/merge_requests/19');
    expect(out.via).toBe('gitlab');
  });
});
