import { describe, expect, test } from 'bun:test';
import { runCli } from '../cli/app';
import type { RunGh, RunGit } from '../runtime';
import { createTestRuntime } from '../../tests/unit/helpers';
import { TURN_ENDED_MESSAGE } from '../turn-ended';
import { credentialRepo, parseGitCredentialInput, runGitCredential } from './git-credential';

const SECRET = 'ghu_SECRETSECRETSECRET';
const TURN = 'ton_tt_turnTOKENforTHEhelper';
// Every helper call below runs inside an agent turn (the turn exported its token).
const inTurn = { env: { TON618_GIT_CREDENTIAL_TOKEN: TURN } };
const notFound = { status: 404, body: { error: 'not found' } };
const gitInput = (path: string, host = 'github.com', protocol = 'https') =>
  async () => `protocol=${protocol}\nhost=${host}\npath=${path}\n\n`;

describe('ton git-credential', () => {
  test('parses git credential input and the repository', () => {
    expect(parseGitCredentialInput('protocol=https\nhost=github.com\npath=acme/api.git\n\nignored=1')).toEqual({
      protocol: 'https', host: 'github.com', path: 'acme/api.git',
    });
    expect(credentialRepo('acme/api.git')).toBe('acme/api');
    expect(credentialRepo('/acme/api/')).toBe('acme/api');
    expect(credentialRepo('group/sub/app.git')).toBe('group/sub/app');
    expect(credentialRepo('group/../app')).toBeUndefined();
    expect(credentialRepo('acme')).toBeUndefined();
    expect(credentialRepo('../api')).toBeUndefined();
    expect(credentialRepo(undefined)).toBeUndefined();
  });

  test('get prints the token to git on stdout only', async () => {
    let auth = '';
    const { runtime, output, requests } = createTestRuntime(({ method, path, headers }) => {
      auth = headers.get('Authorization') ?? '';
      return method === 'POST' && path === '/api/github/credential'
        ? { status: 200, body: { username: 'x-access-token', password: SECRET, expiresAt: '2026-12-22T00:00:00Z' } }
        : notFound;
    }, inTurn);
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api.git') })).toBe(0);
    expect(output.stdout).toBe(`username=x-access-token\npassword=${SECRET}\n`);
    expect(output.stderr).toBe('');
    expect(requests[0]?.body).toEqual({ repo: 'acme/api', action: 'write' });
    expect(auth).toBe(`Bearer ${TURN}`);
  });

  test('a server that never answers ends the helper instead of holding up git', async () => {
    const { runtime, output } = createTestRuntime(() => notFound, {
      ...inTurn,
      client: {
        gitHosts: {
          createGitHubPushCredential: (_input: unknown, signal?: AbortSignal) =>
            new Promise((_resolve, reject) => signal?.addEventListener('abort', () => reject(new Error('aborted')))),
        },
      } as never,
    });
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api'), timeoutMs: 50 })).toBe(1);
    expect(output.stdout).toBe('');
    expect(output.stderr).toContain('no Git credential for acme/api');
  }, 5000);

  test('a request limit says to wait', async () => {
    const { runtime, output } = createTestRuntime(() => ({ status: 502, body: { code: 'git_host_limited', error: SECRET } }), inTurn);
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api') })).toBe(1);
    expect(output.stderr).toContain('limiting requests right now; wait a few minutes');
    expect(output.stderr).not.toContain(SECRET);
  });

  test('another Git host is asked for by its full address, nested groups included', async () => {
    const { runtime, output, requests } = createTestRuntime(
      () => ({ status: 200, body: { username: 'oauth2', password: SECRET } }), inTurn);
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('group/sub/app.git', 'gitlab.example.com') })).toBe(0);
    expect(requests[0]?.body).toEqual({ repo: 'https://gitlab.example.com/group/sub/app', action: 'write' });
    expect(output.stdout).toBe(`username=oauth2\npassword=${SECRET}\n`);
  });

  test('only a turn token authenticates the call: never the local secret or a saved login', async () => {
    // Outside a turn (no token, or a non-turn token in TON618_TOKEN) nothing is sent.
    for (const env of [{}, { TON618_TOKEN: 'ton_ls_localOWNERsecret' }, { TON618_TOKEN: 'ton_sk_apiKEY' }]) {
      const { runtime, output, requests } = createTestRuntime(() => notFound, {
        env, readLocalSecret: () => 'ton_ls_localOWNERsecret', readConfig: () => ({ token: 'ton_ses_saved' }),
      });
      expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api') })).toBe(1);
      expect(requests).toEqual([]);
      expect(output.stdout).toBe('');
      expect(output.stderr).toContain('no agent turn token');
      expect(output.stderr).not.toContain('ton_ls_');
    }
    // The turn's CLI token is the fallback when the turn exported no dedicated one.
    let auth = '';
    const { runtime } = createTestRuntime(({ headers }) => {
      auth = headers.get('Authorization') ?? '';
      return { status: 200, body: { username: 'x-access-token', password: SECRET } };
    }, { env: { TON618_TOKEN: 'ton_tt_cliTURNtoken' } });
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api') })).toBe(0);
    expect(auth).toBe('Bearer ton_tt_cliTURNtoken');
  });

  test('failures never print token material or server text to the agent', async () => {
    const leaky = (code: string, status: number) => ({
      status,
      body: { code, error: `leak ${SECRET}`, message: `leak ${SECRET}`, password: SECRET, details: SECRET },
    });
    for (const [code, status, reason] of [
      ['repo_mismatch', 403, "credentials cover only this thread's project repository"],
      ['rate_limited', 429, 'too many credential requests'],
      ['github_not_connected', 409, 'has to connect GitHub: Settings → Account → Integrations → GitHub'],
      ['github_app_missing', 409, "can't use this repository"],
      ['git_account_changed', 409, 'just connected another GitHub account; try again'],
      ['git_token_refused', 502, 'or reconnect it: Settings → Account → Integrations → GitHub'],
      ['git_person_left', 409, 'is no longer in this workspace'],
      ['git_repo_unavailable', 409, "has no access to this repository, or it doesn't exist"],
      ['git_host_auth_missing', 409, 'on this Git host: Settings → Account → Integrations\n'],
      ['git_credential_stays', 409, 'stays on the ton618 server'],
      ['sandbox_token_disallowed', 409, 'only be used on their own computer'],
      ['', 500, 'the server refused the request'],
    ] as const) {
      const { runtime, output } = createTestRuntime(() => leaky(code, status), inTurn);
      expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api') })).toBe(1);
      expect(output.stdout).toBe('');
      expect(output.stderr).toContain('ton: no Git credential for acme/api: ');
      expect(output.stderr).toContain(reason);
      expect(output.stderr).not.toContain(SECRET);
      expect(output.stderr).not.toContain('leak');
    }
    // A malformed success (no password, or a newline that could smuggle lines to git) fails closed.
    for (const body of [{ username: 'x-access-token' }, { username: 'x-access-token', password: `${SECRET}\nquit=1` }]) {
      const { runtime, output } = createTestRuntime(() => ({ status: 200, body }), inTurn);
      expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api') })).toBe(1);
      expect(output.stdout).toBe('');
      expect(output.stderr).not.toContain(SECRET);
    }
    // A network failure whose message carries a secret is not echoed either.
    const { runtime, output } = createTestRuntime(() => {
      throw new Error(`connect failed ${SECRET}`);
    }, inTurn);
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api') })).toBe(1);
    expect(output.stderr).not.toContain(SECRET);
  });

  test('an ended turn is said in plain words, once, also when an older server only says 401', async () => {
    const cases = [
      { status: 403, body: { code: 'turn_ended', error: `leak ${SECRET}` } }, // the credential route's own check
      { status: 401, body: { code: 'turn_ended', error: 'x' } },
      { status: 401, body: { code: 'unauthorized', error: 'unauthorized: invalid or unknown token' } },
    ];
    for (const answer of cases) {
      const { runtime, output } = createTestRuntime(() => answer, inTurn);
      expect(await runGitCredential('get', runtime, { readStdin: gitInput('acme/api') })).toBe(1);
      expect(output.stdout).toBe('');
      expect(output.stderr.split(TURN_ENDED_MESSAGE)).toHaveLength(2);
      expect(output.stderr.trim().split('\n')).toHaveLength(1);
      expect(output.stderr).not.toContain('leak');
      expect(output.stderr).not.toContain(TURN);
    }
  });

  test('other protocols are left to git; store/erase do nothing', async () => {
    const { runtime, output, requests } = createTestRuntime(() => notFound, inTurn);
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('a/b', 'github.com', 'http') })).toBe(0);
    expect(await runGitCredential('store', runtime, { readStdin: async () => `password=${SECRET}\n` })).toBe(0);
    expect(await runGitCredential('erase', runtime, { readStdin: async () => '' })).toBe(0);
    expect(requests).toEqual([]);
    expect(output.stdout + output.stderr).toBe('');
    expect(await runGitCredential('get', runtime, { readStdin: gitInput('') })).toBe(1);
    expect(output.stderr).toContain('without a repository path');
    expect(await runGitCredential('nope', runtime, { readStdin: async () => '' })).toBe(2);
    expect(await runGitCredential('probe', runtime, { readStdin: async () => '' })).toBe(0);
  });
});

