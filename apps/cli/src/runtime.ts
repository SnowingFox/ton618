import { spawn, spawnSync } from 'node:child_process';
import {
  chmodSync,
  existsSync,
  mkdirSync,
  readFileSync,
  writeFileSync,
} from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join } from 'node:path';
import { Ton618ApiClient, Ton618ApiError } from '@ton618/core/api';
import { projectPlaceProblem, type Project, type ProjectPlace } from '@ton618/core/protocol';
import { defaultConfirm } from './cli/confirm';
import { SilentError } from './errors';

export const DEFAULT_API_URL = 'http://127.0.0.1:8618';
export const DEFAULT_REMOTE_API_URL = 'https://ton618.ai-skills.sh';

export type GlobalCliOptions = {
  ai?: boolean;
  json?: boolean;
  apiUrl?: string;
  token?: string;
  captain?: string;
  timeout?: number;
  tree?: boolean;
};

export type TonConfigUser = {
  id?: string;
  name?: string;
  email?: string;
  githubLogin?: string;
};

export type TonConfigFile = {
  apiUrl?: string;
  token?: string;
  workspaceId?: string;
  user?: TonConfigUser;
};

/** Result of one local `git` or `gh` invocation. */
export type GitRunResult = { stdout: string; stderr: string; exitCode: number };

/** Run `git <args>` in `cwd` on this machine (never throws; failures surface as a non-zero exitCode). */
export type RunGit = (args: string[], cwd: string) => Promise<GitRunResult>;

/** Run `gh <args>` in `cwd` on this machine (never throws; failures surface as a non-zero exitCode). */
export type RunGh = (args: string[], cwd: string) => Promise<GitRunResult>;

/** Default {@link RunGit}: spawns the local `git` binary without a shell or terminal prompts. */
export const defaultRunGit: RunGit = async (args, cwd) => {
  const result = spawnSync('git', args, {
    cwd,
    encoding: 'utf8',
    env: { ...process.env, GIT_TERMINAL_PROMPT: '0' },
    windowsHide: true,
  });
  if (result.error) {
    return { stdout: '', stderr: result.error.message, exitCode: 127 };
  }
  return {
    stdout: result.stdout ?? '',
    stderr: result.stderr ?? '',
    exitCode: result.status ?? 1,
  };
};

/** Default {@link RunGh}: spawns the local `gh` binary without interactive prompts. */
export const defaultRunGh: RunGh = async (args, cwd) => {
  const result = spawnSync('gh', args, {
    cwd,
    encoding: 'utf8',
    env: { ...process.env, GH_PROMPT_DISABLED: '1' },
    windowsHide: true,
  });
  if (result.error) {
    return { stdout: '', stderr: result.error.message, exitCode: 127 };
  }
  return {
    stdout: result.stdout ?? '',
    stderr: result.stderr ?? '',
    exitCode: result.status ?? 1,
  };
};

export type TonCommandRuntime = {
  /**
   * Whether calls to the resolved server carry a credential (flag, $TON618_TOKEN, a saved login
   * for that server, or the local secret on this computer). Used to explain a 401.
   */
  hasCredential?: (options?: GlobalCliOptions) => boolean;
  /** The token calls are sent with, if any. Only to tell what kind it is; never print it. */
  resolveToken?: (options?: GlobalCliOptions) => string | undefined;
  cwd: string;
  env: Record<string, string | undefined>;
  stdout: (chunk: string) => void;
  /** Optional binary stdout writer used by commands that stream raw bytes (`ton drive get -o -`). */
  stdoutBytes?: (chunk: Uint8Array) => void;
  stderr: (chunk: string) => void;
  isTTY: boolean;
  now: () => Date;
  sleep: (ms: number) => Promise<void>;
  readConfig: () => TonConfigFile;
  writeConfig: (config: TonConfigFile) => void;
  createClient: (options?: GlobalCliOptions) => Ton618ApiClient;
  resolveApiUrl: (options?: GlobalCliOptions) => string;
  resolveCaptainId: (options?: GlobalCliOptions) => string | undefined;
  /** Local git runner (`ton worktree current` outside a thread, `ton prs`). Stubbed in tests. */
  runGit: RunGit;
  /** Local GitHub CLI runner (`ton prs create`). Stubbed in tests. */
  runGh: RunGh;
  /** Yes/no TTY prompt for destructive actions (only called when prompting is allowed). Stubbed in tests. */
  confirm: (message: string) => Promise<boolean>;
  /** Open a URL or file in the browser (`open` / `xdg-open`). Stubbed in tests. */
  openUrl: (target: string) => Promise<boolean>;
  /** Write a local file (mode 0600). Stubbed in tests. */
  writeFile: (path: string, content: string) => void;
  /** Read a local file the user named (`--key <file>`). Stubbed in tests. */
  readFile: (path: string) => string;
};

