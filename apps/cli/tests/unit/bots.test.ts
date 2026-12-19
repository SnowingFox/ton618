import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { createTestRuntime } from './helpers';

const BOT_ID = 'b0b0b0b0-0000-4000-8000-000000000001';
const THREAD_ID = 'cafecafe-0000-4000-8000-000000000009';

const card = {
  id: BOT_ID,
  targetId: 'local-target',
  cwd: '/home/dev/.galaxia/bots/ops-b0b0b0b0',
  botHome: '/home/dev/.galaxia/bots/ops-b0b0b0b0',
  title: 'Ops',
  harness: 'claude-code',
  modelKey: 'claude-opus-5-5',
  routeId: 'magpie',
  effort: 'high',
  status: 'idle',
  isCaptain: true,
  captainDescription: 'Watches deploys',
  crewCount: 2,
  openCrewCount: 1,
  needsYou: false,
  lastActivityAt: '2026-12-09T23:55:00Z',
  createdAt: '2026-12-09T23:00:00Z',
  updatedAt: '2026-12-09T23:55:00Z',
};

const memory = (text: string, added?: boolean) => ({
  botId: BOT_ID,
  home: card.botHome,
  memory: text,
  lineCount: text.trimEnd().split('\n').length,
  lineCap: 200,
  notes: [{ name: 'deploys.md', path: 'memory/deploys.md', size: 12, content: '# Deploys\n' }],
  ...(added === undefined ? {} : { added }),
});

