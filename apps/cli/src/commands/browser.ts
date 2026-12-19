import { mkdirSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, isAbsolute, join, resolve } from 'node:path';
import type { GalaxiaApiClient } from '@galaxia/core/api';
import { GalaxiaApiError } from '@galaxia/core/api';
import type {
  BrowserClickResult,
  BrowserCommand,
  BrowserConsoleResult,
  BrowserEvalResult,
  BrowserNavResult,
  BrowserReadResult,
  BrowserScreenshotResult,
  BrowserScrollResult,
  BrowserSnapshotResult,
  BrowserTab,
  BrowserWaitResult,
} from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveCurrentThreadId,
  resolveThreadId,
  type GlobalCliOptions,
  type GalaxiaCommandRuntime,
} from '../runtime';
import { renderTable, truncate } from '../ui/format';

export type BrowserCommandOptions = GlobalCliOptions & {
  tab?: string;
  thread?: string;
  all?: boolean;
  out?: string;
  full?: boolean;
  selector?: string;
  text?: string;
  url?: string;
  ms?: number;
  maxChars?: number;
  level?: string;
  limit?: number;
  clear?: boolean;
  double?: boolean;
  wait?: boolean;
};

const USAGE =
  'galaxia browser <tabs|open|goto|back|forward|reload|snapshot|click|fill|type|press|scroll|read|eval|wait|console|screenshot|close> [...args] [--tab <id>] [--json]';

const SUBCOMMANDS = new Set([
  'tabs',
  'open',
  'goto',
  'back',
  'forward',
  'reload',
  'snapshot',
  'click',
  'fill',
  'type',
  'press',
  'scroll',
  'read',
  'eval',
  'wait',
  'console',
  'screenshot',
  'close',
]);

const ALIASES: Record<string, string> = {
  ls: 'tabs',
  list: 'tabs',
  new: 'open',
  navigate: 'goto',
  nav: 'goto',
  snap: 'snapshot',
  shot: 'screenshot',
  text: 'read',
  js: 'eval',
  rm: 'close',
};

/** cac turns numeric-looking positionals and flags into numbers; normalise to strings. */
const optStr = (value: unknown): string | undefined => {
  if (value === undefined || value === null || typeof value === 'boolean') {
    return undefined;
  }
  const raw = (Array.isArray(value) ? value[value.length - 1] : value) as unknown;
  const text = String(raw ?? '').trim();
  return text || undefined;
};

const optNum = (value: unknown): number | undefined => {
  const text = optStr(value);
  if (text === undefined) return undefined;
  const n = Number(text);
  return Number.isFinite(n) ? n : undefined;
};

/** Join the remaining positionals (so `galaxia browser type hello world` works unquoted). */
const restText = (args: string[]): string =>
  args.map((a) => String(a)).join(' ');

/**
 * Pick the tab a command acts on: `--tab <id>` (exact id or unambiguous prefix), else the
 * newest tab of the thread (`--thread`, then `$GALAXIA_THREAD_ID`), else the newest tab.
 */
