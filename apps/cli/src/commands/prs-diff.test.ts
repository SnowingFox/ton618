import { describe, expect, test } from 'bun:test';
import type { ReadGitHostPullResult } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { createTestRuntime } from '../../tests/unit/helpers';
import { MAX_DIFF_CHARS, parsePullArgument } from './prs-diff';

const THREAD = { TON618_THREAD_ID: '11111111-1111-4111-8111-111111111111' };

const answer = (over: Partial<ReadGitHostPullResult> = {}): ReadGitHostPullResult => ({
  pullRequest: { number: 42, hostKind: 'github', host: 'github.com', kind: 'pr', repoPath: 'acme/api', repoName: 'api', title: 'Rate limits', htmlUrl: 'https://github.com/acme/api/pull/42', state: 'open', draft: false, merged: false, headRef: 'feat/x', headSha: '0123456789ab', baseRef: 'main' },
  repo: 'acme/api',
  host: 'github.com',
  hostKind: 'github',
  files: [
    { path: 'src/a.ts', status: 'modified', additions: 2, deletions: 1, patch: '@@ -1 +1,2 @@\n-x\n+y\n+z' },
    { path: 'logo.png', status: 'added', additions: 0, deletions: 0, noPatch: 'no_text' },
    { path: 'new name.ts', oldPath: 'old.ts', status: 'renamed', additions: 0, deletions: 0, noPatch: 'no_text' },
  ],
  fileCount: 3,
  checks: [
    { name: 'lint', result: 'passed', url: 'https://ci.test/1' },
    { name: 'test', result: 'running', url: 'https://ci.test/2' },
    { name: 'build', result: 'failed', url: 'https://ci.test/3' },
  ],
  checksUnknown: false,
  ...over,
});

const run = async (args: string[], body: unknown = answer(), opts: { env?: Record<string, string>; status?: number } = {}) => {
  const { runtime, output, requests } = createTestRuntime(() => ({ status: opts.status, body }), {
    env: opts.env ?? THREAD,
    runGit: async (a) => ({ stdout: a[0] === 'config' || a[0] === 'remote' ? 'git@github.com:acme/api.git\n' : '', stderr: '', exitCode: 0 }),
  });
  const code = await runCli(['node', 'ton', 'prs', 'diff', ...args], process.cwd(), runtime);
  return { code, out: output.stdout, err: output.stderr, requests };
};

describe('which pull request', () => {
  test.each([
    ['42', { number: 42 }],
    ['#42', { number: 42 }],
    ['acme/api#42', { number: 42, repo: 'acme/api' }],
    ['group/sub/api#42', { number: 42, repo: 'group/sub/api' }],
    ['https://github.com/acme/api/pull/42', { number: 42, repo: 'https://github.com/acme/api' }],
    ['https://www.github.com/acme/api/pull/42/files#diff-1/2', { number: 42, repo: 'https://github.com/acme/api' }],
    ['https://git.test/group/sub/api/-/merge_requests/7', { number: 7, repo: 'https://git.test/group/sub/api' }],
    ['https://code.example.test/team/app/changes/4', { number: 4, repo: 'https://code.example.test/team/app' }],
    ['0', undefined],
    ['feat/x', undefined],
    ['https://github.com/acme/api', undefined],
  ])('%s', (raw, want) => expect(parsePullArgument(raw)).toEqual(want));
});

test('files first, then the checks, then the diff', async () => {
  const { code, out, requests } = await run(['42']);
  expect(code).toBe(0);
  expect(requests).toMatchObject([{ method: 'GET', path: '/api/git-hosts/pulls/42', query: '' }]);
  expect(out.trim()).toBe(`acme/api#42 Rate limits
open · feat/x -> main · 01234567
https://github.com/acme/api/pull/42

Files: 3 changed, +2 -1
  +2 -1  src/a.ts
  +0 -0  logo.png (added, no text)
  +0 -0  old.ts => new name.ts (renamed, no text)

Checks: 1 passed, 1 running, 1 failed
  failed  build  https://ci.test/3
  running  test  https://ci.test/2
  passed  lint  https://ci.test/1

Diff

=== src/a.ts (modified, +2 -1)
@@ -1 +1,2 @@
-x
+y
+z

=== logo.png (added, +0 -0)
(no text to show: a binary file, or only its name or mode changed)

=== old.ts => new name.ts (renamed, +0 -0)
(no text to show: a binary file, or only its name or mode changed)`);
});

