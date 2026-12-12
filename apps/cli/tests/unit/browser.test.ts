import { afterEach, describe, expect, test } from 'bun:test';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { BrowserTab } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { defaultScreenshotPath, newestTab } from '../../src/commands/browser';
import { createTestRuntime } from './helpers';

const THREAD = '5e1f5e1f-0000-4000-8000-000000000001';
const OTHER = '7ee77ee7-0000-4000-8000-000000000002';

const TABS: BrowserTab[] = [
  { tabId: 'tolder01', threadId: THREAD, url: 'https://a.test/', title: 'A', loading: false, createdAt: '2026-12-10T00:00:01.000Z' },
  { tabId: 'tnewer02', threadId: THREAD, url: 'https://b.test/', title: 'B', loading: false, createdAt: '2026-12-10T00:00:05.000Z' },
  { tabId: 'tother03', threadId: OTHER, url: 'https://c.test/', title: 'C', loading: false, createdAt: '2026-12-10T00:00:09.000Z' },
];

const PNG_BASE64 =
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

type Exec = { tabId: string; command: string; args?: Record<string, unknown>; timeoutMs?: number };

const setup = (opts: { env?: Record<string, string>; status?: number; tabs?: BrowserTab[]; navError?: string } = {}) => {
  const execs: Exec[] = [];
  const t = createTestRuntime(
    (req) => {
      if (opts.status) {
        return {
          status: opts.status,
          body: {
            code: 'browser_host_unavailable',
            error: 'No ton618 desktop app is connected to this server. Open the ton618 desktop app.',
          },
        };
      }
      if (req.method === 'GET' && req.path === '/api/browser/tabs') {
        const tid = req.query.get('threadId');
        const tabs = opts.tabs ?? TABS;
        return { body: tid ? tabs.filter((x) => x.threadId === tid) : tabs };
      }
      if (req.method === 'POST' && req.path === '/api/browser/tabs') {
        const body = req.body as { threadId?: string; url?: string };
        return {
          status: 201,
          body: { tabId: 'tnew0004', threadId: body.threadId, url: 'https://example.com/', title: 'Example Domain', loading: false, createdAt: '2026-12-10T00:01:00.000Z', ...(opts.navError ? { loadError: opts.navError } : {}) },
        };
      }
      const m = /^\/api\/browser\/tabs\/([^/]+)\/exec$/.exec(req.path);
      if (req.method === 'POST' && m) {
        const body = req.body as { command: string; args?: Record<string, unknown>; timeoutMs?: number };
        execs.push({ tabId: m[1]!, command: body.command, args: body.args, timeoutMs: body.timeoutMs });
        switch (body.command) {
          case 'snapshot':
            return { body: { tabId: m[1], url: 'https://example.com/', title: 'Example Domain', snapshot: '- heading "Example Domain" [level=1]\n- link "Learn more" [ref=e1]', refCount: 1 } };
          case 'click':
            if (body.args?.ref === 'e9') {
              return { status: 422, body: { code: 'ref_not_found', error: 'unknown ref e9: the last snapshot has e1..e1' } };
            }
            return { body: { tabId: m[1], ref: 'e1', role: 'link', name: 'Learn more', url: 'https://www.iana.org/help/example-domains', title: 'Example Domains', navigated: true } };
          case 'read':
            return { body: { tabId: m[1], url: 'https://example.com/', title: 'Example Domain', text: 'Example Domain\n\nThis domain is for use in examples.', length: 49, truncated: false } };
          case 'screenshot':
            return { body: { tabId: m[1], url: 'https://example.com/', title: 'Example Domain', format: 'png', data: PNG_BASE64, width: 1, height: 1 } };
          case 'eval':
            return { body: { tabId: m[1], type: 'object', value: { a: 1 } } };
          case 'scroll':
            return { body: { tabId: m[1], scrollX: 0, scrollY: 640, scrollHeight: 2000, viewportHeight: 800 } };
          case 'goto':
            return { body: { tabId: m[1], url: 'https://example.com/', title: 'Example Domain', ...(opts.navError ? { loadError: opts.navError } : {}) } };
          case 'wait':
            return { body: { tabId: m[1], matched: 'text "Saved"', elapsedMs: 120 } };
          default:
            return { body: { tabId: m[1], url: 'https://example.com/', title: 'Example Domain', ok: true } };
        }
      }
      if (req.method === 'DELETE' && req.path.startsWith('/api/browser/tabs/')) {
        return { status: 204 };
      }
      return { status: 404, body: { error: `unexpected ${req.method} ${req.path}` } };
    },
    { env: opts.env ?? { TON618_THREAD_ID: THREAD } }
  );
  return { ...t, execs };
};

