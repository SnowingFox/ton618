import { afterEach, describe, expect, test } from 'bun:test';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { runCli } from '../cli/app';
import type { RunGit } from '../runtime';
import { createTestRuntime } from '../../tests/unit/helpers';
import { originRemoteUrl, originRepoSlug } from './prs-githost';

const dirs: string[] = [];
afterEach(() => dirs.splice(0).forEach((d) => rmSync(d, { recursive: true, force: true })));

/** A real repository with these addresses for origin, on a computer with only this insteadOf rule. */
const checkout = (addresses: string[], rule?: { from: string; to: string }) => {
  const cwd = mkdtempSync(join(tmpdir(), 'ton-origin-'));
  dirs.push(cwd);
  const env = {
    ...process.env,
    GIT_CONFIG_NOSYSTEM: '1',
    GIT_CONFIG_GLOBAL: '/dev/null',
    GIT_CONFIG_COUNT: rule ? '1' : '0',
    ...(rule ? { GIT_CONFIG_KEY_0: `url.${rule.to}.insteadOf`, GIT_CONFIG_VALUE_0: rule.from } : {}),
  };
  const runGit: RunGit = async (args) => {
    const r = spawnSync('git', args, { cwd, encoding: 'utf8', env });
    return { stdout: r.stdout ?? '', stderr: r.stderr ?? '', exitCode: r.status ?? 1 };
  };
  const git = (...args: string[]) => {
    const r = spawnSync('git', args, { cwd, encoding: 'utf8', env });
    if (r.status !== 0) throw new Error(`git ${args.join(' ')}: ${r.stderr}`);
  };
  git('init', '-q', '-b', 'feat/x');
  addresses.forEach((a, i) => (i ? git('remote', 'set-url', '--add', 'origin', a) : git('remote', 'add', 'origin', a)));
  return { cwd, runGit };
};
const none = () => ({ status: 404, body: {} });
const web = 'https://github.com/acme/web.git';

// The same cases as TestOriginAddressIsTheRepositorysOwn on the server (TON-572).
describe('the address of origin', () => {
  test.each([
    ['no rule', [web], undefined, web],
    ['through another server', ['https://code.example.com/team/app.git'], { from: 'https://code.example.com/', to: 'https://ton618.example.com/git/' }, 'https://code.example.com/team/app.git'],
    ['a short form', ['gh:acme/web'], { from: 'gh:', to: 'https://github.com/' }, 'https://github.com/acme/web'],
    ['a short form of ssh', ['work:acme/web.git'], { from: 'work:', to: 'git@github.com:' }, 'git@github.com:acme/web.git'],
    ['an alias that looks like ssh', ['git@work:acme/web.git'], { from: 'git@work:', to: 'git@github.com:' }, 'git@github.com:acme/web.git'],
    ['an alias with a dot', ['git@my.work:acme/web.git'], { from: 'git@my.work:', to: 'git@github.com:' }, 'git@github.com:acme/web.git'],
    ['an alias like a scheme', ['gh://acme/web'], { from: 'gh://', to: 'https://github.com/' }, 'https://github.com/acme/web'],
    ['several addresses', [web, 'https://mirror.example.com/acme/web.git'], undefined, web],
    ['a new name on the same host', ['https://github.com/old/web.git'], { from: 'https://github.com/old/', to: 'https://github.com/acme/' }, web],
    ['a token in the rule', [web], { from: 'https://github.com/', to: 'https://x:secret@github.com/' }, web],
    ['a token for a short form', ['gh:acme/web.git'], { from: 'gh:', to: 'https://x:secret@github.com/' }, web],
    ['a password for ssh', ['https://code.example.com/team/app.git'], { from: 'https://code.example.com/', to: 'ssh://git:secret@code.example.com/' }, 'ssh://git@code.example.com/team/app.git'],
    ['https becomes ssh', [web], { from: 'https://github.com/', to: 'git@github.com:' }, 'git@github.com:acme/web.git'],
    ['a second account through ssh', [web], { from: 'https://github.com/', to: 'git@github-work:' }, web],
    ['git becomes https', ['git://github.com/acme/web.git'], { from: 'git://github.com/', to: 'https://github.com/' }, web],
    ['ssh with its port', ['ssh://git@github.com:22/acme/web.git'], { from: 'ssh://git@github.com:22/', to: 'https://github.com/' }, web],
    ['https with its port', ['https://github.com:443/acme/web.git'], { from: 'https://github.com:443/', to: 'https://github.com/' }, web],
    ['a number as host', ['ssh://git@[2001:db8::1]/team/app.git'], { from: 'ssh://git@[2001:db8::1]/', to: 'https://ton618.example.com/git/' }, 'ssh://git@[2001:db8::1]/team/app.git'],
    ['an escaped letter', ['https://code.example.com/team/%41pp.git'], { from: 'https://code.example.com/team/%41', to: 'https://code.example.com/team/A' }, 'https://code.example.com/team/App.git'],
    ['no origin', [], undefined, undefined],
  ])('%s', async (_name, addresses, rule, want) => {
    const { runtime } = createTestRuntime(none, checkout(addresses, rule));
    expect(await originRemoteUrl(runtime)).toBe(want);
  });

  test('a repository on GitHub is one on GitHub through another server too', async () => {
    const { runtime } = createTestRuntime(none, checkout([web], { from: 'https://github.com/', to: 'https://ton618.example.com/git/' }));
    expect(await originRepoSlug(runtime)).toBe('acme/web');
  });
});

test('`ton prs create` names the repository, not the server that git goes through', async () => {
  const { cwd, runGit } = checkout(['https://code.example.com/team/app.git'], { from: 'https://code.example.com/', to: 'https://ton618.example.com/git/' });
  const { runtime, requests } = createTestRuntime(
    ({ path }) => (path === '/api/git-hosts/pulls' ? { status: 201, body: { via: 'user', pullRequest: { htmlUrl: 'https://code.example.com/team/app/pull/3' } } } : none()),
    {
      cwd,
      env: { TON618_THREAD_ID: '11111111-1111-4111-8111-111111111111' },
      // Nothing is pushed: the branch is there already.
      runGit: async (args, at) => (args[0] === 'rev-parse' ? { stdout: 'origin/feat/x\n', stderr: '', exitCode: 0 } : args[0] === 'rev-list' ? { stdout: '0\n', stderr: '', exitCode: 0 } : runGit(args, at)),
    }
  );
  expect(await runCli(['node', 'ton', 'prs', 'create', '--title', 'T', '--json'], cwd, runtime)).toBe(0);
  expect(requests.find((r) => r.path === '/api/git-hosts/pulls')?.body).toMatchObject({ repoUrl: 'https://code.example.com/team/app.git', head: 'feat/x', base: 'main' });
});
