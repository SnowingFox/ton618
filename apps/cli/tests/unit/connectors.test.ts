import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { describe, expect, test } from 'bun:test';
import { buildCli, runCli } from '../../src/cli/app';
import { agentSetupLine, buildAgentContext } from '../../src/cli/agent-context';
import { renderHelp } from '../../src/cli/help';
import { createTonCommandRuntime } from '../../src/runtime';
import { stripAnsi } from '../../src/ui/format';
import { createTestRuntime } from './helpers';

const connector = {
  id: 'c0ffee00-0000-4000-8000-000000000001',
  kind: 'lark',
  name: 'Team Lark',
  botId: 'b0000000-0000-4000-8000-000000000001',
  botName: 'Ops Bot',
  enabled: true,
  status: 'error',
  lastError: 'lark credentials check failed: app secret invalid (code 10014)',
  lark: { appId: 'cli_x', appSecretSet: true, domain: 'feishu', allowedUsers: ['ou_me'] },
  createdAt: '2026-12-09T00:00:00Z',
  updatedAt: '2026-12-09T00:00:00Z',
};

const conversation = {
  id: 'e0000000-0000-4000-8000-000000000042',
  connectorId: connector.id,
  connectorKind: 'github',
  connectorName: 'GitHub acme/app',
  botId: connector.botId,
  externalKey: 'github:acme/app#7',
  threadId: connector.botId,
  meta: {
    where: 'acme/app#7',
    sender: 'octo',
    repo: 'acme/app',
    number: 7,
    lastMessageText: '@ton618 please look at the flaky test',
    lastMessageAt: '2026-12-09T23:58:00Z',
  },
  createdAt: '2026-12-09T23:58:00Z',
  updatedAt: '2026-12-09T23:58:00Z',
};

