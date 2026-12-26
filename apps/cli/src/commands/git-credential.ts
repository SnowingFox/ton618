import type { CAC } from 'cac';
import type { TonCommandRuntime } from '../runtime';
import { turnEndedText } from '../turn-ended';

/**
 * `ton git-credential get|store|erase`: the git credential helper an agent turn configures for
 * its project's repository on a computer that isn't the person's own (TON-371).
 *
 * `get` asks the server (turn token) for the account of the person the turn works for and prints
 * it to git on stdout in the credential-helper format: on GitHub a short-lived token limited to
 * that one repository, on GitLab their token. That is the only place it is ever written: every
 * failure goes to stderr as a fixed message built from the request (repository) and the server's
 * error code. No response text, no token and no headers ever reach stderr, since git shows stderr
 * to the agent and it ends up in the transcript. `store` and `erase` are no-ops: nothing is
 * cached, so git asks again at every operation and a long turn never runs out of a token.
 */

export type GitCredentialInput = { protocol?: string; host?: string; path?: string };

/** Parses git's `key=value` credential lines (stops at a blank line). */
export const parseGitCredentialInput = (text: string): GitCredentialInput => {
  const out: GitCredentialInput = {};
  for (const raw of text.split(/\r?\n/)) {
    if (raw === '') break;
    const i = raw.indexOf('=');
    if (i <= 0) continue;
    const key = raw.slice(0, i);
    const value = raw.slice(i + 1);
    if (key === 'protocol' || key === 'host' || key === 'path') out[key] = value;
  }
  return out;
};

/** The repository path of a credential path ("owner/name", or "group/sub/name" on GitLab). */
export const credentialRepo = (path: string | undefined): string | undefined => {
  const parts = (path ?? '').replace(/^\/+|\/+$/g, '').replace(/\.git$/i, '').split('/');
  const ok = (s: string): boolean => /^[A-Za-z0-9._-]+$/.test(s) && s !== '.' && s !== '..';
  return parts.length >= 2 && parts.every(ok) ? parts.join('/') : undefined;
};

/** git waits for this helper, so it must not wait forever for a server that doesn't answer. */
const CREDENTIAL_TIMEOUT_MS = 45_000;

const ACCOUNT_PAGE = 'Settings → Account → Integrations';

/** Server error codes git may show the agent, each with a fixed, token-free explanation. */
const REASONS: Record<string, string> = {
  repo_mismatch: "credentials cover only this thread's project repository",
  read_only: 'side threads are read-only',
  github_not_connected: `the person this turn works for has to connect GitHub: ${ACCOUNT_PAGE} → GitHub`,
  github_app_missing: `the connected GitHub account can't use this repository: ${ACCOUNT_PAGE} → GitHub shows why`,
  git_host_auth_missing: `the person this turn works for has to connect their account on this Git host: ${ACCOUNT_PAGE}`,
  sandbox_token_disallowed: `their token for this Git host may only be used on their own computer; they can allow more: ${ACCOUNT_PAGE}`,
  git_credential_stays: 'the credential for this Git host stays on the ton618 server; start the turn as the person whose account it needs',
  git_person_left: 'the person this turn works for is no longer in this workspace',
  git_repo_unavailable: "the connected account has no access to this repository, or it doesn't exist",
  rate_limited: 'too many credential requests from this turn; wait a minute',
  forbidden: 'only agent turns get Git credentials',
  not_found: 'thread not found',
  git_account_changed: 'the person this turn works for just connected another GitHub account; try again',
  git_token_refused: `GitHub gave no working token, although the connected account has access; try again in a few minutes, or reconnect it: ${ACCOUNT_PAGE} → GitHub`,
  git_host_limited: 'the Git host is limiting requests right now; wait a few minutes and try again',
  github_error: "the Git host didn't answer; try again",
  no_turn_token: 'this shell has no agent turn token (credentials are issued only inside an agent turn)',
};

const readAll = async (): Promise<string> => {
  const chunks: Buffer[] = [];
  for await (const chunk of process.stdin) chunks.push(Buffer.from(chunk as Uint8Array));
  return Buffer.concat(chunks).toString('utf8');
};

export type GitCredentialDeps = {
  readStdin?: () => Promise<string>;
  timeoutMs?: number;
};

export const runGitCredential = async (
  op: string | undefined,
  runtime: TonCommandRuntime,
  deps: GitCredentialDeps = {}
): Promise<number> => {
  const stdin = deps.readStdin ?? readAll;
  if (op === 'probe') {
    return 0; // the server checks a runtime's CLI can serve as the helper before relying on it
  }
  if (op === 'store' || op === 'erase') {
    await stdin().catch(() => '');
    return 0;
  }
  if (op !== 'get') {
    runtime.stderr('usage: ton git-credential get|store|erase\n');
    return 2;
  }
  const input = parseGitCredentialInput(await stdin().catch(() => ''));
  const host = (input.host ?? '').toLowerCase();
  if (input.protocol !== 'https' || !/^[a-z0-9.-]+(:\d+)?$/.test(host)) {
    return 0; // not ours: let git try its other helpers (none are configured for this URL)
  }
  const path = credentialRepo(input.path);
  if (!path) {
    runtime.stderr(`ton: git asked for ${host} credentials without a repository path\n`);
    return 1;
  }
  const github = host === 'github.com' || host === 'www.github.com';
  const repo = github ? path : `${host}/${path}`;
  const fail = (code: string): number => {
    runtime.stderr(`ton: no Git credential for ${repo}: ${REASONS[code] ?? 'the server refused the request'}\n`);
    return 1;
  };
  // Only a turn token authenticates this call (the server refuses everything else, TON-348): the
  // one the turn exported for the helper, else the turn's CLI token. Never the local owner
  // secret or a saved login, which would otherwise be the client's fallback.
  const turnToken = [runtime.env.TON618_GIT_CREDENTIAL_TOKEN, runtime.env.TON618_TOKEN]
    .map((v) => v?.trim() ?? '')
    .find((v) => v.startsWith('ton_tt_'));
  if (!turnToken) return fail('no_turn_token');
  let res: { username?: unknown; password?: unknown };
  try {
    res = await runtime.createClient({ token: turnToken }).gitHosts.createGitHubPushCredential(
      { repo: github ? path : `https://${repo}`, action: 'write' },
      AbortSignal.timeout(deps.timeoutMs ?? CREDENTIAL_TIMEOUT_MS)
    );
  } catch (err) {
    const ended = turnEndedText(err, () => turnToken, runtime.resolveApiUrl());
    if (ended) {
      runtime.stderr(`ton: ${ended}\n`);
      return 1;
    }
    // Only the error *code* is used: the message and details are never printed.
    const code = typeof (err as { code?: unknown })?.code === 'string' ? (err as { code: string }).code : '';
    return fail(code);
  }
  const username = typeof res?.username === 'string' ? res.username : '';
  const password = typeof res?.password === 'string' ? res.password : '';
  if (!username || !password || /[\r\n\0]/.test(username + password)) return fail('github_error');
  runtime.stdout(`username=${username}\npassword=${password}\n`);
  return 0;
};

export const registerGitCredentialCommand = (cli: CAC, runtime: TonCommandRuntime): void => {
  cli
    .command('git-credential [op]', "Git credential helper for agent turns: the person's own Git access, one repository (get|store|erase)")
    .action(async (op: string | undefined) => {
      const code = await runGitCredential(op, runtime);
      if (code !== 0) process.exitCode = code;
    });
};
