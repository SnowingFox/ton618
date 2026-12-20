import { randomBytes, timingSafeEqual } from 'node:crypto';
import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from 'node:http';
import type { AddressInfo } from 'node:net';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  DEFAULT_REMOTE_API_URL,
  sameApiUrl,
  type GlobalCliOptions,
  type TonCommandRuntime,
  type TonConfigFile,
  type TonConfigUser,
} from '../runtime';
import { paint } from '../ui/cloud';

const DEFAULT_LOGIN_TIMEOUT_SEC = 300;
const EXCHANGE_TIMEOUT_MS = 15_000;
const LOGOUT_TIMEOUT_MS = 5_000;

export type LoginCommandOptions = GlobalCliOptions & {
  server?: string;
  open?: boolean;
};

export type LogoutCommandOptions = GlobalCliOptions & {
  server?: string;
};

interface CLIExchangeResponse {
  token?: unknown;
  expiresAt?: unknown;
  workspaceId?: unknown;
  user?: {
    id?: unknown;
    name?: unknown;
    email?: unknown;
    githubLogin?: unknown;
  };
}

function normalizeServerUrl(raw: string): string {
  const trimmed = raw.trim();
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    throw new SilentError(
      `Invalid server URL "${raw}". Expected an http:// or https:// URL.`
    );
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new SilentError(
      `Invalid server URL "${raw}". Expected an http:// or https:// URL.`
    );
  }
  if (!parsed.hostname) {
    throw new SilentError(`Invalid server URL "${raw}".`);
  }
  const cleanPath =
    parsed.pathname === '/' ? '' : parsed.pathname.replace(/\/+$/, '');
  return `${parsed.origin}${cleanPath}`;
}

/**
 * Resolve target server URL for `ton login`:
 * `--server` / `--api-url` > `TON618_API_URL` > `~/.ton618/config.json` > default cloud server.
 */
export const resolveLoginServerUrl = (
  options: LoginCommandOptions,
  runtime: TonCommandRuntime
): string => {
  const raw =
    options.server?.trim() ||
    options.apiUrl?.trim() ||
    runtime.env.TON618_API_URL?.trim() ||
    runtime.readConfig().apiUrl?.trim() ||
    DEFAULT_REMOTE_API_URL;
  return normalizeServerUrl(raw);
};

function constantTimeEqual(a: string, b: string): boolean {
  const bufA = Buffer.from(a, 'utf8');
  const bufB = Buffer.from(b, 'utf8');
  if (bufA.length !== bufB.length) {
    return false;
  }
  return timingSafeEqual(bufA, bufB);
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

function renderCallbackHtml(title: string, message: string, ok: boolean): string {
  const accent = ok ? '#10b981' : '#ef4444';
  return [
    '<!doctype html>',
    '<html lang="en"><head><meta charset="utf-8">',
    `<title>${escapeHtml(title)}</title>`,
    '<style>',
    'body{margin:0;min-height:100vh;display:grid;place-items:center;font-family:system-ui,-apple-system,sans-serif;background:#121214;color:#f4f4f5}',
    '.card{max-width:420px;padding:32px;border-radius:12px;border:1px solid rgba(255,255,255,.1);background:#18181b;text-align:center}',
    `.dot{width:10px;height:10px;border-radius:999px;background:${accent};display:inline-block;margin-right:8px;vertical-align:middle}`,
    'h1{margin:0 0 8px;font-size:18px;font-weight:600}',
    'p{margin:0;font-size:14px;color:#a1a1aa;line-height:1.5}',
    '</style></head>',
    '<body><div class="card">',
    `<h1><span class="dot"></span>${escapeHtml(title)}</h1>`,
    `<p>${escapeHtml(message)}</p>`,
    '</div></body></html>',
  ].join('');
}

function sendHtml(
  res: ServerResponse,
  statusCode: number,
  title: string,
  message: string,
  ok: boolean
): void {
  res.writeHead(statusCode, {
    'Content-Type': 'text/html; charset=utf-8',
    'Cache-Control': 'no-store',
    Connection: 'close',
  });
  res.end(renderCallbackHtml(title, message, ok));
}

function extractUser(raw: CLIExchangeResponse['user']): TonConfigUser | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const user: TonConfigUser = {};
  if (typeof raw.id === 'string' && raw.id.trim()) user.id = raw.id.trim();
  if (typeof raw.name === 'string' && raw.name.trim()) user.name = raw.name.trim();
  if (typeof raw.email === 'string' && raw.email.trim()) user.email = raw.email.trim();
  if (typeof raw.githubLogin === 'string' && raw.githubLogin.trim()) {
    user.githubLogin = raw.githubLogin.trim();
  }
  return Object.keys(user).length > 0 ? user : undefined;
}

