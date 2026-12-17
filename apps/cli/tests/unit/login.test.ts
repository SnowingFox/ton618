import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  resolveLoginServerUrl,
  runLoginCommand,
  runLogoutCommand,
} from '../../src/commands/login';
import {
  createGalaxiaCommandRuntime,
  DEFAULT_REMOTE_API_URL,
  readDefaultGalaxiaConfig,
  galaxiaConfigFilePath,
} from '../../src/runtime';

const dirs: string[] = [];

afterEach(() => {
  for (const dir of dirs.splice(0)) {
    rmSync(dir, { recursive: true, force: true });
  }
});

function makeTempHome(): string {
  const dir = mkdtempSync(join(tmpdir(), 'ton-login-test-'));
  dirs.push(dir);
  return dir;
}

describe('galaxia login & logout', () => {
  test('resolveLoginServerUrl honors flag > env > config > default', () => {
    const home = makeTempHome();
    const rt = createGalaxiaCommandRuntime('/repo', {
      env: { HOME: home },
      readConfig: () => ({ apiUrl: 'https://from-config.example.com/' }),
    });
    expect(resolveLoginServerUrl({ server: 'https://flag.example.com/' }, rt)).toBe(
      'https://flag.example.com'
    );
    expect(resolveLoginServerUrl({}, rt)).toBe('https://from-config.example.com');

    const rtEnv = createGalaxiaCommandRuntime('/repo', {
      env: { HOME: home, GALAXIA_API_URL: 'https://env.example.com/' },
      readConfig: () => ({ apiUrl: 'https://from-config.example.com/' }),
    });
    expect(resolveLoginServerUrl({}, rtEnv)).toBe('https://env.example.com');

    const rtDefault = createGalaxiaCommandRuntime('/repo', {
      env: { HOME: home },
      readConfig: () => ({}),
    });
    expect(resolveLoginServerUrl({}, rtDefault)).toBe(DEFAULT_REMOTE_API_URL);
  });

  test('login completes loopback callback, exchanges code, saves 0600 config, and logout revokes & clears token', async () => {
    const home = makeTempHome();
    let stdout = '';
    const exchangeCalls: Array<{ url: string; body: unknown }> = [];
    const logoutCalls: Array<{ url: string; auth: string | null }> = [];

    const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === 'https://remote.example.com/api/auth/cli/exchange') {
        exchangeCalls.push({
          url,
          body: init?.body ? JSON.parse(String(init.body)) : undefined,
        });
        return new Response(
          JSON.stringify({
            token: 'galaxia_ss_cli_token_123',
            workspaceId: 'ws-team-1',
            user: { id: 'u-1', name: 'Alice', email: 'alice@example.com' },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } }
        );
      }
      if (url === 'https://remote.example.com/api/auth/logout') {
        logoutCalls.push({
          url,
          auth: new Headers(init?.headers).get('Authorization'),
        });
        return new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 });
      }
      return new Response('unexpected', { status: 404 });
    }) as typeof globalThis.fetch;

    let callbackBody = '';
    const runtime = createGalaxiaCommandRuntime('/repo', {
      env: { HOME: home },
      stdout: (chunk) => {
        stdout += chunk;
      },
      stderr: () => {},
      isTTY: false,
      openUrl: async (authUrl) => {
        const parsed = new URL(authUrl);
        expect(parsed.origin).toBe('https://remote.example.com');
        expect(parsed.pathname).toBe('/cli-auth');
        const cb = parsed.searchParams.get('callback');
        const state = parsed.searchParams.get('state');
        expect(cb).toBeTruthy();
        expect(state).toBeTruthy();

        // First hit with wrong state should be rejected with 400 and leave server listening.
        const badRes = await globalThis.fetch(
          `${cb}?code=cli-code-1&state=wrong-state`
        );
        expect(badRes.status).toBe(400);

        // Next hit with matching state completes exchange.
        const goodRes = await globalThis.fetch(
          `${cb}?code=cli-code-1&state=${encodeURIComponent(state!)}`
        );
        expect(goodRes.status).toBe(200);
        callbackBody = await goodRes.text();
        return true;
      },
    });

    const loginCode = await runLoginCommand(
      { server: 'https://remote.example.com' },
      runtime,
      fakeFetch
    );
    expect(loginCode).toBe(0);
    expect(callbackBody).toContain('Signed in — you can close this tab');
    expect(stdout).toContain('Signed in as alice@example.com');
    expect(exchangeCalls).toHaveLength(1);

    const cfgPath = galaxiaConfigFilePath({ HOME: home });
    if (process.platform !== 'win32') {
      expect(statSync(cfgPath).mode & 0o777).toBe(0o600);
    }
    const saved = readDefaultGalaxiaConfig({ HOME: home });
    expect(saved).toEqual({
      apiUrl: 'https://remote.example.com',
      token: 'galaxia_ss_cli_token_123',
      workspaceId: 'ws-team-1',
      user: { id: 'u-1', name: 'Alice', email: 'alice@example.com' },
    });

    const logoutCode = await runLogoutCommand({}, runtime, fakeFetch);
    expect(logoutCode).toBe(0);
    expect(logoutCalls).toEqual([
      {
        url: 'https://remote.example.com/api/auth/logout',
        auth: 'Bearer galaxia_ss_cli_token_123',
      },
    ]);

    const afterLogout = JSON.parse(readFileSync(cfgPath, 'utf-8')) as Record<
      string,
      unknown
    >;
    expect(afterLogout.token).toBeUndefined();
    expect(afterLogout.apiUrl).toBe('https://remote.example.com');
  });

  test('logout reports revoked only when the server confirms it (TON-118)', async () => {
    const cases: Array<{
      name: string;
      respond: () => Response | Promise<Response>;
      revoked: boolean;
      text: RegExp;
    }> = [
      {
        name: 'confirmed',
        respond: () => new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 }),
        revoked: true,
        text: /Signed out.*Session ended/,
      },
      {
        // Servers before TON-118 answered 200 to a bearer logout and kept the session alive.
        name: 'old server',
        respond: () => new Response(JSON.stringify({ ok: true }), { status: 200 }),
        revoked: false,
        text: /may still be active: the server did not confirm/,
      },
      {
        name: 'server error',
        respond: () => new Response('{}', { status: 503 }),
        revoked: false,
        text: /may still be active: the server answered 503/,
      },
      {
        name: 'offline',
        respond: () => Promise.reject(new TypeError('fetch failed')),
        revoked: false,
        text: /may still be active: the server could not be reached/,
      },
    ];
    for (const c of cases) {
      for (const json of [false, true]) {
        const home = makeTempHome();
        let stdout = '';
        let saved: Record<string, unknown> = {
          apiUrl: 'https://remote.example.com',
          token: 'galaxia_ss_tok',
        };
        const runtime = createGalaxiaCommandRuntime('/repo', {
          env: { HOME: home },
          stdout: (chunk) => {
            stdout += chunk;
          },
          stderr: () => {},
          isTTY: false,
          readConfig: () => saved,
          writeConfig: (next) => {
            saved = next as Record<string, unknown>;
          },
        });
        const fakeFetch = (async () => c.respond()) as unknown as typeof globalThis.fetch;
        const code = await runLogoutCommand(json ? { json: true } : {}, runtime, fakeFetch);
        expect(code).toBe(0);
        // The saved token is cleared whatever the server said.
        expect(saved.token).toBeUndefined();
        expect(saved.apiUrl).toBe('https://remote.example.com');
        if (json) {
          const out = JSON.parse(stdout) as { revoked: boolean; warning?: string };
          expect(out.revoked).toBe(c.revoked);
          expect(Boolean(out.warning)).toBe(!c.revoked);
        } else {
          expect(stdout).toMatch(c.text);
          if (!c.revoked) expect(stdout).toContain('Settings > Account > Sessions');
        }
      }
    }
  });
});