export type TonCommandRuntimeOverrides = Partial<
  Omit<TonCommandRuntime, 'createClient' | 'resolveApiUrl' | 'resolveCaptainId'>
> & {
  /** Local owner secret reader (default {@link readLocalSecret}). Stubbed in tests. */
  readLocalSecret?: () => string | undefined;
  client?: Ton618ApiClient;
  createClient?: (options?: GlobalCliOptions) => Ton618ApiClient;
  resolveApiUrl?: (options?: GlobalCliOptions) => string;
  resolveCaptainId?: (options?: GlobalCliOptions) => string | undefined;
};

export const tonConfigFilePath = (
  env: Record<string, string | undefined> = process.env
): string => {
  const home = env.HOME || homedir();
  return join(home, '.ton618', 'config.json');
};

/**
 * Read optional user defaults from `~/.ton618/config.json`.
 * Never throws on missing or malformed config files.
 */
export const readDefaultTonConfig = (
  env: Record<string, string | undefined> = process.env
): TonConfigFile => {
  const configPath = tonConfigFilePath(env);
  if (!existsSync(configPath)) {
    return {};
  }
  try {
    const parsed = JSON.parse(readFileSync(configPath, 'utf-8')) as unknown;
    if (parsed && typeof parsed === 'object') {
      const obj = parsed as Record<string, unknown>;
      const rawUser =
        obj.user && typeof obj.user === 'object' && !Array.isArray(obj.user)
          ? (obj.user as Record<string, unknown>)
          : undefined;
      const user: TonConfigUser | undefined = rawUser
        ? {
            ...(typeof rawUser.id === 'string' ? { id: rawUser.id } : {}),
            ...(typeof rawUser.name === 'string' ? { name: rawUser.name } : {}),
            ...(typeof rawUser.email === 'string' ? { email: rawUser.email } : {}),
            ...(typeof rawUser.githubLogin === 'string'
              ? { githubLogin: rawUser.githubLogin }
              : {}),
          }
        : undefined;
      return {
        apiUrl: typeof obj.apiUrl === 'string' ? obj.apiUrl : undefined,
        token: typeof obj.token === 'string' ? obj.token : undefined,
        workspaceId:
          typeof obj.workspaceId === 'string' ? obj.workspaceId : undefined,
        ...(user && Object.keys(user).length > 0 ? { user } : {}),
      };
    }
  } catch {
    // Ignore malformed optional config file.
  }
  return {};
};

/** Persist `~/.ton618/config.json` with strict `0o600` file permissions. */
export const writeDefaultTonConfig = (
  config: TonConfigFile,
  env: Record<string, string | undefined> = process.env
): void => {
  const configPath = tonConfigFilePath(env);
  mkdirSync(dirname(configPath), { recursive: true, mode: 0o700 });
  const clean: TonConfigFile = {};
  if (config.apiUrl?.trim()) clean.apiUrl = config.apiUrl.trim();
  if (config.token?.trim()) clean.token = config.token.trim();
  if (config.workspaceId?.trim()) clean.workspaceId = config.workspaceId.trim();
  if (config.user && Object.keys(config.user).length > 0) {
    clean.user = config.user;
  }
  writeFileSync(configPath, `${JSON.stringify(clean, null, 2)}\n`, {
    encoding: 'utf-8',
    mode: 0o600,
  });
  try {
    chmodSync(configPath, 0o600);
  } catch {
    // Windows does not enforce POSIX chmod modes.
  }
};