describe('ton prs create opens the PR as the person (TON-371)', () => {
  const runGit: RunGit = async (args) => {
    if (args[0] === 'rev-parse') return { stdout: 'origin/feat/x\n', stderr: '', exitCode: 0 };
    if (args[0] === 'rev-list') return { stdout: '0\n', stderr: '', exitCode: 0 };
    if (args[0] === 'symbolic-ref' && args.includes('HEAD')) return { stdout: 'feat/x\n', stderr: '', exitCode: 0 };
    if (args[0] === 'symbolic-ref') return { stdout: 'origin/main\n', stderr: '', exitCode: 0 };
    if (args[0] === 'remote') return { stdout: 'git@github.com:acme/private.git\n', stderr: '', exitCode: 0 };
    return { stdout: '', stderr: '', exitCode: 1 };
  };
  const missing = (hostFallback?: boolean) => () => ({
    status: 409,
    body: { code: 'github_app_missing', error: 'Dan has to connect GitHub to use acme/private', ...(hostFallback === undefined ? {} : { hostFallback }) },
  });

  test("a computer that isn't the person's own never uses its gh login", async () => {
    const ghCalls: string[][] = [];
    const runGh: RunGh = async (args) => {
      ghCalls.push(args);
      return { stdout: 'https://github.com/acme/private/pull/3\n', stderr: '', exitCode: 0 };
    };
    const { runtime, output } = createTestRuntime(missing(true), {
      env: { TON618_THREAD_ID: 't1', TON618_GIT_IDENTITY: 'app' }, runGit, runGh,
    });
    expect(await runCli(['node', 'ton', 'prs', 'create', '--title', 'X'], '/repo', runtime)).toBe(1);
    expect(ghCalls).toEqual([]);
    expect(output.stderr).toContain('Dan has to connect GitHub to use acme/private');
    expect(output.stderr).toContain("gh on this computer isn't used");
  });

  test('the server can rule gh out whatever the environment says', async () => {
    const ghCalls: string[][] = [];
    const runGh: RunGh = async (args) => {
      ghCalls.push(args);
      return { stdout: '', stderr: '', exitCode: 0 };
    };
    const { runtime } = createTestRuntime(missing(false), { env: { TON618_THREAD_ID: 't1' }, runGit, runGh });
    expect(await runCli(['node', 'ton', 'prs', 'create', '--title', 'X'], '/repo', runtime)).toBe(1);
    expect(ghCalls).toEqual([]);
  });

  test("on the person's own computer gh may step in", async () => {
    const ghCalls: string[][] = [];
    const runGh: RunGh = async (args) => {
      ghCalls.push(args);
      return { stdout: 'https://github.com/acme/private/pull/3\n', stderr: '', exitCode: 0 };
    };
    const { runtime, output } = createTestRuntime(missing(true), {
      env: { TON618_THREAD_ID: 't1' }, runGit, runGh,
    });
    expect(await runCli(['node', 'ton', 'prs', 'create', '--title', 'X', '--json'], '/repo', runtime)).toBe(0);
    expect(ghCalls[0]?.slice(0, 2)).toEqual(['pr', 'create']);
    expect(JSON.parse(output.stdout).via).toBe('gh');
  });
});