export const resolveBrowserTab = async (
  client: GalaxiaApiClient,
  options: BrowserCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<BrowserTab> => {
  const tabs = await client.listBrowserTabs();
  const ref = optStr(options.tab);
  if (ref) {
    const exact = tabs.find((t) => t.tabId === ref);
    if (exact) return exact;
    const prefix = tabs.filter((t) => t.tabId.startsWith(ref));
    if (prefix.length === 1) return prefix[0]!;
    if (prefix.length > 1) {
      throw new SilentError(
        `Ambiguous tab "${ref}": ${prefix.map((t) => t.tabId).join(', ')}`
      );
    }
    throw new SilentError(
      `No browser tab "${ref}". Run \`galaxia browser tabs --all\` to list tabs.`
    );
  }

  const threadId = await scopeThreadId(client, options, runtime);
  const pool = threadId ? tabs.filter((t) => t.threadId === threadId) : tabs;
  const newest = newestTab(pool);
  if (!newest) {
    throw new SilentError(
      threadId
        ? 'This thread has no browser tab yet. Open one with `galaxia browser open <url>`.'
        : 'No browser tabs. Open one with `galaxia browser open <url>`.'
    );
  }
  return newest;
};

export const newestTab = (tabs: BrowserTab[]): BrowserTab | undefined =>
  [...tabs].sort((a, b) => (a.createdAt < b.createdAt ? -1 : a.createdAt > b.createdAt ? 1 : 0)).at(-1);

const scopeThreadId = async (
  client: GalaxiaApiClient,
  options: BrowserCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<string | undefined> => {
  const ref = optStr(options.thread);
  if (ref) return resolveThreadId(client, ref, runtime, options);
  return resolveCurrentThreadId(runtime);
};

/** `galaxia browser screenshot [path]`: default file under the OS temp dir. */
export const defaultScreenshotPath = (
  tabId: string,
  now: Date,
  env: Record<string, string | undefined>
): string => {
  const dir = env.GALAXIA_BROWSER_SCREENSHOT_DIR?.trim() || join(tmpdir(), 'galaxia-browser');
  const stamp = now.toISOString().replace(/[:.]/g, '-');
  return join(dir, `${tabId}-${stamp}.png`);
};

const resolveOutPath = (path: string, runtime: GalaxiaCommandRuntime): string => {
  const home = runtime.env.HOME?.trim();
  if (home && (path === '~' || path.startsWith('~/'))) {
    return join(home, path.slice(1));
  }
  return isAbsolute(path) ? path : resolve(runtime.cwd, path);
};

/** URLs in human output stay on one readable line (`data:` URLs can be kilobytes). */
const shortUrl = (url: string): string => truncate(url, 160);

const tabLine = (tab: { tabId: string; title?: string; url: string }): string =>
  `${tab.tabId}  ${tab.title?.trim() || '(untitled)'}  ${shortUrl(tab.url)}`;

const renderTabs = (tabs: BrowserTab[], showThread: boolean): string => {
  if (tabs.length === 0) return 'No browser tabs.';
  const headers = showThread
    ? ['TAB', 'THREAD', 'TITLE', 'URL']
    : ['TAB', 'TITLE', 'URL'];
  const rows = tabs.map((t) => {
    const title = truncate(t.title?.trim() || (t.loading ? 'Loading…' : '(untitled)'), 40);
    const url = truncate(t.url, 70);
    return showThread
      ? [t.tabId, t.threadId ? t.threadId.slice(0, 8) : '-', title, url]
      : [t.tabId, title, url];
  });
  return renderTable(headers, rows, false);
};

const exec = <T>(
  client: GalaxiaApiClient,
  tab: BrowserTab,
  command: BrowserCommand,
  args?: Record<string, unknown>,
  timeoutMs?: number
): Promise<T> =>
  client.execBrowserCommand<T>(tab.tabId, command, args, timeoutMs ? { timeoutMs } : undefined);

/** Expected browser failures print just the server's message (no generic API prefix). */
const EXPECTED_CODES = new Set([
  'browser_host_unavailable',
  'ref_not_found',
  'tab_not_found',
  'invalid_args',
  'eval_error',
  'wait_timeout',
  'navigation_failed',
]);

const browserHint = (error: unknown): never => {
  if (error instanceof GalaxiaApiError && error.code && EXPECTED_CODES.has(error.code)) {
    throw new SilentError(error.message, { cause: error });
  }
  throw error;
};

/** Run one `galaxia browser` subcommand. */
export const runBrowserCommand = async (
  args: string[],
  options: BrowserCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const rawSub = (args[0] ?? 'tabs').toLowerCase();
  const sub = ALIASES[rawSub] ?? rawSub;
  const rest = args.slice(1).map((a) => String(a));
  if (!SUBCOMMANDS.has(sub)) {
    throw new SilentError(`Unknown browser subcommand "${rawSub}". Usage: ${USAGE}`);
  }
  // For `wait`, --timeout is how long to wait; give the HTTP request room beyond it.
  const waitSeconds = sub === 'wait' ? optNum(options.timeout) : undefined;
  const client = runtime.createClient(
    waitSeconds !== undefined ? { ...options, timeout: waitSeconds + 15 } : options
  );
  const json = isJsonMode(options);

  try {
    return await runSub(sub, rest, options, runtime, client, json);
  } catch (error) {
    return browserHint(error);
  }
};

const runSub = async (
  sub: string,
  rest: string[],
  options: BrowserCommandOptions,
  runtime: GalaxiaCommandRuntime,
  client: GalaxiaApiClient,
  json: boolean
): Promise<number> => {
  switch (sub) {
    case 'tabs': {
      const all = options.all === true;
      const threadId = all ? undefined : await scopeThreadId(client, options, runtime);
      const tabs = await client.listBrowserTabs(threadId);
      if (json) {
        writeJson(runtime, tabs);
        return 0;
      }
      if (tabs.length === 0 && threadId) {
        writeLine(runtime, 'No browser tabs for this thread (use --all for every tab). Open one with `galaxia browser open <url>`.');
        return 0;
      }
      writeLine(runtime, renderTabs(tabs, !threadId));
      return 0;
    }

    case 'open': {
      const url = optStr(rest[0]) ?? optStr(options.url) ?? 'about:blank';
      const threadId = await scopeThreadId(client, options, runtime);
      const tab = (await client.openBrowserTab({ threadId, url })) as BrowserNavResult;
      if (json) {
        // Scripts read the exit code: a failed load is a failure in --json too (TON-25).
        writeJson(runtime, tab);
        return tab.loadError ? 1 : 0;
      }
      writeLine(runtime, `Opened tab ${tabLine(tab)}`);
      if (tab.loadError) writeLine(runtime, `Load error: ${tab.loadError}`);
      return tab.loadError ? 1 : 0;
    }

    case 'goto': {
      const url = optStr(rest[0]) ?? optStr(options.url);
      if (!url) throw new SilentError('Usage: galaxia browser goto <url> [--tab <id>]');
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserNavResult>(client, tab, 'goto', { url });
      if (json) {
        writeJson(runtime, res);
        return res.loadError ? 1 : 0;
      }
      writeLine(runtime, `${res.loadError ? 'Failed to load' : 'Loaded'} ${tabLine(res)}`);
      if (res.loadError) writeLine(runtime, `Load error: ${res.loadError}`);
      return res.loadError ? 1 : 0;
    }

    case 'back':
    case 'forward':
    case 'reload': {
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserNavResult>(client, tab, sub as BrowserCommand);
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, tabLine(res));
      return 0;
    }

    case 'snapshot': {
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserSnapshotResult>(client, tab, 'snapshot');
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      const header = `tab ${res.tabId} · ${res.title || '(untitled)'} · ${shortUrl(res.url)}`;
      const body = res.snapshot || '(empty page)';
      writeLine(
        runtime,
        `${header}\n${body}\n${res.refCount > 0 ? `\nRefs e1..e${res.refCount} are valid until the next snapshot or navigation.` : ''}`
      );
      return 0;
    }

    case 'click': {
      const ref = optStr(rest[0]);
      if (!ref) throw new SilentError('Usage: galaxia browser click <ref> [--tab <id>] (refs come from `galaxia browser snapshot`)');
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserClickResult>(client, tab, 'click', {
        ref,
        ...(options.double === true ? { double: true } : {}),
      });
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      const what = [res.role, res.name ? `"${res.name}"` : ''].filter(Boolean).join(' ');
      writeLine(
        runtime,
        `Clicked ${res.ref}${what ? ` (${what})` : ''}${res.navigated ? ` -> ${res.title || '(untitled)'} ${shortUrl(res.url)}` : ''}`
      );
      return 0;
    }

    case 'fill': {
      const ref = optStr(rest[0]);
      if (!ref || rest.length < 2) {
        throw new SilentError('Usage: galaxia browser fill <ref> <text> [--tab <id>]');
      }
      const text = restText(rest.slice(1));
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<Record<string, unknown>>(client, tab, 'fill', { ref, text });
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(
        runtime,
        typeof res.label === 'string' ? `Selected "${res.label}" in ${ref}` : `Filled ${ref} with ${text.length} characters`
      );
      return 0;
    }

    case 'type': {
      if (rest.length === 0) throw new SilentError('Usage: galaxia browser type <text> [--tab <id>]');
      const text = restText(rest);
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<Record<string, unknown>>(client, tab, 'type', { text });
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, `Typed ${text.length} characters into the focused element`);
      return 0;
    }

    case 'press': {
      const key = optStr(rest[0]);
      if (!key) throw new SilentError('Usage: galaxia browser press <key> [--tab <id>] (Enter, Tab, Escape, ArrowDown, Control+a, ...)');
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<{ key: string; navigated?: boolean; url: string; title: string }>(client, tab, 'press', { key });
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, `Pressed ${res.key}${res.navigated ? ` -> ${res.title || '(untitled)'} ${shortUrl(res.url)}` : ''}`);
      return 0;
    }

    case 'scroll': {
      const direction = (optStr(rest[0]) ?? 'down').toLowerCase();
      if (!['up', 'down', 'left', 'right'].includes(direction)) {
        throw new SilentError('Usage: galaxia browser scroll <up|down> [px] [--tab <id>]');
      }
      const amount = optNum(rest[1]);
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserScrollResult>(client, tab, 'scroll', {
        direction,
        ...(amount !== undefined ? { amount } : {}),
      });
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      const bottom = res.scrollY + res.viewportHeight >= res.scrollHeight - 2;
      writeLine(
        runtime,
        `Scrolled ${direction}: y=${res.scrollY} of ${res.scrollHeight} (viewport ${res.viewportHeight})${bottom ? ' · at bottom' : res.scrollY === 0 ? ' · at top' : ''}`
      );
      return 0;
    }

    case 'read': {
      const tab = await resolveBrowserTab(client, options, runtime);
      const maxChars = optNum(options.maxChars);
      const res = await exec<BrowserReadResult>(client, tab, 'read', maxChars ? { maxChars } : undefined);
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(
        runtime,
        `# ${res.title || '(untitled)'}\n${shortUrl(res.url)}\n\n${res.text || '(no text)'}${res.truncated ? `\n\n[truncated: ${res.length} characters total; pass --max-chars to read more]` : ''}`
      );
      return 0;
    }

    case 'eval': {
      if (rest.length === 0) throw new SilentError('Usage: galaxia browser eval <js> [--tab <id>]');
      const expression = restText(rest);
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserEvalResult>(client, tab, 'eval', { expression });
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      if (res.value === undefined) {
        writeLine(runtime, res.type);
      } else if (typeof res.value === 'string') {
        writeLine(runtime, res.value);
      } else {
        writeLine(runtime, JSON.stringify(res.value, null, 2));
      }
      return 0;
    }

    case 'wait': {
      const timeoutMs = optNum(options.timeout) !== undefined ? optNum(options.timeout)! * 1000 : undefined;
      const waitArgs: Record<string, unknown> = {};
      const selector = optStr(options.selector);
      const text = optStr(options.text);
      const url = optStr(options.url);
      const ms = optNum(options.ms) ?? optNum(rest[0]);
      if (selector) waitArgs.selector = selector;
      if (text) waitArgs.text = text;
      if (url) waitArgs.url = url;
      if (ms !== undefined && !selector && !text && !url) waitArgs.ms = ms;
      if (timeoutMs !== undefined) waitArgs.timeoutMs = timeoutMs;
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserWaitResult>(client, tab, 'wait', waitArgs);
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, `Matched ${res.matched} after ${res.elapsedMs} ms`);
      return 0;
    }

    case 'console': {
      const tab = await resolveBrowserTab(client, options, runtime);
      const consoleArgs: Record<string, unknown> = {};
      const limit = optNum(options.limit);
      const level = optStr(options.level);
      if (limit !== undefined) consoleArgs.limit = limit;
      if (level) consoleArgs.level = level;
      if (options.clear === true) consoleArgs.clear = true;
      const res = await exec<BrowserConsoleResult>(client, tab, 'console', consoleArgs);
      if (json) {
        writeJson(runtime, res);
        return 0;
      }
      if (res.entries.length === 0) {
        writeLine(runtime, 'No console messages.');
        return 0;
      }
      writeLine(
        runtime,
        res.entries
          .map((e) => `[${e.level}] ${truncate(e.text, 2000)}${e.source ? `  (${truncate(e.source, 120)}${e.line ? `:${e.line}` : ''})` : ''}`)
          .join('\n')
      );
      return 0;
    }

    case 'screenshot': {
      const tab = await resolveBrowserTab(client, options, runtime);
      const res = await exec<BrowserScreenshotResult>(client, tab, 'screenshot', options.full === true ? { fullPage: true } : undefined);
      const target = optStr(rest[0]) ?? optStr(options.out);
      const path = target
        ? resolveOutPath(target, runtime)
        : defaultScreenshotPath(res.tabId, runtime.now(), runtime.env);
      mkdirSync(dirname(path), { recursive: true });
      writeFileSync(path, Buffer.from(res.data, 'base64'));
      if (json) {
        const { data: _data, ...meta } = res;
        writeJson(runtime, { ...meta, path });
        return 0;
      }
      writeLine(runtime, path);
      return 0;
    }

    case 'close': {
      const target = optStr(rest[0]);
      const tab = await resolveBrowserTab(
        client,
        target ? { ...options, tab: target } : options,
        runtime
      );
      await client.closeBrowserTab(tab.tabId);
      if (json) {
        writeJson(runtime, { ok: true, tabId: tab.tabId });
        return 0;
      }
      writeLine(runtime, `Closed tab ${tab.tabId}`);
      return 0;
    }
  }
  throw new SilentError(`Unknown browser subcommand "${sub}". Usage: ${USAGE}`);
};

