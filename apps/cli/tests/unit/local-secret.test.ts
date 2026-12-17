import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  createGalaxiaCommandRuntime,
  isLocalApiUrl,
  missingCredentialHint,
  readLocalSecret,
  sameApiUrl,
  type GalaxiaConfigFile,
} from '../../src/runtime';

const SECRET = `galaxia_ls_${'a'.repeat(43)}`;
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
  apiUrl?: string,
  config: GalaxiaConfigFile = {}
): Promise<string | null> => {
  let seen: string | null = null;
  const original = globalThis.fetch;
  globalThis.fetch = (async (_input: RequestInfo | URL, init?: RequestInit) => {
    seen = new Headers(init?.headers).get('Authorization');
    return new Response('{"kind":"local_owner"}', { status: 200 });
  }) as typeof fetch;
  try {
    const runtime = createGalaxiaCommandRuntime('/repo', { env, readConfig: () => config });
    await runtime.createClient({ apiUrl }).whoami();
  } finally {
    globalThis.fetch = original;
  }
  return seen;
};

describe('local owner secret', () => {
  test('reads GALAXIA_LOCAL_SECRET_FILE and ignores malformed files', () => {
    expect(readLocalSecret({ GALAXIA_LOCAL_SECRET_FILE: secretFile() })).toBe(SECRET);
    expect(readLocalSecret({ GALAXIA_LOCAL_SECRET_FILE: secretFile('nope') })).toBeUndefined();
    expect(readLocalSecret({ GALAXIA_LOCAL_SECRET_FILE: '/does/not/exist' })).toBeUndefined();
  });

  test('only loopback API URLs are local', () => {
    expect(isLocalApiUrl('http://127.0.0.1:8618')).toBe(true);
    expect(isLocalApiUrl('http://localhost:8662')).toBe(true);
    expect(isLocalApiUrl('http://[::1]:8618')).toBe(true);
    expect(isLocalApiUrl('http://host.docker.internal:8628')).toBe(false);
    expect(isLocalApiUrl('https://galaxia.example.com')).toBe(false);
  });

  test('sent as the bearer token without a configured token, only to this computer', async () => {
    const file = secretFile();
    expect(await sentAuthorization({ GALAXIA_LOCAL_SECRET_FILE: file })).toBe(`Bearer ${SECRET}`);
    expect(
      await sentAuthorization({ GALAXIA_LOCAL_SECRET_FILE: file }, 'http://127.0.0.1:8662')
    ).toBe(`Bearer ${SECRET}`);
    // A configured token wins; remote servers never see the secret.
    expect(
      await sentAuthorization({ GALAXIA_LOCAL_SECRET_FILE: file, GALAXIA_TOKEN: 'ton_tt_x' })
    ).toBe('Bearer ton_tt_x');
    expect(
      await sentAuthorization({ GALAXIA_LOCAL_SECRET_FILE: file }, 'https://galaxia.example.com')
    ).toBeNull();
  });
});

// TON-140: `galaxia login` against a cloud server rewrote ~/.galaxia/config.json, and every agent turn
// on the local server then sent that cloud session to 127.0.0.1 and got 401. A saved token goes
// only to the server it was saved for.
describe('saved login is scoped to its server', () => {
  const PROD = 'https://ton618.ai-skills.sh';
  const cloudLogin: GalaxiaConfigFile = { apiUrl: PROD, token: 'galaxia_ss_cloud' };

  test('a cloud login is never sent to the local server; the local secret is', async () => {
    const file = secretFile();
    const env = { GALAXIA_LOCAL_SECRET_FILE: file, GALAXIA_API_URL: 'http://127.0.0.1:8618' };
    expect(await sentAuthorization(env, undefined, cloudLogin)).toBe(`Bearer ${SECRET}`);
  });

  test('a cloud login is sent to its own server, with or without a trailing slash', async () => {
    expect(await sentAuthorization({ GALAXIA_API_URL: `${PROD}/` }, undefined, cloudLogin)).toBe(
      'Bearer galaxia_ss_cloud'
    );
    expect(await sentAuthorization({}, undefined, cloudLogin)).toBe('Bearer galaxia_ss_cloud');
  });

  test('a local login is not sent to a cloud server', async () => {
    const local: GalaxiaConfigFile = { apiUrl: 'http://127.0.0.1:8618', token: 'ton_sk_local' };
    expect(await sentAuthorization({ GALAXIA_API_URL: PROD }, undefined, local)).toBeNull();
  });

  test('the turn token wins over any saved login', async () => {
    expect(
      await sentAuthorization({ GALAXIA_API_URL: PROD, GALAXIA_TOKEN: 'ton_tt_turn' }, undefined, cloudLogin)
    ).toBe('Bearer ton_tt_turn');
  });

  test('sameApiUrl ignores case, trailing slashes and default ports', () => {
    expect(sameApiUrl('https://Galaxia.example.com/', 'https://galaxia.example.com')).toBe(true);
    expect(sameApiUrl('https://galaxia.example.com:443', 'https://galaxia.example.com')).toBe(true);
    expect(sameApiUrl('http://127.0.0.1:8618', 'http://127.0.0.1:8628')).toBe(false);
    expect(sameApiUrl('http://127.0.0.1:8618', 'https://127.0.0.1:8618')).toBe(false);
  });

  test('a 401 without credentials names the server that needs a login', () => {
    expect(missingCredentialHint('http://127.0.0.1:8618', cloudLogin, false)).toContain(
      `is for ${PROD}, not http://127.0.0.1:8618`
    );
    expect(missingCredentialHint(PROD, {}, false)).toContain(`Not signed in to ${PROD}`);
    expect(missingCredentialHint(PROD, cloudLogin, true)).toBe('');
  });
});
