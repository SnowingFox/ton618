import { spawn, spawnSync } from 'node:child_process';
import {
  chmodSync,
  cpSync,
  existsSync,
  lstatSync,
  mkdirSync,
  readFileSync,
  renameSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join } from 'node:path';
import { GalaxiaApiClient, GalaxiaApiError } from '@galaxia/core/api';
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

export type GalaxiaConfigUser = {
  id?: string;
  name?: string;
  email?: string;
  githubLogin?: string;
};

export type GalaxiaConfigFile = {
  apiUrl?: string;
  token?: string;
  workspaceId?: string;
  user?: GalaxiaConfigUser;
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

export type GalaxiaCommandRuntime = {
  /**
   * Whether calls to the resolved server carry a credential (flag, $GALAXIA_TOKEN, a saved login
   * for that server, or the local secret on this computer). Used to explain a 401.
   */
  hasCredential?: (options?: GlobalCliOptions) => boolean;
  cwd: string;
  env: Record<string, string | undefined>;
  stdout: (chunk: string) => void;
  stderr: (chunk: string) => void;
  isTTY: boolean;
  now: () => Date;
  sleep: (ms: number) => Promise<void>;
  readConfig: () => GalaxiaConfigFile;
  writeConfig: (config: GalaxiaConfigFile) => void;
  createClient: (options?: GlobalCliOptions) => GalaxiaApiClient;
  resolveApiUrl: (options?: GlobalCliOptions) => string;
  resolveCaptainId: (options?: GlobalCliOptions) => string | undefined;
  /** Local git runner (`galaxia worktree current` outside a thread, `galaxia prs`). Stubbed in tests. */
  runGit: RunGit;
  /** Local GitHub CLI runner (`galaxia prs create`). Stubbed in tests. */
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

export type GalaxiaCommandRuntimeOverrides = Partial<
  Omit<GalaxiaCommandRuntime, 'createClient' | 'resolveApiUrl' | 'resolveCaptainId'>
> & {
  /** Local owner secret reader (default {@link readLocalSecret}). Stubbed in tests. */
  readLocalSecret?: () => string | undefined;
  client?: GalaxiaApiClient;
  createClient?: (options?: GlobalCliOptions) => GalaxiaApiClient;
  resolveApiUrl?: (options?: GlobalCliOptions) => string;
  resolveCaptainId?: (options?: GlobalCliOptions) => string | undefined;
};

export const galaxiaConfigFilePath = (
  env: Record<string, string | undefined> = process.env
): string => {
  const home = env.HOME || homedir();
  return join(home, '.galaxia', 'config.json');
};

/** Pre-rename (TON-187) environment prefix; still read as a fallback. */
export const LEGACY_ENV_PREFIX = 'TON618_';
export const ENV_PREFIX = 'GALAXIA_';

/**
 * Map pre-rename `TON618_*` environment variables to `GALAXIA_*` (TON-187). Returns a new env
 * object where `GALAXIA_<X>` is taken from `TON618_<X>` whenever `GALAXIA_<X>` is unset (the new
 * name wins when both are set), plus the legacy names that were used.
 */
export const normalizeLegacyEnv = (
  env: Record<string, string | undefined>
): { env: Record<string, string | undefined>; legacy: string[] } => {
  const out: Record<string, string | undefined> = { ...env };
  const legacy: string[] = [];
  for (const name of Object.keys(env)) {
    if (!name.startsWith(LEGACY_ENV_PREFIX) || name.length === LEGACY_ENV_PREFIX.length) continue;
    const newName = ENV_PREFIX + name.slice(LEGACY_ENV_PREFIX.length);
    if (out[newName] !== undefined) continue;
    const value = env[name];
    if (value === undefined) continue;
    out[newName] = value;
    legacy.push(name);
  }
  legacy.sort();
  return { env: out, legacy };
};

let legacyEnvWarned = false;

/** One deprecation line per CLI process when legacy TON618_* variables were used. */
export const warnLegacyEnvOnce = (legacy: string[]): void => {
  if (legacyEnvWarned || legacy.length === 0) return;
  legacyEnvWarned = true;
  console.error(
    `deprecated: TON618_* environment variables are renamed to GALAXIA_*; still reading ${legacy.join(', ')} for this release (update your config)`
  );
};

/**
 * TON-187 first start: when only `~/.ton618` exists, MOVE it to `~/.galaxia` and leave a
 * permanent symlink `~/.ton618 -> ~/.galaxia` (absolute paths stored in the database and the
 * local secret keep resolving through it). Does nothing when `~/.galaxia` exists, when
 * `~/.ton618` is missing or is already a symlink. Returns true when it moved the directory.
 */
export const migrateLegacyHome = (env: Record<string, string | undefined> = process.env): boolean => {
  const home = env.HOME || homedir();
  if (!home) return false;
  const oldDir = join(home, '.ton618');
  const newDir = join(home, '.galaxia');
  try {
    const st = lstatSync(oldDir);
    if (st.isSymbolicLink() || !st.isDirectory()) return false;
    if (existsSync(newDir)) return false;
    try {
      renameSync(oldDir, newDir);
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== 'EXDEV') return false;
      cpSync(oldDir, newDir, { recursive: true, verbatimSymlinks: true });
      rmSync(oldDir, { recursive: true, force: true });
    }
    try {
      symlinkSync(newDir, oldDir);
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== 'EEXIST') throw err;
    }
    return true;
  } catch {
    return false;
  }
};