/**
 * The local owner secret (`ton_ls_…`) ton618-server writes to `$TON618_LOCAL_SECRET_FILE`
 * (default `~/.ton618/local-secret`). Sent as the bearer token when no token is configured
 * and the API is on this computer: with machines enabled the server trusts loopback callers
 * only with it (containers reach loopback ports but cannot read host files).
 */
export const readLocalSecret = (
  env: Record<string, string | undefined> = process.env
): string | undefined => {
  const home = env.HOME || homedir();
  const configured = env.TON618_LOCAL_SECRET_FILE?.trim();
  const path = configured
    ? configured.replace(/^~(?=$|\/)/, home)
    : join(home, '.ton618', 'local-secret');
  try {
    const secret = readFileSync(path, 'utf-8').trim();
    return secret.startsWith('ton_ls_') ? secret : undefined;
  } catch {
    return undefined;
  }
};

/**
 * Whether two API URLs name the same server: same scheme, host and port, ignoring a trailing
 * slash, letter case and default ports. Unparseable URLs only match themselves.
 */
export const sameApiUrl = (a: string, b: string): boolean => {
  const norm = (raw: string): string => {
    const trimmed = raw.trim().replace(/\/+$/, '');
    try {
      const u = new URL(trimmed);
      return `${u.protocol}//${u.host}${u.pathname.replace(/\/+$/, '')}`.toLowerCase();
    } catch {
      return trimmed.toLowerCase();
    }
  };
  return norm(a) === norm(b);
};

/**
 * Why a call to `apiUrl` carries no credentials, for the 401 message: the saved login belongs to
 * another server, or there is none ("" when a token was sent).
 */
export const missingCredentialHint = (
  apiUrl: string,
  config: TonConfigFile,
  sentToken: boolean
): string => {
  if (sentToken) return '';
  const savedFor = config.token?.trim() ? config.apiUrl?.trim() || DEFAULT_API_URL : '';
  if (savedFor && !sameApiUrl(savedFor, apiUrl)) {
    return `Your saved login (~/.ton618/config.json) is for ${savedFor}, not ${apiUrl}. Inside a ton618 turn use the turn's $TON618_TOKEN; otherwise run \`ton login --server ${apiUrl}\`.`;
  }
  return `Not signed in to ${apiUrl}. Run \`ton login --server ${apiUrl}\`, or pass --token / $TON618_TOKEN.`;
};

/** Whether `apiUrl` points at this computer (never send the local secret elsewhere). */
export const isLocalApiUrl = (apiUrl: string): boolean => {
  try {
    const host = new URL(apiUrl).hostname.replace(/^\[|\]$/g, '').toLowerCase();
    return (
      host === 'localhost' ||
      host.endsWith('.localhost') ||
      host === '::1' ||
      /^127\.\d+\.\d+\.\d+$/.test(host)
    );
  } catch {
    return false;
  }
};

/**
 * The text of a flag as cac hands it over: `true` when its value is missing, an array when it is
 * repeated. The last text counts, so a repeated `--token` never falls back to another credential.
 */
const flagText = (value: unknown): string | undefined =>
  (Array.isArray(value) ? value : [value])
    .filter((v): v is string => typeof v === 'string')
    .at(-1)
    ?.trim();

/**
 * Create a runtime container with dependency injection for API client,
 * environment, clock, and output streams.
 */