const run = (runtime: ReturnType<typeof setup>['runtime'], ...args: string[]) =>
  runCli(['node', 'ton', 'browser', ...args], '/repo', runtime);

const dirs: string[] = [];
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

describe('ton browser', () => {
  test('commands default to the newest tab of $TON618_THREAD_ID', async () => {
    const { runtime, output, execs } = setup();
    expect(await run(runtime, 'snapshot')).toBe(0);
    expect(execs[0]).toMatchObject({ tabId: 'tnewer02', command: 'snapshot' });
    expect(output.stdout).toContain('link "Learn more" [ref=e1]');
    expect(output.stdout).toContain('tab tnewer02 · Example Domain · https://example.com/');
  });

  test('--tab accepts an id prefix; outside a thread the newest tab overall wins', async () => {
    const a = setup();
    expect(await run(a.runtime, 'read', '--tab', 'tolder')).toBe(0);
    expect(a.execs[0]?.tabId).toBe('tolder01');
    expect(a.output.stdout).toContain('# Example Domain');

    const b = setup({ env: {} });
    expect(await run(b.runtime, 'read')).toBe(0);
    expect(b.execs[0]?.tabId).toBe('tother03');
  });

  test('open creates a tab for the calling thread', async () => {
    const { runtime, output, requests } = setup();
    expect(await run(runtime, 'open', 'https://example.com')).toBe(0);
    const post = requests.find((r) => r.method === 'POST' && r.path === '/api/browser/tabs');
    expect(post?.body).toEqual({ threadId: THREAD, url: 'https://example.com' });
    expect(output.stdout).toContain('Opened tab tnew0004  Example Domain  https://example.com/');
  });

  test('click, fill, type and press send the contract args', async () => {
    const { runtime, output, execs } = setup();
    expect(await run(runtime, 'click', 'e1')).toBe(0);
    expect(output.stdout).toContain('Clicked e1 (link "Learn more") -> Example Domains');
    expect(await run(runtime, 'fill', 'e3', 'ada@example.com')).toBe(0);
    expect(await run(runtime, 'type', 'hello', 'world')).toBe(0);
    expect(await run(runtime, 'press', 'Control+a')).toBe(0);
    expect(execs.map((e) => [e.command, e.args])).toEqual([
      ['click', { ref: 'e1' }],
      ['fill', { ref: 'e3', text: 'ada@example.com' }],
      ['type', { text: 'hello world' }],
      ['press', { key: 'Control+a' }],
    ]);
  });

  test('unknown refs print the server message without the API prefix', async () => {
    const { runtime, output } = setup();
    expect(await run(runtime, 'click', 'e9')).toBe(1);
    expect(output.stderr).toContain('unknown ref e9');
    expect(output.stderr).not.toContain('API error');
  });

  test('open and goto keep a non-zero exit code under --json when navigation fails', async () => {
    const a = setup({ navError: 'net::ERR_NAME_NOT_RESOLVED' });
    expect(await run(a.runtime, 'open', 'https://nope.test', '--json')).toBe(1);
    expect((JSON.parse(a.output.stdout) as { loadError?: string }).loadError).toBe('net::ERR_NAME_NOT_RESOLVED');

    const b = setup({ navError: 'net::ERR_NAME_NOT_RESOLVED' });
    expect(await run(b.runtime, 'goto', 'https://nope.test', '--json')).toBe(1);
    expect((JSON.parse(b.output.stdout) as { loadError?: string }).loadError).toBe('net::ERR_NAME_NOT_RESOLVED');
  });

  test('no desktop app connected -> clear message, exit 1', async () => {
    const { runtime, output } = setup({ status: 503 });
    expect(await run(runtime, 'tabs')).toBe(1);
    expect(output.stderr).toContain('Open the ton618 desktop app');
  });

  test('screenshot writes the PNG to the given path and prints it', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-browser-test-'));
    dirs.push(dir);
    const path = join(dir, 'nested', 'shot.png');
    const { runtime, output } = setup();
    expect(await run(runtime, 'screenshot', path)).toBe(0);
    expect(output.stdout.trim()).toBe(path);
    expect(readFileSync(path).subarray(1, 4).toString()).toBe('PNG');

    const j = setup();
    const path2 = join(dir, 'j.png');
    expect(await run(j.runtime, 'screenshot', path2, '--json')).toBe(0);
    const parsed = JSON.parse(j.output.stdout) as Record<string, unknown>;
    expect(parsed.path).toBe(path2);
    expect(parsed.data).toBeUndefined();
    expect(existsSync(path2)).toBe(true);
  });

  test('screenshot without a path goes under the temp dir', () => {
    const p = defaultScreenshotPath('tabc', new Date('2026-12-10T01:02:03.004Z'), {});
    expect(p).toBe(join(tmpdir(), 'ton618-browser', 'tabc-2026-12-10T01-02-03-004Z.png'));
    expect(defaultScreenshotPath('t', new Date(0), { TON618_BROWSER_SCREENSHOT_DIR: '/x' })).toStartWith('/x/');
  });

  test('tabs lists this thread by default and everything with --all', async () => {
    const a = setup();
    expect(await run(a.runtime, 'tabs')).toBe(0);
    expect(a.output.stdout).toContain('tolder01');
    expect(a.output.stdout).not.toContain('tother03');

    const b = setup();
    expect(await run(b.runtime, 'tabs', '--all')).toBe(0);
    expect(b.output.stdout).toContain('tother03');
    expect(b.output.stdout).toContain('THREAD');

    const c = setup();
    expect(await run(c.runtime, 'tabs', '--json')).toBe(0);
    expect((JSON.parse(c.output.stdout) as BrowserTab[]).map((t) => t.tabId)).toEqual(['tolder01', 'tnewer02']);
  });

  test('close [tabId], scroll, eval and wait', async () => {
    const { runtime, output, requests, execs } = setup();
    expect(await run(runtime, 'close', 'tolder01')).toBe(0);
    expect(requests.some((r) => r.method === 'DELETE' && r.path === '/api/browser/tabs/tolder01')).toBe(true);
    expect(output.stdout).toContain('Closed tab tolder01');

    expect(await run(runtime, 'scroll', 'down', '640')).toBe(0);
    expect(await run(runtime, 'eval', 'document.title')).toBe(0);
    expect(await run(runtime, 'wait', '--text', 'Saved', '--timeout', '60')).toBe(0);
    expect(execs.map((e) => [e.command, e.args])).toEqual([
      ['scroll', { direction: 'down', amount: 640 }],
      ['eval', { expression: 'document.title' }],
      ['wait', { text: 'Saved', timeoutMs: 60000 }],
    ]);
    expect(output.stdout).toContain('"a": 1');
    expect(output.stdout).toContain('Matched text "Saved" after 120 ms');
  });

  test('thread without tabs explains how to open one', async () => {
    const { runtime, output } = setup({ tabs: [] });
    expect(await run(runtime, 'snapshot')).toBe(1);
    expect(output.stderr).toContain('ton browser open <url>');
  });

  test('usage errors', async () => {
    const { runtime, output } = setup();
    expect(await run(runtime, 'click')).toBe(1);
    expect(output.stderr).toContain('Usage: ton browser click <ref>');
    expect(await run(runtime, 'nope')).toBe(1);
    expect(output.stderr).toContain('Unknown browser subcommand "nope"');
  });

  test('newestTab picks the latest createdAt', () => {
    expect(newestTab(TABS)?.tabId).toBe('tother03');
    expect(newestTab([])).toBeUndefined();
  });

  test('help browser lists the contract commands', async () => {
    const { runtime, output } = setup();
    expect(await runCli(['node', 'ton', 'help', 'browser'], '/repo', runtime)).toBe(0);
    for (const cmd of ['browser open <url>', 'browser snapshot', 'browser click <ref>', 'browser fill <ref> <text>', 'browser screenshot [path]', 'browser close [tabId]']) {
      expect(output.stdout).toContain(cmd);
    }
  });
});