describe('connectors command', () => {
  test('list shows connectors with status/errors and conversations with ids', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/connectors') return { body: [connector] };
      if (method === 'GET' && path === '/api/connectors/conversations') return { body: [conversation] };
      return { status: 404, body: { error: 'not found' } };
    });

    expect(await runCli(['node', 'ton', 'connectors', 'list', '--bot', connector.botId], '/repo', runtime)).toBe(0);
    const out = stripAnsi(output.stdout);
    expect(out).toContain('Connectors (1):');
    expect(out).toContain('Team Lark');
    expect(out).toContain('Ops Bot');
    expect(out).toContain('c0ffee00 error: lark credentials check failed: app secret invalid (code 10014)');
    expect(out).toContain(conversation.id);
    expect(out).toContain('acme/app#7');
    expect(out).toContain('ton connectors reply');
    const convReq = requests.find((r) => r.path === '/api/connectors/conversations');
    expect(convReq?.query).toContain(`botId=${connector.botId}`);
    expect(convReq?.query).toContain('limit=20');
  });

  test('list --json emits connectors and conversations', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/connectors' ? { body: [connector] } : { body: [] }
    );
    expect(await runCli(['node', 'ton', 'conn', '--json'], '/repo', runtime)).toBe(0);
    const parsed = JSON.parse(output.stdout) as { connectors: unknown[]; conversations: unknown[] };
    expect(parsed.connectors).toHaveLength(1);
    expect(parsed.conversations).toEqual([]);
  });

  test('reply posts the text (inline words joined) to the conversation', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === `/api/connectors/conversations/${conversation.id}/reply`) {
        return {
          body: {
            ok: true,
            conversationId: conversation.id,
            externalMessageId: '9001',
            url: 'https://github.com/acme/app/issues/7#issuecomment-9001',
          },
        };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    expect(
      await runCli(['node', 'ton', 'connectors', 'reply', conversation.id, 'Fixed', 'in #12.'], '/repo', runtime)
    ).toBe(0);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toEqual({ text: 'Fixed in #12.' });
    expect(output.stdout).toContain(`Replied to conversation ${conversation.id}`);
    expect(output.stdout).toContain('issuecomment-9001');
  });

  test('reply --file reads long text from a file relative to cwd', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-conn-'));
    try {
      const body = '## Summary\n\n- one\n- two\n';
      writeFileSync(join(dir, 'answer.md'), body);
      const { runtime, requests } = createTestRuntime(() => ({
        body: { ok: true, conversationId: conversation.id },
      }), { cwd: dir });
      expect(
        await runCli(['node', 'ton', 'connectors', 'reply', conversation.id, '--file', 'answer.md', '--json'], dir, runtime)
      ).toBe(0);
      expect(requests[0]?.body).toEqual({ text: body.trim() });
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  test('reply --attach sends files as base64 (repeatable)', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-conn-'));
    try {
      writeFileSync(join(dir, 'chart.png'), Buffer.from([0x89, 0x50, 0x4e, 0x47]));
      writeFileSync(join(dir, 'data.csv'), 'a,b\n1,2\n');
      const { runtime, requests } = createTestRuntime(() => ({
        body: { ok: true, conversationId: conversation.id, externalIds: ['om_1', 'om_2'] },
      }), { cwd: dir });
      expect(
        await runCli(['node', 'ton', 'connectors', 'reply', conversation.id, 'Here', '--attach', 'chart.png', '--attach', 'data.csv'], dir, runtime)
      ).toBe(0);
      expect(requests[0]?.body).toEqual({
        text: 'Here',
        files: [
          { name: 'chart.png', data: Buffer.from([0x89, 0x50, 0x4e, 0x47]).toString('base64') },
          { name: 'data.csv', data: Buffer.from('a,b\n1,2\n').toString('base64') },
        ],
      });

      // Files alone are a valid reply.
      expect(await runCli(['node', 'ton', 'connectors', 'reply', conversation.id, '--attach', 'chart.png'], dir, runtime)).toBe(0);
      expect((requests[1]?.body as { text: string }).text).toBe('');
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  test('file downloads a Lark attachment to disk', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ton-conn-'));
    try {
      const { runtime, output, requests } = createTestRuntime(({ path }) => {
        if (path === `/api/connectors/conversations/${conversation.id}/files/file_v3_x`) {
          return new Response('pdf-bytes', {
            status: 200,
            headers: { 'Content-Type': 'application/pdf', 'X-File-Name': encodeURIComponent('spec v2.pdf') },
          });
        }
        return { status: 404, body: { error: 'not found' } };
      }, { cwd: dir });
      expect(await runCli(['node', 'ton', 'connectors', 'file', conversation.id, 'file_v3_x', '-o', dir], dir, runtime)).toBe(0);
      expect(readFileSync(join(dir, 'spec v2.pdf'), 'utf-8')).toBe('pdf-bytes');
      expect(output.stdout).toContain('Saved spec v2.pdf (application/pdf, 9 bytes)');
      expect(requests[0]?.method).toBe('GET');

      expect(await runCli(['node', 'ton', 'connectors', 'file', conversation.id], dir, runtime)).toBe(1);
      expect(output.stderr).toContain('Usage: ton connectors file');
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });

  test('reply --retry names the stored reply and refuses new content', async () => {
    const { output, requests, runtime } = createTestRuntime(() => ({ body: { ok: true, conversationId: conversation.id, replyId: 'r-1' } }));
    const run = (...args: string[]) => runCli(['node', 'ton', 'connectors', 'reply', conversation.id, ...args], '/repo', runtime);
    expect(await run('--retry', 'r-1')).toBe(0);
    expect(requests.map((r) => r.body)).toEqual([{ retry: 'r-1' }]);
    expect(await run('again', '--retry', 'r-1')).toBe(1);
    expect(requests).toHaveLength(1);
    expect(output.stderr).toContain('--retry sends the stored reply');
  });

  test('reply without text fails with a usage hint and sends nothing', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: {} }));
    expect(await runCli(['node', 'ton', 'connectors', 'reply', conversation.id], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Reply text is required');
    expect(requests).toHaveLength(0);

    expect(await runCli(['node', 'ton', 'connectors', 'reply'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: ton connectors');
  });

  test('server errors (e.g. disabled connector) are reported', async () => {
    const { runtime, output } = createTestRuntime(() => ({
      status: 409,
      body: { code: 'connector_disabled', error: 'connector is disabled' },
    }));
    expect(await runCli(['node', 'ton', 'connectors', 'reply', conversation.id, 'hi'], '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('API error 409 (connector_disabled): connector is disabled');
  });

  test('help lists connectors and agent-context', () => {
    const cli = buildCli(createTonCommandRuntime('/repo', { env: {} }));
    const root = stripAnsi(renderHelp(cli));
    expect(root).toContain('connectors reply');
    expect(root).toContain('agent-context');
    const group = stripAnsi(renderHelp(cli, 'connectors'));
    expect(group).toContain('connectors reply <conversationId> "<text>"');
    expect(group).toContain('--file <path>');
    expect(group).toContain('[via lark|github · conversation <conversationId> · from <sender> · <where>]');
  });
});

describe('agent-context', () => {
  test('inside a bot it carries a one-line setup summary', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ status: 500, body: {} }), {
      env: { TON618_BOT_ID: 'b0b00000-0000-4000-8000-000000000001', TON618_PROJECT_ID: 'p-skills', TON618_MACHINE_ID: 'm-123' },
    });
    expect(await runCli(['node', 'ton', 'agent-context'], '/repo', runtime)).toBe(0);
    expect(requests).toHaveLength(0);
    const schema = JSON.parse(output.stdout) as ReturnType<typeof buildAgentContext>;
    expect(schema.setup).toBe(
      'Your setup: bot b0b00000-0000-4000-8000-000000000001, project p-skills, on cloud machine m-123. Work only in this project unless your owner names another; never infer it from what is on disk. Crew you start (`ton threads create --crew`) default to this project. Details: `ton bots show`.'
    );
    expect(Object.keys(schema).indexOf('setup')).toBeLessThan(Object.keys(schema).indexOf('commands'));
  });

  test('setup line without a project, and none outside a bot', () => {
    expect(agentSetupLine({ TON618_BOT_ID: 'bot-1' })).toBe(
      'Your setup: bot bot-1, no project set. Work only in the project your owner names; never infer it from what is on disk. Details: `ton bots show`.'
    );
    expect(agentSetupLine({ TON618_THREAD_ID: 't-1', TON618_PROJECT_ID: 'p-1' })).toBeUndefined();
    const cli = buildCli(createTonCommandRuntime('/repo', { env: {} }));
    expect('setup' in buildAgentContext(cli, {})).toBe(false);
  });

  test('prints JSON for every registered command without calling the server', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ status: 500, body: {} }));
    expect(await runCli(['node', 'ton', 'agent-context'], '/repo', runtime)).toBe(0);
    expect(requests).toHaveLength(0);
    const schema = JSON.parse(output.stdout) as ReturnType<typeof buildAgentContext>;
    expect(schema.schemaVersion).toBe(1);
    expect(schema.cli).toBe('ton');
    expect(schema.commandCount).toBe(schema.commands.length);

    const names = schema.commands.map((c) => c.command);
    for (const expected of ['threads', 'issues', 'prs', 'bots', 'bot', 'connectors', 'agent-context', 'worktree', 'status']) {
      expect(names).toContain(expected);
    }
    expect([...names].sort((a, b) => a.localeCompare(b))).toEqual(names);
    expect(schema.globalFlags.map((f) => f.flag)).toContain('--json');
    expect(schema.globalFlags.some((f) => f.flag.includes('--tree'))).toBe(false);
  });

  test('matches cac registrations and enriches them with help-data', () => {
    const cli = buildCli(createTonCommandRuntime('/repo', { env: {} }));
    const schema = buildAgentContext(cli);
    const registered = cli.commands.filter((c) => c.name !== '').map((c) => c.name).sort();
    expect(schema.commands.map((c) => c.command).sort()).toEqual(registered);

    const connectors = schema.commands.find((c) => c.command === 'connectors');
    expect(connectors?.aliases).toEqual(['connector', 'conn']);
    expect(connectors?.subcommands.map((s) => s.command)).toEqual(['connectors list', 'connectors reply', 'connectors file']);
    expect(connectors?.subcommands[1]?.usage).toBe('ton connectors reply <conversationId> "<text>"');
    const file = connectors?.flags.find((f) => f.flag === '--file <path>');
    expect(file).toEqual({
      flag: '--file <path>',
      names: ['--file'],
      takesValue: true,
      description: 'Read the reply text from a file (reply)',
    });
    expect(connectors?.arguments).toEqual([{ name: 'args', required: false, variadic: true }]);
    expect(connectors?.notes.join('\n')).toContain('ton connectors reply <conversationId>');

    const captains = schema.commands.find((c) => c.command === 'bots');
    expect(captains?.aliases).toContain('captains');
    expect(captains?.subcommands.map((s) => s.name)).toContain('recruit');
    expect(captains?.subcommands.some((s) => s.usage.startsWith('ton bot '))).toBe(false);
    const bot = schema.commands.find((c) => c.command === 'bot');
    expect(bot?.subcommands.map((s) => s.name)).toEqual([
      'soul',
      'memory',
      'memory add',
      'crew-rules',
      'notes',
      'files',
    ]);
    const message = captains?.flags.find((f) => f.flag.includes('--message'));
    expect(message?.names).toEqual(['-m', '--message']);
    const fast = captains?.flags.find((f) => f.flag === '--fast');
    expect(fast?.takesValue).toBe(false);

    const threads = schema.commands.find((c) => c.command === 'threads');
    expect(threads?.subcommands.map((s) => s.command)).toContain('threads approve');
    expect(threads?.flags.map((f) => f.flag)).toContain('--base <branch>');
    expect(threads?.flags.map((f) => f.flag)).toContain('--issue <code|id>');
    expect(threads?.flags.map((f) => f.flag)).toContain('--machine <id>');
    expect(threads?.examples.length).toBeGreaterThan(0);

    const issues = schema.commands.find((c) => c.command === 'issues');
    expect(issues?.aliases).toEqual(['issue', 'iss']);
    expect(issues?.subcommands.map((s) => s.name)).toEqual([
      'list',
      'show',
      'children',
      'events',
      'create',
      'update',
      'status',
      'assign',
      'ask',
      'delete',
      'link',
      'unlink',
      'comment',
      'import-github',
    ]);
    // Agents discover issues here: say up front that they are ton618's tracker, not GitHub's.
    expect(issues?.description).toStartWith(
      'Issues are your native ton618 work tracker (not GitHub Issues). Bots file each piece of work as an issue and assign it to the crew thread doing it.'
    );
    expect(issues?.description).toContain('ton threads create --crew --issue <code>');
    expect(issues?.flags.map((f) => f.flag)).toEqual(
      expect.arrayContaining(['--all', '--assignee <thread>', '--mentions <thread>', '--due <date>', '--filter <filter>'])
    );
    expect(issues?.subcommands.find((s) => s.name === 'events')?.usage).toBe(
      'ton issues events <code|id> [--filter all|comments|agents]'
    );

    const prs = schema.commands.find((c) => c.command === 'prs');
    expect(prs?.aliases).toEqual(['pr']);
    expect(prs?.subcommands.map((s) => s.name)).toEqual([
      'list',
      'diff', 'stack',
      'create',
      'restack',
      'land',
      'track',
    ]);
  });
});

describe('connectors reply --attach limits', () => {
  test('refuses attachments that add up to more than one request can carry', async () => {
    const { readAttachments } = await import('../../src/commands/connectors');
    const dir = mkdtempSync(join(tmpdir(), 'ton-attach-'));
    try {
      const big = Buffer.alloc(26 * 1024 * 1024);
      const paths = ['a', 'b', 'c', 'd'].map((n) => {
        const p = join(dir, `${n}.bin`);
        writeFileSync(p, big);
        return p;
      });
      const { runtime } = createTestRuntime(() => ({ status: 200, body: {} }));
      expect(() => readAttachments(paths, runtime)).toThrow(/100 MB/);
      expect(readAttachments(paths.slice(0, 3), runtime)).toHaveLength(3);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});