export const createTonCommandRuntime = (
  cwd = process.cwd(),
  overrides: TonCommandRuntimeOverrides = {}
): TonCommandRuntime => {
  const env = overrides.env ?? process.env;
  const readConfig = overrides.readConfig ?? (() => readDefaultTonConfig(env));
  const writeConfig =
    overrides.writeConfig ?? ((config: TonConfigFile) => writeDefaultTonConfig(config, env));

  const resolveApiUrl =
    overrides.resolveApiUrl ??
    ((options?: GlobalCliOptions): string => {
      const raw =
        flagText(options?.apiUrl) ||
        env.TON618_API_URL?.trim() ||
        readConfig().apiUrl?.trim() ||
        DEFAULT_API_URL;
      return raw.replace(/\/+$/, '');
    });

  const resolveToken = (options?: GlobalCliOptions): string | undefined => {
    const explicit = flagText(options?.token) || env.TON618_TOKEN?.trim();
    if (explicit) return explicit;
    // `ton login` saved a token for one server (config.apiUrl). It is sent only to that server:
    // an agent turn pointed at another server ($TON618_API_URL, e.g. the local one while the
    // config holds a cloud sign-in) would otherwise send a foreign token and get a 401 (TON-140).
    const apiUrl = resolveApiUrl(options);
    const config = readConfig();
    const saved = config.token?.trim();
    if (saved && sameApiUrl(config.apiUrl ?? DEFAULT_API_URL, apiUrl)) return saved;
    // On the server's own computer, the local owner secret (written by ton618-server).
    return isLocalApiUrl(apiUrl)
      ? (overrides.readLocalSecret ?? (() => readLocalSecret(env)))()
      : undefined;
  };

  const resolveCaptainId =
    overrides.resolveCaptainId ??
    ((options?: GlobalCliOptions): string | undefined => {
      const flag = options?.captain?.trim();
      const raw =
        (flag && flag.toLowerCase() !== 'me' ? flag : undefined) ||
        env.TON618_CAPTAIN_ID?.trim() ||
        env.TON618_BOT_ID?.trim();
      return raw || undefined;
    });

  const createClient =
    overrides.createClient ??
    ((options?: GlobalCliOptions): Ton618ApiClient => {
      if (overrides.client) {
        return overrides.client;
      }
      const baseUrl = resolveApiUrl(options);
      const token = resolveToken(options);
      const timeoutMs =
        typeof options?.timeout === 'number' && options.timeout > 0
          ? options.timeout * 1000
          : undefined;

      const fetchImpl: typeof globalThis.fetch = timeoutMs
        ? ((input, init) => {
            const signal = init?.signal
              ? AbortSignal.any([init.signal, AbortSignal.timeout(timeoutMs)])
              : AbortSignal.timeout(timeoutMs);
            return globalThis.fetch(input, { ...init, signal });
          }) as typeof globalThis.fetch
        : globalThis.fetch.bind(globalThis);

      // Inside an agent turn, tell the server which thread is acting so issue activity is
      // attributed to the bot or crew thread instead of the local owner. The server only
      // trusts it for local-owner callers and only when the thread exists.
      const actingThreadId = env.TON618_THREAD_ID?.trim();
      const actingTurnId = env.TON618_TURN_ID?.trim();
      return new Ton618ApiClient({
        baseUrl,
        fetch: fetchImpl,
        getAuthToken: token ? () => token : undefined,
        headers: actingThreadId
          ? { 'X-Ton618-Acting-Thread': actingThreadId, ...(actingTurnId ? { 'X-Ton618-Acting-Turn': actingTurnId } : {}) }
          : undefined,
      });
    });

  return {
    hasCredential: (options?: GlobalCliOptions) => Boolean(resolveToken(options)),
    resolveToken,
    cwd,
    env,
    stdout: overrides.stdout ?? ((chunk: string) => {
      process.stdout.write(chunk);
    }),
    stdoutBytes: overrides.stdoutBytes ?? (overrides.stdout ? undefined : (chunk: Uint8Array) => {
      process.stdout.write(chunk);
    }),
    stderr: overrides.stderr ?? ((chunk: string) => {
      process.stderr.write(chunk);
    }),
    isTTY: overrides.isTTY ?? process.stdout.isTTY === true,
    now: overrides.now ?? (() => new Date()),
    sleep:
      overrides.sleep ??
      ((ms: number) => new Promise((resolve) => setTimeout(resolve, ms))),
    readConfig,
    writeConfig,
    createClient,
    resolveApiUrl,
    resolveCaptainId,
    runGit: overrides.runGit ?? defaultRunGit,
    runGh: overrides.runGh ?? defaultRunGh,
    confirm: overrides.confirm ?? defaultConfirm,
    openUrl: overrides.openUrl ?? defaultOpenUrl,
    writeFile: overrides.writeFile ?? defaultWriteFile,
    readFile: overrides.readFile ?? defaultReadFile,
  };
};