/**
 * Read optional user defaults from `~/.galaxia/config.json`.
 * Never throws on missing or malformed config files.
 */
export const readDefaultGalaxiaConfig = (
  env: Record<string, string | undefined> = process.env
): GalaxiaConfigFile => {
  const configPath = galaxiaConfigFilePath(env);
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
      const user: GalaxiaConfigUser | undefined = rawUser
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

/** Persist `~/.galaxia/config.json` with strict `0o600` file permissions. */
export const writeDefaultGalaxiaConfig = (
  config: GalaxiaConfigFile,
  env: Record<string, string | undefined> = process.env
): void => {
  const configPath = galaxiaConfigFilePath(env);
  mkdirSync(dirname(configPath), { recursive: true, mode: 0o700 });
  const clean: GalaxiaConfigFile = {};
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
 * The local owner secret (`galaxia_ls_…`) galaxia-server writes to `$GALAXIA_LOCAL_SECRET_FILE`
 * (default `~/.galaxia/local-secret`). Sent as the bearer token when no token is configured
 * and the API is on this computer: with machines enabled the server trusts loopback callers
 * only with it (containers reach loopback ports but cannot read host files).
 */
export const readLocalSecret = (
  env: Record<string, string | undefined> = process.env
): string | undefined => {
  const home = env.HOME || homedir();
  const configured = env.GALAXIA_LOCAL_SECRET_FILE?.trim();
  // ~/.galaxia first; the pre-rename ~/.ton618 path is still tried (the migration turns it into
  // a symlink, but the CLI may run before anything migrated, or on a read-only copy).
  const paths = configured
    ? [configured.replace(/^~(?=$|\/)/, home)]
    : [join(home, '.galaxia', 'local-secret'), join(home, '.ton618', 'local-secret')];
  for (const path of paths) {
    try {
      const secret = readFileSync(path, 'utf-8').trim();
      // Secrets minted before TON-187 start with ton_ls_: still accepted.
      if (secret.startsWith('galaxia_ls_') || secret.startsWith('ton_ls_')) return secret;
    } catch {
      // try the next location
    }
  }
  return undefined;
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
  config: GalaxiaConfigFile,
  sentToken: boolean
): string => {
  if (sentToken) return '';
  const savedFor = config.token?.trim() ? config.apiUrl?.trim() || DEFAULT_API_URL : '';
  if (savedFor && !sameApiUrl(savedFor, apiUrl)) {
    return `Your saved login (~/.galaxia/config.json) is for ${savedFor}, not ${apiUrl}. Inside a galaxia turn use the turn's $GALAXIA_TOKEN; otherwise run \`galaxia login --server ${apiUrl}\`.`;
  }
  return `Not signed in to ${apiUrl}. Run \`galaxia login --server ${apiUrl}\`, or pass --token / $GALAXIA_TOKEN.`;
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
 * Create a runtime container with dependency injection for API client,
 * environment, clock, and output streams.
 */
export const createGalaxiaCommandRuntime = (
  cwd = process.cwd(),
  overrides: GalaxiaCommandRuntimeOverrides = {}
): GalaxiaCommandRuntime => {
  // TON-187: TON618_* env vars still work (copied to GALAXIA_* with one deprecation line).
  const normalized = normalizeLegacyEnv(overrides.env ?? process.env);
  const env = normalized.env;
  warnLegacyEnvOnce(normalized.legacy);
  const readConfig = overrides.readConfig ?? (() => readDefaultGalaxiaConfig(env));
  const writeConfig =
    overrides.writeConfig ?? ((config: GalaxiaConfigFile) => writeDefaultGalaxiaConfig(config, env));

  const resolveApiUrl =
    overrides.resolveApiUrl ??
    ((options?: GlobalCliOptions): string => {
      const raw =
        options?.apiUrl?.trim() ||
        env.GALAXIA_API_URL?.trim() ||
        readConfig().apiUrl?.trim() ||
        DEFAULT_API_URL;
      return raw.replace(/\/+$/, '');
    });

  const resolveToken = (options?: GlobalCliOptions): string | undefined => {
    const explicit = options?.token?.trim() || env.GALAXIA_TOKEN?.trim();
    if (explicit) return explicit;
    // `galaxia login` saved a token for one server (config.apiUrl). It is sent only to that server:
    // an agent turn pointed at another server ($GALAXIA_API_URL, e.g. the local one while the
    // config holds a cloud sign-in) would otherwise send a foreign token and get a 401 (TON-140).
    const apiUrl = resolveApiUrl(options);
    const config = readConfig();
    const saved = config.token?.trim();
    if (saved && sameApiUrl(config.apiUrl ?? DEFAULT_API_URL, apiUrl)) return saved;
    // On the server's own computer, the local owner secret (written by galaxia-server).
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
        env.GALAXIA_CAPTAIN_ID?.trim() ||
        env.GALAXIA_BOT_ID?.trim();
      return raw || undefined;
    });

  const createClient =
    overrides.createClient ??
    ((options?: GlobalCliOptions): GalaxiaApiClient => {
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
      const actingThreadId = env.GALAXIA_THREAD_ID?.trim();
      return new GalaxiaApiClient({
        baseUrl,
        fetch: fetchImpl,
        getAuthToken: token ? () => token : undefined,
        headers: actingThreadId ? { 'X-Galaxia-Acting-Thread': actingThreadId } : undefined,
      });
    });

  return {
    hasCredential: (options?: GlobalCliOptions) => Boolean(resolveToken(options)),
    cwd,
    env,
    stdout: overrides.stdout ?? ((chunk: string) => {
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
 * The thread this CLI runs inside, from `$GALAXIA_THREAD_ID` (set by galaxia for
 * every agent thread). Undefined when run from a plain terminal.
 */
export const resolveCurrentThreadId = (
  runtime: GalaxiaCommandRuntime
): string | undefined => runtime.env.GALAXIA_THREAD_ID?.trim() || undefined;

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Only TH-n is reserved. Bare numbers can be ID prefixes, and e.g. deploy-2 is a title.
export const isThreadCode = (input: string): boolean => /^th-\d+$/i.test(input.trim());

/** Resolve a thread argument once. Endpoints such as peek and related take the code directly. */
export const resolveThreadRef = async (
  client: GalaxiaApiClient,
  input: string,
  runtime: GalaxiaCommandRuntime,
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
        'Cannot resolve "me": not inside a galaxia thread ($GALAXIA_THREAD_ID is unset) and no captain is set (--captain <id> or $GALAXIA_CAPTAIN_ID).'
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
    throw new SilentError(`Thread "${trimmed}" not found. Run \`galaxia threads list\` to see threads.`);
  }
  return matches[0]!.id;
};

// Activity has always accepted exact, workspace-scoped codes, even on older servers. Unlike
// list search it includes side threads, has no page limit, and cannot match a lookalike title.
const resolveThreadCode = async (client: GalaxiaApiClient, ref: string, botOnly = false): Promise<string> => {
  const code = ref.toUpperCase();
  try {
    const act = await client.getThreadActivity(code);
    if (act.threadId && act.code?.toUpperCase() === code && (!botOnly || act.role === 'bot')) {
      return act.threadId;
    }
  } catch (error) {
    if (error instanceof GalaxiaApiError && error.status === 403 && error.code === 'insufficient_scope') {
      // A write-only (threads-scoped) API key cannot call GET /activity, but the server
      // accepts TH-n directly on thread write routes and captainId bodies and enforces scope/visibility there.
      return code;
    }
    if (!(error instanceof GalaxiaApiError) || error.status !== 404) throw error;
  }
  const noun = botOnly ? 'Bot' : 'Thread';
  throw new SilentError(`${noun} ${code} not found (404). Run \`galaxia ${botOnly ? 'bots' : 'threads'} list\` to see available IDs.`);
};

/** ID-only operations (including tell's self check) need the canonical ID, not a code. */
export const resolveThreadId = async (
  client: GalaxiaApiClient,
  input: string,
  runtime: GalaxiaCommandRuntime,
  options?: GlobalCliOptions
): Promise<string> => {
  const ref = await resolveThreadRef(client, input, runtime, options);
  return isThreadCode(ref) ? resolveThreadCode(client, ref) : ref;
};

const resolveCaptainFromList = async (
  client: GalaxiaApiClient,
  raw: string,
  tolerateListUnavailable = false
): Promise<string> => {
  let captains: Awaited<ReturnType<GalaxiaApiClient['listCaptains']>>;
  try {
    captains = await client.listCaptains();
  } catch (error) {
    if (
      tolerateListUnavailable &&
      error instanceof GalaxiaApiError &&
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
 * Resolve a captain reference (thread code, explicit ID, short prefix, name, or `me`/omitted -> `$GALAXIA_CAPTAIN_ID`).
 */
export const resolveCaptainRef = async (
  client: GalaxiaApiClient,
  input: string | undefined,
  runtime: GalaxiaCommandRuntime,
  options?: GlobalCliOptions
): Promise<string> => {
  const raw = input?.trim();
  if (!raw || raw === 'me') {
    const capId = runtime.resolveCaptainId(options);
    if (!capId) {
      throw new SilentError(
        'Bot ID is required (pass <botId>, --captain <id>, or set $GALAXIA_BOT_ID / $GALAXIA_CAPTAIN_ID).'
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
  client: GalaxiaApiClient,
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

/**
 * Resolve a project ID, short prefix, slug, or exact case-insensitive name.
 */
export const resolveProjectId = async (
  client: GalaxiaApiClient,
  input: string
): Promise<string> => {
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
  if (exact) return exact.id;

  const byName = projects.filter((p) => p.name.trim().toLowerCase() === lower);
  if (byName.length === 1) return byName[0]!.id;

  const prefix = projects.filter((p) => p.id.toLowerCase().startsWith(lower));
  if (prefix.length === 1) return prefix[0]!.id;
  if (prefix.length > 1) {
    throw new SilentError(
      `Ambiguous project prefix "${trimmed}": ${prefix.map((p) => `${p.id.slice(0, 8)} (${p.name})`).join(', ')}`
    );
  }

  return trimmed;
};