async function parseResponseError(res: Response): Promise<string> {
  try {
    const text = await res.text();
    if (!text) return `HTTP ${res.status}`;
    try {
      const parsed = JSON.parse(text) as {
        message?: string;
        error?: string | { message?: string };
      };
      if (typeof parsed.message === 'string' && parsed.message.trim()) {
        return parsed.message.trim();
      }
      if (typeof parsed.error === 'string' && parsed.error.trim()) {
        return parsed.error.trim();
      }
      if (
        parsed.error &&
        typeof parsed.error === 'object' &&
        typeof parsed.error.message === 'string' &&
        parsed.error.message.trim()
      ) {
        return parsed.error.message.trim();
      }
    } catch {
      // Plain text error body
    }
    return text.slice(0, 200);
  } catch {
    return `HTTP ${res.status}`;
  }
}

export const runLoginCommand = async (
  options: LoginCommandOptions,
  runtime: TonCommandRuntime,
  fetchImpl: typeof globalThis.fetch = globalThis.fetch.bind(globalThis)
): Promise<number> => {
  const serverUrl = resolveLoginServerUrl(options, runtime);
  const json = isJsonMode(options);
  const colorize = shouldColorize(options, runtime);
  const state = randomBytes(24).toString('hex');
  const timeoutSec =
    typeof options.timeout === 'number' && options.timeout > 0
      ? options.timeout
      : DEFAULT_LOGIN_TIMEOUT_SEC;

  let settled = false;
  let resolveFlow!: (saved: TonConfigFile) => void;
  let rejectFlow!: (err: Error) => void;
  const flowPromise = new Promise<TonConfigFile>((resolve, reject) => {
    resolveFlow = resolve;
    rejectFlow = reject;
  });

  const handleRequest = async (req: IncomingMessage, res: ServerResponse) => {
    let parsedUrl: URL;
    try {
      parsedUrl = new URL(req.url ?? '/', 'http://127.0.0.1');
    } catch {
      sendHtml(res, 400, 'Invalid request', 'Malformed callback URL.', false);
      return;
    }

    if (req.method !== 'GET' || parsedUrl.pathname !== '/callback') {
      res.writeHead(404, {
        'Content-Type': 'text/plain; charset=utf-8',
        Connection: 'close',
      });
      res.end('Not found');
      return;
    }

    if (settled) {
      sendHtml(
        res,
        200,
        'Signed in — you can close this tab',
        'TON 618 CLI sign-in already completed.',
        true
      );
      return;
    }

    const code = parsedUrl.searchParams.get('code')?.trim() ?? '';
    const returnedState = parsedUrl.searchParams.get('state')?.trim() ?? '';
    if (!code || !returnedState || !constantTimeEqual(returnedState, state)) {
      sendHtml(
        res,
        400,
        'Sign-in failed',
        'Invalid or mismatched sign-in state. Please return to your terminal and try again.',
        false
      );
      return;
    }

    settled = true;

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), EXCHANGE_TIMEOUT_MS);
    try {
      const response = await fetchImpl(`${serverUrl}/api/auth/cli/exchange`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code, state }),
        signal: controller.signal,
      });

      if (!response.ok) {
        const msg = await parseResponseError(response);
        sendHtml(
          res,
          500,
          'Sign-in failed',
          `Could not complete CLI sign-in: ${msg}`,
          false
        );
        rejectFlow(new SilentError(`CLI sign-in exchange failed: ${msg}`));
        return;
      }

      const data = (await response.json()) as CLIExchangeResponse;
      const token = typeof data.token === 'string' ? data.token.trim() : '';
      if (!token) {
        sendHtml(
          res,
          500,
          'Sign-in failed',
          'Server did not return a CLI session token.',
          false
        );
        rejectFlow(new SilentError('Server did not return a CLI session token.'));
        return;
      }

      const workspaceId =
        typeof data.workspaceId === 'string' && data.workspaceId.trim()
          ? data.workspaceId.trim()
          : undefined;
      const user = extractUser(data.user);

      const saved: TonConfigFile = {
        apiUrl: serverUrl,
        token,
        ...(workspaceId ? { workspaceId } : {}),
        ...(user ? { user } : {}),
      };
      runtime.writeConfig(saved);

      sendHtml(
        res,
        200,
        'Signed in — you can close this tab',
        'Your TON 618 CLI is now authenticated. You can return to your terminal.',
        true
      );
      resolveFlow(saved);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      sendHtml(
        res,
        500,
        'Sign-in failed',
        `Could not exchange CLI sign-in code: ${msg}`,
        false
      );
      rejectFlow(new SilentError(`CLI sign-in exchange failed: ${msg}`));
    } finally {
      clearTimeout(timer);
    }
  };

  const server = createServer((req, res) => {
    void handleRequest(req, res);
  });

  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      server.off('error', reject);
      resolve();
    });
  });

  let timeoutHandle: ReturnType<typeof setTimeout> | undefined;

  try {
    const addr = server.address() as AddressInfo | null;
    if (!addr || typeof addr.port !== 'number') {
      throw new SilentError('Failed to bind local login callback server.');
    }

    const callbackUrl = `http://127.0.0.1:${addr.port}/callback`;
    const authUrl = `${serverUrl}/cli-auth?callback=${encodeURIComponent(callbackUrl)}&state=${encodeURIComponent(state)}`;

    const opened =
      options.open === false ? false : await runtime.openUrl(authUrl);

    if (json) {
      runtime.stderr(`Open this URL to sign in: ${authUrl}\n`);
    } else {
      writeLine(
        runtime,
        opened
          ? `Opened browser to sign in to ${serverUrl}.`
          : `Open this URL in your browser to sign in to ${serverUrl}:`
      );
      writeLine(runtime, `  ${colorize ? pc.cyan(authUrl) : authUrl}`);
      writeLine(runtime, 'Waiting for browser approval…');
    }

    timeoutHandle = setTimeout(() => {
      if (!settled) {
        settled = true;
        rejectFlow(
          new SilentError(
            `Timed out after ${timeoutSec}s waiting for browser sign-in.`
          )
        );
      }
    }, timeoutSec * 1000);

    const saved = await flowPromise;

    if (json) {
      writeJson(runtime, {
        ok: true,
        apiUrl: saved.apiUrl,
        ...(saved.workspaceId ? { workspaceId: saved.workspaceId } : {}),
        ...(saved.user ? { user: saved.user } : {}),
      });
    } else {
      const who =
        saved.user?.email ||
        (saved.user?.githubLogin ? `@${saved.user.githubLogin}` : undefined) ||
        saved.user?.name ||
        saved.user?.id;
      const suffix = who ? ` as ${who}` : '';
      writeLine(
        runtime,
        `${paint('Signed in', 'good', colorize)}${suffix} (${saved.apiUrl}).`
      );
    }

    return 0;
  } finally {
    if (timeoutHandle) {
      clearTimeout(timeoutHandle);
    }
    server.close();
    server.closeAllConnections?.();
  }
};

