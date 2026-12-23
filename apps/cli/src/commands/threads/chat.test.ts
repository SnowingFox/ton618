import { describe, expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { runCli } from '../../cli/app';
import { stripAnsi } from '../../ui/format';
import { createTestRuntime } from '../../../tests/unit/helpers';

const SELF_ID = '33333333-3333-4333-8333-333333333333';
const ID = '44444444-4444-4444-8444-444444444444';
const long = `Align the panel\n${'<div class="x"></div>'.repeat(200)}`;
const chat = {
  threadId: ID,
  threadCode: 'TH-5',
  before: 4,
  messages: [
    { ref: 't-4/s-1', turnId: 't-4', turnIndex: 4, from: 'person', text: long, attachments: [{ id: 'a-1', kind: 'image', name: '../image.png', blobId: 'a-1' }, { id: 'x', kind: 'thread', name: 'Other', token: 'thread:TH-9' }] },
    { ref: 't-4/answer', turnId: 't-4', turnIndex: 4, from: 'self', text: 'Done' },
  ],
};
const run = async (args: string[], cwd = '/repo') => {
  const ctx = createTestRuntime(({ path }) => (path.startsWith(`/api/threads/${ID}/chat`) ? { status: 200, body: structuredClone(chat) } : path.includes('/attachments/a-1') ? { status: 200, body: { bytes: 1 } } : { status: 404, body: { error: 'not found' } }), { env: { TON618_THREAD_ID: SELF_ID }, cwd });
  const code = await runCli(['node', 'ton', 'threads', 'chat', ID, ...args], cwd, ctx.runtime);
  return { code, out: stripAnsi(ctx.output.stdout), err: stripAnsi(ctx.output.stderr), requests: ctx.requests };
};

describe('ton threads chat', () => {
  test('lists who wrote what, cuts a long paste and says how to read it in full', async () => {
    const { code, out } = await run(['--from', 'person']);
    expect(code).toBe(0);
    expect(out).toContain('[4] person');
    expect(out).toContain(`(${long.length} characters, in full: --ref t-4/s-1)`);
    expect(out).toContain('Attached: image ../image.png, @thread:TH-9');
    expect(out).toContain('TH-5 answered');
    expect(out).toContain('Older messages: --before 4');
  });

  test('--ref prints one message in full, and an unknown one is an error', async () => {
    const { out } = await run(['--ref', 't-4/s-1']);
    expect(out).toContain(long);
    expect(out).not.toContain('Done');
    const wrong = await run(['--ref', 't-4/nothing']);
    expect(wrong.code).toBe(1);
    expect(wrong.err).toContain('No message t-4/nothing in TH-5');
  });

  test('-o saves the text and the files, never outside the folder', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-chat-'));
    try {
      expect((await run(['--ref', 't-4/s-1', '-o', 'out'], dir)).code).toBe(0);
      expect(readdirSync(join(dir, 'out')).sort()).toEqual(['1-image.png', 'message.txt']);
      expect(readFileSync(join(dir, 'out', 'message.txt'), 'utf8')).toBe(long);
      expect(readdirSync(dir)).toEqual(['out']);
    } finally {
      rmSync(dir, { recursive: true });
    }
  });
});

describe('sharing with a message', () => {
  const tell = async (args: string[], cwd: string) => {
    const ctx = createTestRuntime(({ path }) => path.endsWith('/messages') ? { status: 202, body: { steered: true, steerId: 's', turnId: 't', status: 'queued' } } : path === '/api/attachments/upload' ? { status: 201, body: { id: 'att-1', blobId: 'att-1', kind: 'image', name: 'shot.png', mimeType: 'image/png', size: 3 } } : { status: 404, body: { error: 'not found' } }, { env: { TON618_THREAD_ID: SELF_ID }, cwd });
    return { code: await runCli(['node', 'ton', 'threads', 'tell', ID, ...args], cwd, ctx.runtime), ctx };
  };

  test('tell sends Drive files, quoted messages and uploads', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-share-'));
    try {
      writeFileSync(join(dir, 'shot.png'), 'png');
      const { code, ctx } = await tell(['Look', '--attach', 'shot.png', '--drive', 'owner/a.png', '--drive', 'briefs/b.md', '--quote', 't-4/s-1'], dir);
      expect(code).toBe(0);
      expect(ctx.requests.find((r) => r.path.endsWith('/messages'))?.body).toEqual({
        message: 'Look',
        attachments: [{ id: 'att-1', blobId: 'att-1', kind: 'image', name: 'shot.png', mimeType: 'image/png', size: 3 }],
        drive: ['owner/a.png', 'briefs/b.md'],
        quotes: ['t-4/s-1'],
      });
      const missing = await tell(['Look', '--attach', 'nothing.png'], dir);
      expect(missing.code).toBe(1);
      expect(missing.ctx.requests.some((r) => r.path.endsWith('/messages'))).toBe(false);
    } finally {
      rmSync(dir, { recursive: true });
    }
  });
});