describe('galaxia bots / galaxia bot', () => {
  test('`galaxia bots list|show|create` use /api/bots; `captains` and `cap` stay aliases', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-bots-'));
    writeFileSync(join(dir, 'soul.md'), '# Ops\n\nKeeps CI green.\n');
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/bots') return { body: [card] };
      if (method === 'GET' && path === `/api/bots/${BOT_ID}`) return { body: card };
      if (method === 'POST' && path === '/api/bots') return { status: 201, body: card };
      return { status: 404, body: { error: 'not found' } };
    }, { cwd: dir });

    expect(await runCli(['node', 'galaxia', 'bots', 'list'], dir, runtime)).toBe(0);
    expect(output.stdout).toContain('Bots (1):');
    expect(output.stdout).toContain('Ops');

    expect(await runCli(['node', 'galaxia', 'cap'], dir, runtime)).toBe(0);
    expect(await runCli(['node', 'galaxia', 'captains', 'ls'], dir, runtime)).toBe(0);

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bots', 'show', BOT_ID], dir, runtime)).toBe(0);
    expect(output.stdout).toContain('Home:     /home/dev/.galaxia/bots/ops-b0b0b0b0');
    expect(output.stdout).toContain('Crew:     1/2 open');

    output.stdout = '';
    expect(
      await runCli(
        ['node', 'galaxia', 'bots', 'create', '--name', 'Ops', '--description', 'Watches deploys', '--soul-file', 'soul.md'],
        dir,
        runtime
      )
    ).toBe(0);
    expect(output.stdout).toContain(`Created bot ${BOT_ID}`);
    expect(output.stdout).toContain('home=/home/dev/.galaxia/bots/ops-b0b0b0b0');

    expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual([
      'GET /api/bots',
      'GET /api/bots',
      'GET /api/bots',
      `GET /api/bots/${BOT_ID}`,
      'POST /api/bots',
    ]);
    expect(requests.at(-1)?.body).toMatchObject({
      name: 'Ops',
      description: 'Watches deploys',
      soul: '# Ops\n\nKeeps CI green.\n',
    });
  });

  test('`galaxia bot soul` reads and replaces SOUL.md for $GALAXIA_BOT_ID', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-bot-soul-'));
    writeFileSync(join(dir, 'new-soul.md'), '# Ops\n\nNew soul.\n');
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (path !== `/api/bots/${BOT_ID}/soul`) return { status: 404, body: { error: 'nf' } };
        if (method === 'GET') {
          return { body: { botId: BOT_ID, home: card.botHome, soul: '# Ops\n\nWatches deploys\n', starter: false } };
        }
        const soul = (body as { soul: string }).soul;
        return { body: { botId: BOT_ID, home: card.botHome, soul, starter: false } };
      },
      { env: { GALAXIA_BOT_ID: BOT_ID, GALAXIA_THREAD_ID: THREAD_ID } }
    );

    expect(await runCli(['node', 'galaxia', 'bot', 'soul'], dir, runtime)).toBe(0);
    expect(output.stdout).toBe('# Ops\n\nWatches deploys\n');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'soul', '--set-file', join(dir, 'new-soul.md')], dir, runtime)).toBe(0);
    expect(output.stdout).toContain(`Saved SOUL.md (17 bytes) to ${card.botHome}/SOUL.md`);
    expect(requests.at(-1)).toMatchObject({
      method: 'PUT',
      body: { soul: '# Ops\n\nNew soul.\n', by: THREAD_ID },
    });

    expect(await runCli(['node', 'galaxia', 'bot', 'soul', '--set-file', join(dir, 'missing.md')], dir, runtime)).toBe(1);
    expect(output.stderr).toContain('Cannot read');
  });

  test('`galaxia bot memory [add]` falls back to $GALAXIA_CAPTAIN_ID and reports duplicates', async () => {
    let text = '# Memory\n\nOne line per fact, newest first. Longer notes go in memory/<topic>.md.\n';
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, body }) => {
        if (path !== `/api/bots/${BOT_ID}/memory`) return { status: 404, body: { error: 'nf' } };
        if (method === 'GET') return { body: memory(text) };
        const fact = (body as { fact: string }).fact;
        if (text.includes(fact)) return { body: memory(text, false) };
        text += `\n- 2026-12-10 ${fact}\n`;
        return { status: 201, body: memory(text, true) };
      },
      { env: { GALAXIA_CAPTAIN_ID: BOT_ID } }
    );

    expect(await runCli(['node', 'galaxia', 'bot', 'memory'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('MEMORY.md');
    expect(output.stdout).toContain('sessions load 200');
    expect(output.stdout).toContain('memory/deploys.md');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'memory', 'add', 'Owner wants one-line updates'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Added to MEMORY.md');
    expect(requests.at(-1)).toMatchObject({ method: 'POST', body: { fact: 'Owner wants one-line updates' } });

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'memory', 'add', 'Owner wants one-line updates'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Already in MEMORY.md; nothing added.');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'memory', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).lineCap).toBe(200);

    expect(await runCli(['node', 'galaxia', 'bot', 'memory', 'add'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia bot memory add "<fact>"');
  });

  test('`--bot` takes an all-digit id prefix (cac parses it as a number)', async () => {
    const numericId = '54060114-4042-4b5b-b482-2a08820c0eb5';
    const { runtime, requests, output } = createTestRuntime(({ path }) => {
      if (path === '/api/captains') return { body: [{ ...card, id: numericId }] };
      if (path === `/api/bots/${numericId}/memory`) return { body: memory('# Memory\n') };
      return { status: 404, body: {} };
    });
    const code = await runCli(['node', 'galaxia', 'bot', 'memory', '--bot', '54060114'], '/repo', runtime);
    expect(output.stderr).toBe('');
    expect(code).toBe(0);
    expect(requests.map((r) => r.path)).toEqual(['/api/captains', `/api/bots/${numericId}/memory`]);
  });

  test('`galaxia bot` without a bot id explains where the id comes from', async () => {
    const { runtime, output } = createTestRuntime(() => ({ status: 404, body: {} }));
    expect(await runCli(['node', 'galaxia', 'bot', 'memory'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('$GALAXIA_BOT_ID');
  });

  test('`galaxia bot crew-rules` and `galaxia bot notes` read and save CREW.md and NOTES.md via bot file endpoints', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-bot-files-'));
    writeFileSync(join(dir, 'crew.md'), '# Crew Rules\n\nAlways add tests.\n');
    writeFileSync(join(dir, 'notes.md'), '# Notes\n\nRelease Friday.\n');

    const { runtime, output, requests } = createTestRuntime(
      ({ method, path, query, body }) => {
        if (path === `/api/bots/${BOT_ID}/file`) {
          if (method === 'GET') {
            const p = query.get('path') ?? '';
            return {
              body: {
                botId: BOT_ID,
                home: card.botHome,
                path: p,
                content: p === 'CREW.md' ? '# Crew Rules\n\nExisting.\n' : '# Notes\n\nExisting.\n',
                size: 24,
                editable: true,
              },
            };
          }
          if (method === 'PUT') {
            const payload = body as { path: string; content: string; by?: string };
            return {
              body: {
                botId: BOT_ID,
                home: card.botHome,
                path: payload.path,
                content: payload.content,
                size: payload.content.length,
                editable: true,
              },
            };
          }
        }
        return { status: 404, body: { error: 'nf' } };
      },
      { env: { GALAXIA_BOT_ID: BOT_ID, GALAXIA_THREAD_ID: THREAD_ID } }
    );

    expect(await runCli(['node', 'galaxia', 'bot', 'crew-rules'], dir, runtime)).toBe(0);
    expect(output.stdout).toBe('# Crew Rules\n\nExisting.\n');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'crew-rules', '--set-file', join(dir, 'crew.md')], dir, runtime)).toBe(0);
    expect(output.stdout).toContain(`Saved CREW.md (32 bytes) to ${card.botHome}/CREW.md`);
    expect(requests.at(-1)).toMatchObject({
      method: 'PUT',
      path: `/api/bots/${BOT_ID}/file`,
      body: { path: 'CREW.md', content: '# Crew Rules\n\nAlways add tests.\n', by: THREAD_ID },
    });

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'notes'], dir, runtime)).toBe(0);
    expect(output.stdout).toBe('# Notes\n\nExisting.\n');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'notes', '--set-file', join(dir, 'notes.md'), '--json'], dir, runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toMatchObject({ path: 'NOTES.md', content: '# Notes\n\nRelease Friday.\n' });
  });

  test('`galaxia bot files` renders workspace files table (PATH, CATEGORY, SIZE, EDITABLE)', async () => {
    const { runtime, output } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'GET' && path === `/api/bots/${BOT_ID}/files`) {
          return {
            body: {
              botId: BOT_ID,
              home: card.botHome,
              files: [
                { path: 'SOUL.md', name: 'SOUL.md', category: 'rule', size: 256, editable: true },
                { path: 'CREW.md', name: 'CREW.md', category: 'rule', size: 512, editable: true },
                { path: 'reports/weekly.pdf', name: 'weekly.pdf', category: 'report', size: 2048, editable: false },
              ],
            },
          };
        }
        return { status: 404, body: { error: 'nf' } };
      },
      { env: { GALAXIA_BOT_ID: BOT_ID } }
    );

    expect(await runCli(['node', 'galaxia', 'bot', 'files'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Bot workspace files (3):');
    expect(output.stdout).toMatch(/PATH\s+CATEGORY\s+SIZE\s+EDITABLE/);
    expect(output.stdout).toMatch(/SOUL\.md\s+rule\s+256 B\s+yes/);
    expect(output.stdout).toMatch(/CREW\.md\s+rule\s+512 B\s+yes/);
    expect(output.stdout).toMatch(/reports\/weekly\.pdf\s+report\s+2\.0 KB\s+no/);

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'bot', 'files', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).files).toHaveLength(3);
  });
});