export const runLogoutCommand = async (
  options: LogoutCommandOptions,
  runtime: TonCommandRuntime,
  fetchImpl: typeof globalThis.fetch = globalThis.fetch.bind(globalThis)
): Promise<number> => {
  const json = isJsonMode(options);
  const colorize = shouldColorize(options, runtime);
  const config = runtime.readConfig();

  const explicitServerUrl =
    options.server?.trim() ||
    options.apiUrl?.trim() ||
    runtime.env.TON618_API_URL?.trim();
  const savedApiUrl = config.apiUrl?.trim();
  const rawServerUrl = explicitServerUrl || savedApiUrl;
  const serverUrl = rawServerUrl ? normalizeServerUrl(rawServerUrl) : undefined;

  const savedToken = config.token?.trim() || undefined;
  // Saved CLI tokens are scoped to config.apiUrl (TON-140 / TON-299): never send or clear
  // config.token when targeting a different server via --server, --api-url, or $TON618_API_URL.
  const savedMatchesServer = Boolean(
    savedToken && serverUrl && savedApiUrl && sameApiUrl(savedApiUrl, serverUrl)
  );
  const clearOrphanedSaved = Boolean(savedToken && !savedApiUrl && !explicitServerUrl);
  const explicitToken =
    options.token?.trim() || runtime.env.TON618_TOKEN?.trim() || undefined;
  const token = explicitToken || (savedMatchesServer ? savedToken : undefined);
  const shouldClearSaved =
    clearOrphanedSaved ||
    (savedMatchesServer && (!explicitToken || explicitToken === savedToken));
  const savedForOtherServer = Boolean(
    savedToken && serverUrl && (!savedApiUrl || !sameApiUrl(savedApiUrl, serverUrl))
  );

  // The token is revoked only when the server says so (TON-118: older servers answered 200 to a
  // bearer logout and left the session alive). `revoked: true` needs `{ "revoked": true }`.
  let revoked = false;
  let failure: string | undefined;
  if (serverUrl && token) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), LOGOUT_TIMEOUT_MS);
    try {
      const res = await fetchImpl(`${serverUrl}/api/auth/logout`, {
        method: 'POST',
        headers: {
          Authorization: `Bearer ${token}`,
          'Content-Type': 'application/json',
        },
        signal: controller.signal,
      });
      const body = (await res.json().catch(() => null)) as { revoked?: unknown } | null;
      revoked = res.ok && body?.revoked === true;
      if (!revoked) {
        failure = res.ok
          ? 'the server did not confirm it ended the session'
          : `the server answered ${res.status}`;
      }
    } catch (error) {
      failure =
        error instanceof Error && error.name === 'AbortError'
          ? 'the server did not answer in time'
          : 'the server could not be reached';
    } finally {
      clearTimeout(timer);
    }
  }

  // Only clear saved local credentials when logging out the server they belong to.
  if (shouldClearSaved) {
    const nextConfig: TonConfigFile = {};
    if (savedApiUrl) {
      nextConfig.apiUrl = savedApiUrl;
    }
    runtime.writeConfig(nextConfig);
  }

  const mismatchWarning =
    !token && savedForOtherServer
      ? `Not signed in to ${serverUrl}; saved CLI credentials${savedApiUrl ? ` belong to ${savedApiUrl} and` : ''} were left untouched.`
      : undefined;

  if (json) {
    const warning = failure
      ? `Session not revoked: ${failure}.`
      : mismatchWarning;
    writeJson(runtime, {
      ok: true,
      ...(serverUrl ? { apiUrl: serverUrl } : {}),
      revoked,
      cleared: shouldClearSaved,
      ...(warning ? { warning } : {}),
    });
  } else if (!token && !shouldClearSaved) {
    if (savedForOtherServer) {
      writeLine(
        runtime,
        `Not signed in to ${serverUrl}. Saved CLI credentials${savedApiUrl ? ` belong to ${savedApiUrl} and` : ''} were left untouched.`
      );
    } else {
      writeLine(runtime, 'Not signed in. Nothing to sign out of.');
    }
  } else if (revoked) {
    writeLine(
      runtime,
      `${paint('Signed out', 'good', colorize)}${serverUrl ? ` (${serverUrl})` : ''}. ${
        shouldClearSaved
          ? 'Session ended and saved CLI token cleared.'
          : 'Session ended.'
      }`
    );
  } else {
    writeLine(
      runtime,
      shouldClearSaved
        ? `${paint('Saved CLI token cleared', 'warn', colorize)}, but the session may still be active: ${failure ?? 'no server to sign out of'}.`
        : `${paint('Session may still be active', 'warn', colorize)}${serverUrl ? ` (${serverUrl})` : ''}: ${failure ?? 'no server to sign out of'}.`
    );
    if (serverUrl) {
      writeLine(
        runtime,
        `End it in Settings > Account > Sessions (${serverUrl}/settings/account).`
      );
    }
  }

  return 0;
};

export const registerLoginCommands = (
  cli: CAC,
  runtime: TonCommandRuntime
): void => {
  cli
    .command('login', 'Sign in to a Ton618 server via browser and save CLI credentials')
    .usage('ton login [--server <url>] [--no-open] [--timeout <sec>]')
    .option(
      '--server <url>',
      `Target Ton618 server URL (default: $TON618_API_URL, config, or ${DEFAULT_REMOTE_API_URL})`
    )
    .option('--no-open', 'Print the sign-in URL instead of opening a browser')
    .action((options: LoginCommandOptions) => runLoginCommand(options, runtime));

  cli
    .command('logout', 'Revoke the current CLI session and clear saved credentials')
    .usage('ton logout [--server <url>]')
    .option('--server <url>', 'Target Ton618 server URL to revoke the session on')
    .action((options: LogoutCommandOptions) =>
      runLogoutCommand(options, runtime)
    );
};
