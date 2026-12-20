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
  createTonCommandRuntime,
  DEFAULT_REMOTE_API_URL,
  readDefaultTonConfig,
  tonConfigFilePath,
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

describe('ton login & logout', () => {
  test('resolveLoginServerUrl honors flag > env > config > default', () => {
    const home = makeTempHome();
    const rt = createTonCommandRuntime('/repo', {
      env: { HOME: home },
      readConfig: () => ({ apiUrl: 'https://from-config.example.com/' }),
    });
    expect(resolveLoginServerUrl({ server: 'https://flag.example.com/' }, rt)).toBe(
      'https://flag.example.com'
    );
    expect(resolveLoginServerUrl({}, rt)).toBe('https://from-config.example.com');

    const rtEnv = createTonCommandRuntime('/repo', {
      env: { HOME: home, TON618_API_URL: 'https://env.example.com/' },
      readConfig: () => ({ apiUrl: 'https://from-config.example.com/' }),
    });
    expect(resolveLoginServerUrl({}, rtEnv)).toBe('https://env.example.com');

    const rtDefault = createTonCommandRuntime('/repo', {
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
            token: 'ton_ss_cli_token_123',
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
    const runtime = createTonCommandRuntime('/repo', {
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

    const cfgPath = tonConfigFilePath({ HOME: home });
    if (process.platform !== 'win32') {
      expect(statSync(cfgPath).mode & 0o777).toBe(0o600);
    }
    const saved = readDefaultTonConfig({ HOME: home });
    expect(saved).toEqual({
      apiUrl: 'https://remote.example.com',
      token: 'ton_ss_cli_token_123',
      workspaceId: 'ws-team-1',
      user: { id: 'u-1', name: 'Alice', email: 'alice@example.com' },
    });

    const logoutCode = await runLogoutCommand({}, runtime, fakeFetch);
    expect(logoutCode).toBe(0);
    expect(logoutCalls).toEqual([
      {
        url: 'https://remote.example.com/api/auth/logout',
        auth: 'Bearer ton_ss_cli_token_123',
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
          token: 'ton_ss_tok',
        };
        const runtime = createTonCommandRuntime('/repo', {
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

  test('logout never sends or clears saved token for a different --server / --api-url / $TON618_API_URL (TON-299)', async () => {
    const scenarios: Array<{
      name: string;
      options: { server?: string; apiUrl?: string; json?: boolean };
      env?: Record<string, string>;
    }> = [
      { name: '--server flag', options: { server: 'https://other.example' } },
      { name: '--server flag (json)', options: { server: 'https://other.example', json: true } },
      { name: '--api-url flag', options: { apiUrl: 'https://other.example' } },
      { name: 'TON618_API_URL env', options: {}, env: { TON618_API_URL: 'https://other.example' } },
    ];

    for (const sc of scenarios) {
      const home = makeTempHome();
      let stdout = '';
      let writeCalls = 0;
      const saved = {
        apiUrl: 'https://prod.example.com',
        token: 'ton_ss_prod_secret',
        workspaceId: 'ws-prod',
        user: { id: 'u-1', email: 'alice@example.com' },
      };
      const fetchCalls: Array<{ url: string; auth: string | null }> = [];
      const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
        fetchCalls.push({
          url: String(input),
          auth: new Headers(init?.headers).get('Authorization'),
        });
        return new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 });
      }) as typeof globalThis.fetch;

      const runtime = createTonCommandRuntime('/repo', {
        env: { HOME: home, ...(sc.env ?? {}) },
        stdout: (chunk) => {
          stdout += chunk;
        },
        stderr: () => {},
        isTTY: false,
        readConfig: () => saved,
        writeConfig: () => {
          writeCalls++;
        },
      });

      const code = await runLogoutCommand(sc.options, runtime, fakeFetch);
      expect(code).toBe(0);
      expect(fetchCalls).toHaveLength(0);
      expect(writeCalls).toBe(0);
      if (sc.options.json) {
        const out = JSON.parse(stdout) as { ok: boolean; apiUrl: string; revoked: boolean; cleared: boolean; warning?: string };
        expect(out.ok).toBe(true);
        expect(out.apiUrl).toBe('https://other.example');
        expect(out.revoked).toBe(false);
        expect(out.cleared).toBe(false);
        expect(out.warning).toContain('https://prod.example.com');
      } else {
        expect(stdout).toContain('Not signed in to https://other.example');
        expect(stdout).toContain('https://prod.example.com');
      }
    }
  });

  test('logout with explicit --token on another --server revokes only that token and preserves saved config (TON-299)', async () => {
    const home = makeTempHome();
    let stdout = '';
    let writeCalls = 0;
    const saved = {
      apiUrl: 'https://prod.example.com',
      token: 'ton_ss_prod_secret',
    };
    const fetchCalls: Array<{ url: string; auth: string | null }> = [];
    const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      fetchCalls.push({
        url: String(input),
        auth: new Headers(init?.headers).get('Authorization'),
      });
      return new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 });
    }) as typeof globalThis.fetch;

    const runtime = createTonCommandRuntime('/repo', {
      env: { HOME: home },
      stdout: (chunk) => {
        stdout += chunk;
      },
      stderr: () => {},
      isTTY: false,
      readConfig: () => saved,
      writeConfig: () => {
        writeCalls++;
      },
    });

    const code = await runLogoutCommand(
      { server: 'https://other.example', token: 'ton_ss_other_tok' },
      runtime,
      fakeFetch
    );
    expect(code).toBe(0);
    expect(fetchCalls).toEqual([
      { url: 'https://other.example/api/auth/logout', auth: 'Bearer ton_ss_other_tok' },
    ]);
    expect(writeCalls).toBe(0);
    expect(stdout).toContain('Signed out (https://other.example). Session ended.');
    expect(stdout).not.toContain('saved CLI token cleared');
  });

  test('logout revokes and clears saved token when --server matches config.apiUrl modulo case, default port, and trailing slash (TON-299)', async () => {
    const home = makeTempHome();
    let stdout = '';
    let saved: Record<string, unknown> = {
      apiUrl: 'https://prod.example.com',
      token: 'ton_ss_prod_secret',
    };
    const fetchCalls: Array<{ url: string; auth: string | null }> = [];
    const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      fetchCalls.push({
        url: String(input),
        auth: new Headers(init?.headers).get('Authorization'),
      });
      return new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 });
    }) as typeof globalThis.fetch;

    const runtime = createTonCommandRuntime('/repo', {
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

    const code = await runLogoutCommand(
      { server: 'https://PROD.EXAMPLE.COM:443/' },
      runtime,
      fakeFetch
    );
    expect(code).toBe(0);
    expect(fetchCalls).toEqual([
      { url: 'https://prod.example.com/api/auth/logout', auth: 'Bearer ton_ss_prod_secret' },
    ]);
    expect(saved).toEqual({ apiUrl: 'https://prod.example.com' });
    expect(stdout).toContain('saved CLI token cleared');
  });

  test('logout with a different explicit $TON618_TOKEN on the same server does not wipe saved config.token', async () => {
    const home = makeTempHome();
    let writeCalls = 0;
    const saved = {
      apiUrl: 'https://prod.example.com',
      token: 'ton_ss_personal_saved',
    };
    const fetchCalls: Array<{ url: string; auth: string | null }> = [];
    const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      fetchCalls.push({
        url: String(input),
        auth: new Headers(init?.headers).get('Authorization'),
      });
      return new Response(JSON.stringify({ ok: true, revoked: true }), { status: 200 });
    }) as typeof globalThis.fetch;

    const runtime = createTonCommandRuntime('/repo', {
      env: {
        HOME: home,
        TON618_API_URL: 'https://prod.example.com',
        TON618_TOKEN: 'ton_tt_turn_token',
      },
      stdout: () => {},
      stderr: () => {},
      isTTY: false,
      readConfig: () => saved,
      writeConfig: () => {
        writeCalls++;
      },
    });

    const code = await runLogoutCommand({}, runtime, fakeFetch);
    expect(code).toBe(0);
    expect(fetchCalls).toEqual([
      { url: 'https://prod.example.com/api/auth/logout', auth: 'Bearer ton_tt_turn_token' },
    ]);
    expect(writeCalls).toBe(0);
  });
});
