import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { TURN_ENDED_MESSAGE } from '../../src/turn-ended';
import { createTestRuntime } from './helpers';

const TURN = 'ton_tt_oldTURNtoken';
const plain = { code: 'unauthorized', error: 'unauthorized: invalid or unknown token' };

/** Runs a command with `token` against a server that answers every call with `body`. */
const ask = async (args: string[], token: string, body: Record<string, string>, status = 401) => {
  const { output, runtime } = createTestRuntime(() => ({ status, body }), { env: { TON618_TOKEN: token } });
  const { cwd: _cwd, ...overrides } = runtime as typeof runtime & { cwd?: string };
  const exit = await runCli(['node', 'ton', ...args], '/repo', overrides);
  return { exit, text: output.stdout + output.stderr };
};

// TON-388: a command an agent left running calls `ton` with the token of a turn that is over.
describe('ton with the token of an ended turn', () => {
  for (const args of [['projects', 'list'], ['threads', 'list', '--json'], ['whoami']]) {
    test(`ton ${args.join(' ')}: one plain sentence, no 401 and no usage hint`, async () => {
      const { exit, text } = await ask(args, TURN, { code: 'turn_ended', error: TURN_ENDED_MESSAGE });
      expect(exit).toBe(1);
      expect(text.trim()).toBe(TURN_ENDED_MESSAGE);
    });

    test(`ton ${args.join(' ')}: an older server only says 401`, async () => {
      const { text } = await ask(args, TURN, plain);
      expect(text.split(TURN_ENDED_MESSAGE)).toHaveLength(2);
      expect(text.trim().split('\n')).toHaveLength(1);
      expect(text).toContain('its token is not for http://127.0.0.1:8618');
      expect(text).not.toContain(TURN);
    });
  }

  // The flags may be unusable when a command fails: explaining the error must not fail itself.
  for (const flag of ['--token', '--api-url']) {
    for (const command of [['projects', 'list'], ['whoami']]) {
      test(`ton ${command.join(' ')} ${flag} without a value: the usual error`, async () => {
        const { exit, text } = await ask([...command, flag], TURN, plain);
        expect(exit).toBe(1);
        expect(text).toContain('value is missing');
        expect(text).not.toContain('is not a function');
      });
    }
  }

  test('a repeated --token or --api-url: the last one counts', async () => {
    const twice = ['projects', 'list', '--token', TURN, '--token', 'ton_sk_key'];
    const { exit, text } = await ask(twice, TURN, plain);
    expect(exit).toBe(1);
    expect(text).toContain('invalid or unknown token');
    expect(text).not.toContain(TURN_ENDED_MESSAGE);
    expect((await ask([...twice, '--token', TURN], 'ton_sk_key', plain)).text).toContain(TURN_ENDED_MESSAGE);
    const { runtime } = createTestRuntime(() => ({ status: 200, body: {} }));
    const urls = { apiUrl: ['http://a.test', 'http://b.test'] } as unknown as { apiUrl: string };
    expect(runtime.resolveApiUrl(urls)).toBe('http://b.test');
  });

  test('any other token or error keeps its own message', async () => {
    expect((await ask(['projects', 'list'], 'ton_sk_key', plain)).text).toContain('invalid or unknown token');
    const denied = await ask(['projects', 'list'], TURN, { code: 'forbidden', error: 'not yours' }, 403);
    expect(denied.text).toContain('not yours');
    expect(denied.text).not.toContain(TURN_ENDED_MESSAGE);
  });
});