export const registerBrowserCommand = (cli: CAC, runtime: GalaxiaCommandRuntime) => {
  cli
    .command(
      'browser [...args]',
      'Drive the browser in the galaxia desktop app: open, snapshot, click, fill, read, screenshot'
    )
    .alias('br')
    .usage(USAGE)
    .option('--tab <id>', 'Tab ID (default: newest tab of $GALAXIA_THREAD_ID)')
    .option('--thread <id>', 'Thread whose tabs to use ("me" = $GALAXIA_THREAD_ID)')
    .option('--all', 'tabs: list every tab, not just this thread\'s')
    .option('--out <path>', 'screenshot: output file (same as the positional)')
    .option('--full', 'screenshot: capture the full page, not just the viewport')
    .option('--double', 'click: double-click')
    .option('--selector <css>', 'wait: until a CSS selector is visible')
    .option('--text <text>', 'wait: until the page text contains <text>')
    .option('--url <part>', 'wait: until the URL contains <part>')
    .option('--ms <n>', 'wait: just sleep <n> milliseconds')
    .option('--max-chars <n>', 'read: characters to return (default 20000)')
    .option('--level <level>', 'console: only error|warning|info|debug')
    .option('--limit <n>', 'console: last <n> messages (default 50)')
    .option('--clear', 'console: clear the buffer after reading')
    .action((args: string[] | undefined, options: BrowserCommandOptions) =>
      runBrowserCommand(args ?? [], options, runtime)
    );
};
