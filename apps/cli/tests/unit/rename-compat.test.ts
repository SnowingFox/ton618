import { afterEach, describe, expect, test } from 'bun:test';
import { lstatSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  createGalaxiaCommandRuntime,
  migrateLegacyHome,
  normalizeLegacyEnv,
  readLocalSecret,
} from '../../src/runtime';

// TON-187: TON618_* env vars, ~/.ton618 and ton_ls_ secrets from before the rename keep working.

const dirs: string[] = [];
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

describe('normalizeLegacyEnv (TON-187)', () => {
  test('maps TON618_* to GALAXIA_* when the new name is unset', () => {
    const { env, legacy } = normalizeLegacyEnv({
      TON618_API_URL: 'http://127.0.0.1:9999',
      TON618_THREAD_ID: 'th-1',
      GALAXIA_TOKEN: 'new-token',
      TON618_TOKEN: 'old-token', // GALAXIA_TOKEN is set: the new name wins
      PATH: '/usr/bin',
    });
    expect(env.GALAXIA_API_URL).toBe('http://127.0.0.1:9999');
    expect(env.GALAXIA_THREAD_ID).toBe('th-1');
    expect(env.GALAXIA_TOKEN).toBe('new-token');
    expect(legacy).toEqual(['TON618_API_URL', 'TON618_THREAD_ID']);
    // The input object is not mutated.
    expect((env as Record<string, unknown>).PATH).toBe('/usr/bin');
  });

  test('the command runtime reads legacy variables through the new names', () => {
    const runtime = createGalaxiaCommandRuntime('/repo', {
      env: { TON618_API_URL: 'http://10.0.0.2:8618/', TON618_TOKEN: 'ton_sk_legacy', TON618_CAPTAIN_ID: 'bot-1' },
      readLocalSecret: () => undefined,
    });
    expect(runtime.resolveApiUrl()).toBe('http://10.0.0.2:8618');
    expect(runtime.env.GALAXIA_API_URL).toBe('http://10.0.0.2:8618/');
    expect(runtime.resolveCaptainId()).toBe('bot-1');
  });
});

describe('migrateLegacyHome (TON-187)', () => {
  const makeHome = () => {
    const home = mkdtempSync(join(tmpdir(), 'galaxia-home-'));
    dirs.push(home);
    return home;
  };

  test('moves ~/.ton618 to ~/.galaxia and leaves a symlink behind', () => {
    const home = makeHome();
    const oldDir = join(home, '.ton618');
    mkdirSync(join(oldDir, 'bots', 'cap'), { recursive: true });
    writeFileSync(join(oldDir, 'bots', 'cap', 'SOUL.md'), 'soul\n');
    writeFileSync(join(oldDir, 'config.json'), '{"apiUrl":"http://x"}\n');

    expect(migrateLegacyHome({ HOME: home })).toBe(true);
    expect(readFileSync(join(home, '.galaxia', 'bots', 'cap', 'SOUL.md'), 'utf8')).toBe('soul\n');
    expect(lstatSync(oldDir).isSymbolicLink()).toBe(true);
    expect(readlinkSync(oldDir)).toBe(join(home, '.galaxia'));
    // Old absolute paths (stored in the DB) resolve through the symlink.
    expect(readFileSync(join(oldDir, 'config.json'), 'utf8')).toBe('{"apiUrl":"http://x"}\n');
    // Second start: nothing left to do.
    expect(migrateLegacyHome({ HOME: home })).toBe(false);
  });

  test('does nothing when ~/.galaxia exists, ~/.ton618 is missing or already a symlink', () => {
    const home = makeHome();
    expect(migrateLegacyHome({ HOME: home })).toBe(false);

    mkdirSync(join(home, '.galaxia'));
    mkdirSync(join(home, '.ton618'));
    expect(migrateLegacyHome({ HOME: home })).toBe(false);
    expect(lstatSync(join(home, '.ton618')).isSymbolicLink()).toBe(false);

    const home2 = makeHome();
    const target = makeHome();
    mkdirSync(join(home2, '.ton618'));
    rmSync(join(home2, '.ton618'), { recursive: true });
    symlinkSync(target, join(home2, '.ton618'));
    expect(migrateLegacyHome({ HOME: home2 })).toBe(false);
    expect(lstatSync(join(home2, '.ton618')).isSymbolicLink()).toBe(true);
  });
});

describe('readLocalSecret legacy names (TON-187)', () => {
  test('accepts a pre-rename ton_ls_ secret and reads the old ~/.ton618 path', () => {
    const home = mkdtempSync(join(tmpdir(), 'galaxia-secret-'));
    dirs.push(home);
    const secret = `ton_ls_${'a'.repeat(43)}`;
    mkdirSync(join(home, '.ton618'), { recursive: true });
    writeFileSync(join(home, '.ton618', 'local-secret'), `${secret}\n`, { mode: 0o600 });
    expect(readLocalSecret({ HOME: home })).toBe(secret);
    // The new prefix works from ~/.galaxia too.
    const fresh = `galaxia_ls_${'b'.repeat(43)}`;
    mkdirSync(join(home, '.galaxia'), { recursive: true });
    writeFileSync(join(home, '.galaxia', 'local-secret'), `${fresh}\n`, { mode: 0o600 });
    expect(readLocalSecret({ HOME: home })).toBe(fresh);
  });
});