test('a very large diff is cut after whole files, and says how to read the rest', async () => {
  const big = '+'.repeat(MAX_DIFF_CHARS - 1500); // one of them fits beside the list and the checks
  const files = [
    { path: 'a.ts', status: 'modified', additions: 1, deletions: 0, patch: big },
    { path: 'b c.ts', status: 'modified', additions: 1, deletions: 0, patch: big },
    { path: 'd.ts', status: 'modified', additions: 1, deletions: 0, patch: '+small' },
    { path: 'e.ts', status: 'modified', additions: 1, deletions: 0, noPatch: 'left_out' },
    { path: 'f.ts', status: 'modified', additions: 90000, deletions: 0, noPatch: 'too_large' },
  ];
  const { out } = await run(['acme/api#42'], answer({ files, fileCount: 5000 }));
  expect(out.length).toBeLessThan(MAX_DIFF_CHARS + 3000);
  expect(out).toContain('The Git host lists only 5 of 5000 files.');
  expect(out).toContain('=== d.ts');
  expect(out).toContain("(the Git host doesn't show a diff of this size)");
  expect(out).not.toContain('=== b c.ts');
  expect(out).toContain(`The diff is cut: 2 files of 5 not shown. Read each one with:
  ton prs diff 'acme/api#42' --file 'b c.ts'
  ton prs diff 'acme/api#42' --file e.ts`);

  const long = Array.from({ length: 164 }, (_, i) => ({ path: `${'dir/'.repeat(20)}f${i}`, status: 'modified', additions: 9, deletions: 0, patch: `+${'x'.repeat(400)}` }));
  const whole = (await run(['42'], answer({ files: long, fileCount: 164 }))).out;
  expect(whole.length).toBeLessThan(MAX_DIFF_CHARS + 3000); // the list, the checks and the diff together
  expect(whole).toContain('more: ton prs diff 42 --stat');

  const many = Array.from({ length: 300 }, (_, i) => ({ path: `f${i}`, status: 'added', additions: 1, deletions: 0, patch: '+x' }));
  expect((await run(['42'], answer({ files: many, fileCount: 300 }))).out).toContain('… and 100 more: ton prs diff 42 --stat');
  expect((await run(['42', '--stat'], answer({ files: many, fileCount: 300 }))).out).toContain('f299');
});

test('one file comes whole', async () => {
  const patch = `+${'x'.repeat(MAX_DIFF_CHARS * 2)}`;
  const files = [...answer().files, { path: 'big.ts', status: 'added', additions: 1, deletions: 0, patch }];
  const { out, requests } = await run(['42', '--file', 'big.ts'], answer({ files }));
  expect(requests[0]?.query).toBe('?file=big.ts');
  expect(out).toContain(patch);
  expect(out).not.toContain('src/a.ts');
  expect((await run(['42', '--file', 'old.ts'])).out).toContain('=== old.ts => new name.ts');
  const none = await run(['42', '--file', 'nope.ts']);
  expect(none.code).not.toBe(0);
  expect(none.err).toContain("acme/api#42 doesn't change nope.ts. `ton prs diff 42 --stat`");
});

test('what is not known is not "none", and hidden characters are written out', async () => {
  const { out } = await run(['42'], answer({ checks: [], checksUnknown: true, files: [{ path: 'a.ts', status: 'modified', additions: 1, deletions: 0, patch: '+\u001b[2Kok\u202e' }] }));
  expect(out).toContain('Checks: not known');
  expect(out).toContain('+\\x1b[2Kok\\u202e');
  // Tag characters carry text that a model reads and a person doesn't see.
  const hidden = await run(['42'], answer({ files: [{ path: 'a\u2060.ts', status: 'modified', additions: 1, deletions: 0, patch: '+\u{e0041}\u00ad\u2062\u061c\u2028\ufe0f\u3164\t中文 é 👍' }] }));
  expect(hidden.out).toContain('=== a\\u2060.ts');
  expect(hidden.out).toContain('+\\u{e0041}\\xad\\u2062\\u061c\\u2028\\ufe0f\\u3164\t中文 é 👍');
  expect((await run(['42', '--stat'], answer({ checks: [] }))).out).toContain('Checks: none');
});

test('a person in a checkout means its repository, an agent is asked for none', async () => {
  const at = async (args: string[], env: Record<string, string>) => new URLSearchParams((await run(args, answer(), { env })).requests[0]?.query).get('repo');
  expect(await at(['42'], {})).toBe('git@github.com:acme/api.git');
  expect(await at(['42'], THREAD)).toBeNull();
  expect(await at(['https://github.com/acme/web/pull/42'], {})).toBe('https://github.com/acme/web');
});

test('a refusal says what is missing, and gh only on the person\'s own computer', async () => {
  const body = { code: 'github_not_connected', error: 'Bob has to connect GitHub', message: 'Bob has to connect GitHub', hostFallback: true };
  const own = await run(['42'], body, { status: 409 });
  expect(own.code).not.toBe(0);
  expect(own.err).toContain('Bob has to connect GitHub');
  expect(own.err).toContain('gh pr diff');
  expect((await run(['42'], body, { status: 409, env: { ...THREAD, TON618_GIT_IDENTITY: 'app' } })).err).not.toContain('gh pr diff');
  expect((await run([])).err).toContain('Usage: ton prs diff');
  expect((await run(['42', '--stat', '--file', 'a.ts'])).err).toContain('not both');
});
