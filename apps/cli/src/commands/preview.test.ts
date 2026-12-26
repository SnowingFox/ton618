import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { Ton618ApiClient } from '@ton618/core';
import { createTonCommandRuntime } from '../runtime';
import { createTestRuntime } from '../../tests/unit/helpers';
import { resolveSafePreviewHtmlFile, runPreviewCommand } from './preview';

const tempDirs: string[] = [];
function makeTmp(prefix: string): string {
  const dir = mkdtempSync(path.join(tmpdir(), prefix));
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop();
    if (dir) rmSync(dir, { recursive: true, force: true });
  }
});

describe('ton preview', () => {
  test('expose --port posts JSON and prints preview URL', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path: reqPath, body }) => {
        if (method === 'POST' && reqPath === '/api/previews') {
          const payload = body as Record<string, unknown>;
          return {
            status: 201,
            body: {
              id: 'AbCdEfGhIjKlMnOpQrStUvWxYz012345',
              workspaceId: 'ws-1',
              threadId: 'th-1',
              kind: 'port',
              port: payload.port,
              title: payload.title ?? 'Port 8787',
              visibility: 'link',
              url: 'https://ton618.example/sandbox-preview/AbCdEfGhIjKlMnOpQrStUvWxYz012345',
              path: '/sandbox-preview/AbCdEfGhIjKlMnOpQrStUvWxYz012345',
              state: 'awake',
              isOwner: false,
              createdAt: '2026-12-20T00:00:00Z',
              updatedAt: '2026-12-20T00:00:00Z',
            },
          };
        }
        return { status: 404, body: { error: 'not found' } };
      },
      { env: { TON618_THREAD_ID: 'th-1', TON618_TOKEN: 'ton_tt_test' } }
    );

    const code = await runPreviewCommand(
      ['expose'],
      { port: 8787, title: 'Corner Court', json: true },
      runtime
    );
    expect(code).toBe(0);
    expect(requests[0]?.method).toBe('POST');
    expect(requests[0]?.path).toBe('/api/previews');
    expect(requests[0]?.body).toEqual({ kind: 'port', port: 8787, title: 'Corner Court' });
    const parsed = JSON.parse(output.stdout);
    expect(parsed.url).toBe(
      'https://ton618.example/sandbox-preview/AbCdEfGhIjKlMnOpQrStUvWxYz012345'
    );
  });

  test('expose --port says who can open it, and what became of a request for everybody (TON-511)', async () => {
    const note = "The thread's owner can open it to anyone with the link.";
    const { runtime, output, requests } = createTestRuntime(
      ({ body }) => {
        const asked = (body as Record<string, unknown>).visibility;
        return {
          status: 201,
          body: {
            id: 'AbCdEfGhIjKlMnOpQrStUvWxYz012345', workspaceId: 'ws-1', threadId: 'th-1', kind: 'port', port: 8787, title: 'Port 8787',
            visibility: 'workspace', url: '/sandbox-preview/AbCdEfGhIjKlMnOpQrStUvWxYz012345', path: '/sandbox-preview/AbCdEfGhIjKlMnOpQrStUvWxYz012345',
            state: 'awake', isOwner: false, createdAt: '2026-12-26T00:00:00Z', updatedAt: '2026-12-26T00:00:00Z', ...(asked === 'link' ? { note } : {}),
          },
        };
      },
      { env: { TON618_THREAD_ID: 'th-1', TON618_TOKEN: 'ton_tt_test' } }
    );
    expect(await runPreviewCommand(['expose'], { port: 8787 }, runtime)).toBe(0);
    expect(requests[0]?.body).toEqual({ kind: 'port', port: 8787 });
    expect(output.stdout).toContain('Opens: for people who can open this thread');
    expect(output.stdout).not.toContain(note);
    expect(await runPreviewCommand(['expose'], { port: 8787, visibility: 'link' }, runtime)).toBe(0);
    expect(output.stdout).toContain(note);
    expect(await runPreviewCommand(['expose'], { port: 8787, visibility: 'link', json: true }, runtime)).toBe(0);
    expect(output.stdout).toContain(`"note":`);
  });

  test('expose --port rejects reserved ports with generic message (L-1)', async () => {
    const { runtime } = createTestRuntime(() => ({ status: 500, body: {} }));
    for (const port of [22, 443, 5900, 6080, 18618, 49983]) {
      let msg = '';
      try {
        await runPreviewCommand(['expose'], { port }, runtime);
      } catch (err) {
        msg = err instanceof Error ? err.message : String(err);
      }
      expect(msg).toMatch(/reserved system port/i);
      expect(msg).not.toMatch(/envd|vnc|ssh|relay|websockify/i);
    }
  });

  test('resolveSafePreviewHtmlFile rejects symlink escape, filesystem roots, and non-HTML files (M-5)', () => {
    const work = makeTmp('ton-prev-work-');
    const outside = makeTmp('ton-prev-out-');
    writeFileSync(path.join(outside, 'secret.html'), '<h1>secret</h1>');
    writeFileSync(path.join(work, 'index.html'), '<h1>ok</h1>');
    writeFileSync(path.join(work, '.env'), 'SECRET=1');
    symlinkSync(path.join(outside, 'secret.html'), path.join(work, 'escape.html'));

    const runtime = createTonCommandRuntime(work, { env: {}, isTTY: false, readConfig: () => ({}) });

    const ok = resolveSafePreviewHtmlFile('./index.html', runtime);
    expect(ok.displayPath).toBe('index.html');
    expect(ok.sizeBytes).toBeGreaterThan(0);

    expect(() => resolveSafePreviewHtmlFile('./escape.html', runtime)).toThrow(/escapes/);
    expect(() => resolveSafePreviewHtmlFile('../outside.html', runtime)).toThrow();
    expect(() => resolveSafePreviewHtmlFile('./.env', runtime)).toThrow(/\.html/);

    // Filesystem root `/` or system dir `/etc` must NEVER be accepted as trusted workspace roots.
    const rootRuntime = createTonCommandRuntime('/', {
      env: { TON618_PROJECT_DIR: '/', TON618_DRIVE_DIR: '/etc' },
      isTTY: false,
      readConfig: () => ({}),
    });
    expect(() => resolveSafePreviewHtmlFile(path.join(outside, 'secret.html'), rootRuntime)).toThrow(
      /trusted workspace|escapes/i
    );
  });

  test('expose --file uploads multipart FormData', async () => {
    const work = makeTmp('ton-prev-upload-');
    writeFileSync(path.join(work, 'demo.html'), '<!doctype html><h1>Demo</h1>');
    let hitPath = '';
    let stdout = '';
    const customFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      hitPath = new URL(String(input)).pathname;
      expect(init?.method).toBe('POST');
      expect(init?.body).toBeInstanceOf(FormData);
      return new Response(
        JSON.stringify({
          id: 'HtmlPreviewToken1234567890abcdef',
          workspaceId: 'ws-1',
          threadId: 'th-1',
          kind: 'html',
          filePath: 'demo.html',
          title: 'Demo Page',
          visibility: 'link',
          url: '/sandbox-preview/HtmlPreviewToken1234567890abcdef',
          path: '/sandbox-preview/HtmlPreviewToken1234567890abcdef',
          state: 'awake',
          isOwner: false,
          createdAt: '2026-12-20T00:00:00Z',
          updatedAt: '2026-12-20T00:00:00Z',
        }),
        { status: 201, headers: { 'Content-Type': 'application/json' } }
      );
    }) as typeof fetch;

    const client = new Ton618ApiClient({ baseUrl: 'http://127.0.0.1:8618', fetch: customFetch });
    const runtime = createTonCommandRuntime(work, {
      env: { TON618_THREAD_ID: 'th-1', TON618_TOKEN: 'ton_tt_test' },
      isTTY: false,
      readConfig: () => ({}),
      createClient: () => client,
      stdout: (chunk) => {
        stdout += chunk;
      },
    });

    const code = await runPreviewCommand(
      ['expose'],
      { file: 'demo.html', title: 'Demo Page' },
      runtime
    );
    expect(code).toBe(0);
    expect(hitPath).toBe('/api/previews');
    expect(stdout).toContain('/sandbox-preview/HtmlPreviewToken1234567890abcdef');
  });

  test('ls and rm call thread list and DELETE endpoints', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path: reqPath }) => {
        if (method === 'GET' && reqPath === '/api/threads/th-1/previews') {
          return {
            status: 200,
            body: {
              previews: [
                {
                  id: 'AbCdEfGhIjKlMnOpQrStUvWxYz012345',
                  workspaceId: 'ws-1',
                  threadId: 'th-1',
                  kind: 'port',
                  port: 3000,
                  title: 'Dev Server',
                  visibility: 'link',
                  url: '/sandbox-preview/AbCdEfGhIjKlMnOpQrStUvWxYz012345',
                  path: '/sandbox-preview/AbCdEfGhIjKlMnOpQrStUvWxYz012345',
                  state: 'asleep',
                  isOwner: true,
                  createdAt: '2026-12-20T00:00:00Z',
                  updatedAt: '2026-12-20T00:00:00Z',
                },
              ],
            },
          };
        }
        if (method === 'DELETE' && reqPath === '/api/previews/AbCdEfGhIjKlMnOpQrStUvWxYz012345') {
          return {
            status: 200,
            body: {
              id: 'AbCdEfGhIjKlMnOpQrStUvWxYz012345',
              title: 'Dev Server',
              state: 'revoked',
            },
          };
        }
        return { status: 404, body: {} };
      },
      { env: { TON618_THREAD_ID: 'th-1' } }
    );

    expect(await runPreviewCommand(['ls'], {}, runtime)).toBe(0);
    expect(output.stdout).toContain('Dev Server');
    expect(await runPreviewCommand(['rm', 'AbCdEfGhIjKlMnOpQrStUvWxYz012345'], {}, runtime)).toBe(0);
    expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual([
      'GET /api/threads/th-1/previews',
      'DELETE /api/previews/AbCdEfGhIjKlMnOpQrStUvWxYz012345',
    ]);
  });
});