/** Reads a file the user named, with `~/` expanded. */
export const defaultReadFile = (path: string): string => {
  const expanded = path.startsWith('~/') ? `${process.env.HOME ?? ''}/${path.slice(2)}` : path;
  return readFileSync(expanded, 'utf-8');
};

/** Opens a URL or file with the platform opener; false when none ran. */
export const defaultOpenUrl = async (target: string): Promise<boolean> => {
  const [cmd, args] =
    process.platform === 'darwin'
      ? (['open', [target]] as const)
      : process.platform === 'win32'
        ? (['cmd', ['/c', 'start', '', target]] as const)
        : (['xdg-open', [target]] as const);
  return new Promise((resolve) => {
    try {
      const child = spawn(cmd, [...args], {
        stdio: 'ignore',
        detached: true,
        windowsHide: true,
      });
      child.on('error', () => resolve(false));
      child.on('spawn', () => {
        child.unref();
        resolve(true);
      });
    } catch {
      resolve(false);
    }
  });
};

const defaultWriteFile = (path: string, content: string): void => {
  writeFileSync(path, content, { mode: 0o600 });
};

/**
 * The thread this CLI runs inside, from `$TON618_THREAD_ID` (set by ton618 for
 * every agent thread). Undefined when run from a plain terminal.
 */
export const resolveCurrentThreadId = (
  runtime: TonCommandRuntime
): string | undefined => runtime.env.TON618_THREAD_ID?.trim() || undefined;

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Only TH-n is reserved. Bare numbers can be ID prefixes, and e.g. deploy-2 is a title.
export const isThreadCode = (input: string): boolean => /^th-\d+$/i.test(input.trim());

/** Resolve a thread argument once. Endpoints such as peek and related take the code directly. */
export const resolveThreadRef = async (
  client: Ton618ApiClient,
  input: string,
  runtime: TonCommandRuntime,
  options?: GlobalCliOptions
): Promise<string> => {
  const trimmed = input.trim();
  if (!trimmed) throw new SilentError('Thread ID is required.');
  if (trimmed === 'me') {
    const envSelf = resolveCurrentThreadId(runtime);
    if (envSelf) {
      return isThreadCode(envSelf) ? envSelf.toUpperCase() : envSelf;
    }
    const capId = runtime.resolveCaptainId(options);
    if (!capId) {
      throw new SilentError(
        'Cannot resolve "me": not inside a ton618 thread ($TON618_THREAD_ID is unset) and no captain is set (--captain <id> or $TON618_CAPTAIN_ID).'
      );
    }
    if (UUID_RE.test(capId)) return capId;
    if (isThreadCode(capId)) return resolveThreadCode(client, capId, true);
    const fromFlag = options?.captain?.trim();
    if (fromFlag && fromFlag.toLowerCase() !== 'me') {
      return resolveCaptainFromList(client, capId, true);
    }
    return capId;
  }
  if (UUID_RE.test(trimmed)) return trimmed;
  if (isThreadCode(trimmed)) return trimmed.toUpperCase();

  // A prefix or title that looks unique on the first page may target someone else. Check
  // every page, including archived threads, and don't guess between a prefix and a title.
  const lower = trimmed.toLowerCase();
  const limit = 500;
  const seen = new Set<string>();
  const matches: Array<{ id: string; code?: string; title?: string }> = [];
  let matchCount = 0;
  for (let offset = 0; ; offset += limit) {
    const page = await client.listThreads({ archived: true, automations: 'shown', limit, offset });
    let fresh = 0;
    for (const t of page) {
      if (seen.has(t.id)) continue;
      seen.add(t.id);
      fresh += 1;
      if (t.id.toLowerCase() === lower) return t.id;
      const isPrefix = t.id.toLowerCase().startsWith(lower);
      const isTitle = (t.title ?? '').trim().toLowerCase() === lower;
      if (!isPrefix && !isTitle) continue;
      matchCount += 1;
      if (matches.length < 5) matches.push(t);
    }
    if (page.length < limit || fresh === 0) break;
  }
  if (matchCount > 1) {
    const sample = matches
      .map((m) => `${m.code || m.id.slice(0, 8)} (${m.title || 'untitled'})`)
      .join(', ');
    throw new SilentError(
      `Ambiguous thread "${trimmed}" matches ${matchCount} threads: ${sample}. Use a thread code (TH-n) or full ID.`
    );
  }
  if (matchCount === 0) {
    throw new SilentError(`Thread "${trimmed}" not found. Run \`ton threads list\` to see threads.`);
  }
  return matches[0]!.id;
};

