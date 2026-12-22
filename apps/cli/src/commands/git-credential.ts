import type { CAC } from 'cac';
import type { TonCommandRuntime } from '../runtime';
import { turnEndedText } from '../turn-ended';

/**
 * `ton git-credential get|store|erase`: the git credential helper an agent turn configures for
 * its project's GitHub repository when the workspace pushes as its GitHub App (TON-348).
 *
 * `get` asks the server (turn token) for a short-lived installation token scoped to that one
 * repository and prints it to git on stdout in the credential-helper format. That is the only
 * place the token is ever written: every failure goes to stderr as a fixed message built from
 * the request (repository) and the server's error code. No response text, no token and no
 * headers ever reach stderr, since git shows stderr to the agent and it ends up in the
 * transcript. `store` and `erase` are no-ops: nothing is cached.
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

/** "owner/name" from a credential path ("owner/name.git", "/owner/name/") or undefined. */
export const credentialRepo = (path: string | undefined): string | undefined => {
  const parts = (path ?? '').replace(/^\/+|\/+$/g, '').replace(/\.git$/i, '').split('/');
  if (parts.length < 2) return undefined;
  const [owner, name] = parts;
  const ok = (s: string | undefined): s is string => !!s && /^[A-Za-z0-9._-]+$/.test(s) && s !== '.' && s !== '..';
  return ok(owner) && ok(name) ? `${owner}/${name.replace(/\.git$/i, '')}` : undefined;
};

/** Server error codes git may show the agent, each with a fixed, token-free explanation. */
const REASONS: Record<string, string> = {
  repo_mismatch: "push credentials cover only this thread's project repository",
  read_only: 'side threads are read-only',
  device_identity: "this workspace pushes with the device's own git login",
  github_app_missing: "the workspace GitHub App doesn't cover this repository (Settings → Integrations → GitHub)",
  rate_limited: 'too many credential requests from this turn; wait a minute',
  forbidden: 'only agent turns get push credentials',
  not_found: 'thread not found',
  github_error: "GitHub didn't issue a token; try again",
  no_turn_token: 'this shell has no agent turn token (push credentials are issued only inside an agent turn)',
};

const readAll = async (): Promise<string> => {
  const chunks: Buffer[] = [];
  for await (const chunk of process.stdin) chunks.push(Buffer.from(chunk as Uint8Array));
  return Buffer.concat(chunks).toString('utf8');
};

export type GitCredentialDeps = {
  readStdin?: () => Promise<string>;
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
  if (input.protocol !== 'https' || (host !== 'github.com' && host !== 'www.github.com')) {
    return 0; // not ours: let git try its other helpers (none are configured for this URL)
  }
  const repo = credentialRepo(input.path);
  if (!repo) {
    runtime.stderr('ton: git asked for github.com credentials without a repository path\n');
    return 1;
  }
  const fail = (code: string): number => {
    runtime.stderr(`ton: no GitHub credential for ${repo}: ${REASONS[code] ?? 'the server refused the request'}\n`);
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
    res = await runtime.createClient({ token: turnToken }).gitHosts.createGitHubPushCredential({ repo, action: 'write' });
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
    .command('git-credential [op]', 'Git credential helper for agent pushes through the workspace GitHub App (get|store|erase)')
    .action(async (op: string | undefined) => {
      const code = await runGitCredential(op, runtime);
      if (code !== 0) process.exitCode = code;
    });
};
