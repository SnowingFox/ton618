import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createTonCommandRuntime, isLocalApiUrl, readLocalSecret } from '../../src/runtime';

const SECRET = `ton_ls_${'a'.repeat(43)}`;
const dirs: string[] = [];
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

const secretFile = (content = SECRET): string => {
  const dir = mkdtempSync(join(tmpdir(), 'ton-ls-'));
  dirs.push(dir);
  const file = join(dir, 'local-secret');
  writeFileSync(file, `${content}\n`, { mode: 0o600 });
  return file;
};

/** Run whoami through a runtime and capture the Authorization header the client sent. */
const sentAuthorization = async (
  env: Record<string, string | undefined>,
  apiUrl?: string
): Promise<string | null> => {
  let seen: string | null = null;
  const original = globalThis.fetch;
  globalThis.fetch = (async (_input: RequestInfo | URL, init?: RequestInit) => {
    seen = new Headers(init?.headers).get('Authorization');
    return new Response('{"kind":"local_owner"}', { status: 200 });
  }) as typeof fetch;
  try {
    const runtime = createTonCommandRuntime('/repo', { env, readConfig: () => ({}) });
    await runtime.createClient({ apiUrl }).whoami();
  } finally {
    globalThis.fetch = original;
  }
  return seen;
};

describe('local owner secret', () => {
  test('reads TON618_LOCAL_SECRET_FILE and ignores malformed files', () => {
    expect(readLocalSecret({ TON618_LOCAL_SECRET_FILE: secretFile() })).toBe(SECRET);
    expect(readLocalSecret({ TON618_LOCAL_SECRET_FILE: secretFile('nope') })).toBeUndefined();
    expect(readLocalSecret({ TON618_LOCAL_SECRET_FILE: '/does/not/exist' })).toBeUndefined();
  });

  test('only loopback API URLs are local', () => {
    expect(isLocalApiUrl('http://127.0.0.1:8618')).toBe(true);
    expect(isLocalApiUrl('http://localhost:8662')).toBe(true);
    expect(isLocalApiUrl('http://[::1]:8618')).toBe(true);
    expect(isLocalApiUrl('http://host.docker.internal:8628')).toBe(false);
    expect(isLocalApiUrl('https://ton.example.com')).toBe(false);
  });

  test('sent as the bearer token without a configured token, only to this computer', async () => {
    const file = secretFile();
    expect(await sentAuthorization({ TON618_LOCAL_SECRET_FILE: file })).toBe(`Bearer ${SECRET}`);
    expect(
      await sentAuthorization({ TON618_LOCAL_SECRET_FILE: file }, 'http://127.0.0.1:8662')
    ).toBe(`Bearer ${SECRET}`);
    // A configured token wins; remote servers never see the secret.
    expect(
      await sentAuthorization({ TON618_LOCAL_SECRET_FILE: file, TON618_TOKEN: 'ton_tt_x' })
    ).toBe('Bearer ton_tt_x');
    expect(
      await sentAuthorization({ TON618_LOCAL_SECRET_FILE: file }, 'https://ton.example.com')
    ).toBeNull();
  });
});