// Activity has always accepted exact, workspace-scoped codes, even on older servers. Unlike
// list search it includes side threads, has no page limit, and cannot match a lookalike title.
const resolveThreadCode = async (client: Ton618ApiClient, ref: string, botOnly = false): Promise<string> => {
  const code = ref.toUpperCase();
  try {
    const act = await client.getThreadActivity(code);
    if (act.threadId && act.code?.toUpperCase() === code && (!botOnly || act.role === 'bot')) {
      return act.threadId;
    }
  } catch (error) {
    if (error instanceof Ton618ApiError && error.status === 403 && error.code === 'insufficient_scope') {
      // A write-only (threads-scoped) API key cannot call GET /activity, but the server
      // accepts TH-n directly on thread write routes and captainId bodies and enforces scope/visibility there.
      return code;
    }
    if (!(error instanceof Ton618ApiError) || error.status !== 404) throw error;
  }
  const noun = botOnly ? 'Bot' : 'Thread';
  throw new SilentError(`${noun} ${code} not found (404). Run \`ton ${botOnly ? 'bots' : 'threads'} list\` to see available IDs.`);
};

/** ID-only operations (including tell's self check) need the canonical ID, not a code. */
export const resolveThreadId = async (
  client: Ton618ApiClient,
  input: string,
  runtime: TonCommandRuntime,
  options?: GlobalCliOptions
): Promise<string> => {
  const ref = await resolveThreadRef(client, input, runtime, options);
  return isThreadCode(ref) ? resolveThreadCode(client, ref) : ref;
};

const resolveCaptainFromList = async (
  client: Ton618ApiClient,
  raw: string,
  tolerateListUnavailable = false
): Promise<string> => {
  let captains: Awaited<ReturnType<Ton618ApiClient['listCaptains']>>;
  try {
    captains = await client.listCaptains();
  } catch (error) {
    if (
      tolerateListUnavailable &&
      error instanceof Ton618ApiError &&
      (error.status === 404 || (error.status === 403 && error.code === 'insufficient_scope'))
    ) {
      return raw;
    }
    throw error;
  }
  const lower = raw.toLowerCase();

  const exact = captains.find((c) => c.id.toLowerCase() === lower);
  if (exact) return exact.id;

  const matched = captains.filter(
    (c) =>
      c.id.toLowerCase().startsWith(lower) ||
      (c.title ?? '').trim().toLowerCase() === lower
  );
  if (matched.length === 1) return matched[0]!.id;
  if (matched.length > 1) {
    const sample = matched
      .slice(0, 5)
      .map((c) => `${c.code || c.id.slice(0, 8)} (${c.title || 'untitled'})`)
      .join(', ');
    throw new SilentError(
      `Ambiguous bot "${raw}" matches ${matched.length} bots: ${sample}. Use a thread code (TH-n) or full ID.`
    );
  }

  return raw;
};

/**
 * Resolve a captain reference (thread code, explicit ID, short prefix, name, or `me`/omitted -> `$TON618_CAPTAIN_ID`).
 */
export const resolveCaptainRef = async (
  client: Ton618ApiClient,
  input: string | undefined,
  runtime: TonCommandRuntime,
  options?: GlobalCliOptions
): Promise<string> => {
  const raw = input?.trim();
  if (!raw || raw === 'me') {
    const capId = runtime.resolveCaptainId(options);
    if (!capId) {
      throw new SilentError(
        'Bot ID is required (pass <botId>, --captain <id>, or set $TON618_BOT_ID / $TON618_CAPTAIN_ID).'
      );
    }
    if (UUID_RE.test(capId)) return capId;
    if (isThreadCode(capId)) return resolveThreadCode(client, capId, true);
    const fromFlag = options?.captain?.trim();
    if (fromFlag && fromFlag.toLowerCase() !== 'me') {
      return resolveCaptainFromList(client, capId, true);
    }
    return capId;
  }
  if (isThreadCode(raw)) return resolveThreadCode(client, raw, true);
  if (UUID_RE.test(raw)) {
    return raw;
  }

  return resolveCaptainFromList(client, raw);
};

/**
 * Resolve a target ID, short prefix, or exact case-insensitive target name.
 */
export const resolveTargetId = async (
  client: Ton618ApiClient,
  input: string
): Promise<string> => {
  const trimmed = input.trim();
  if (!trimmed) {
    throw new SilentError('Target ID or name is required.');
  }
  const targets = await client.listTargets();
  const lower = trimmed.toLowerCase();

  const exact = targets.find((t) => t.id.toLowerCase() === lower);
  if (exact) return exact.id;

  const byName = targets.filter((t) => t.name.trim().toLowerCase() === lower);
  if (byName.length === 1) return byName[0]!.id;

  const prefix = targets.filter((t) => t.id.toLowerCase().startsWith(lower));
  if (prefix.length === 1) return prefix[0]!.id;
  if (prefix.length > 1) {
    throw new SilentError(
      `Ambiguous target prefix "${trimmed}": ${prefix.map((t) => `${t.id} (${t.name})`).join(', ')}`
    );
  }

  return trimmed;
};

/** The place a resolved target id is, for `projectPlaceProblem`. */
export const targetPlace = (targetId: string): ProjectPlace =>
  targetId === 'cloud' || targetId.startsWith('tgt-cloud-') ? 'cloud' : { id: targetId };

/**
 * Resolve a project ID, short prefix, slug, or exact case-insensitive name. With a place it also
 * refuses one that the project can't run on, as the app does (`projectPlaceProblem`, TON-369).
 */
export const resolveProjectId = async (
  client: Ton618ApiClient,
  input: string,
  place?: ProjectPlace
): Promise<string> => {
  const { id, project } = await findProject(client, input);
  const problem = place && projectPlaceProblem(project, place);
  if (problem) throw new SilentError(`${problem}.`);
  return id;
};

const findProject = async (
  client: Ton618ApiClient,
  input: string
): Promise<{ id: string; project?: Project }> => {
  const trimmed = input.trim();
  if (!trimmed) {
    throw new SilentError('Project ID or name is required.');
  }
  const projects = await client.listProjects();
  const lower = trimmed.toLowerCase();

  const exact = projects.find(
    (p) =>
      p.id.toLowerCase() === lower ||
      (p.slug && p.slug.toLowerCase() === lower)
  );
  if (exact) return { id: exact.id, project: exact };

  const byName = projects.filter((p) => p.name.trim().toLowerCase() === lower);
  if (byName.length === 1) return { id: byName[0]!.id, project: byName[0] };

  const prefix = projects.filter((p) => p.id.toLowerCase().startsWith(lower));
  if (prefix.length === 1) return { id: prefix[0]!.id, project: prefix[0] };
  if (prefix.length > 1) {
    throw new SilentError(
      `Ambiguous project prefix "${trimmed}": ${prefix.map((p) => `${p.id.slice(0, 8)} (${p.name})`).join(', ')}`
    );
  }

  return { id: trimmed };
};
