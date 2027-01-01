import { describe, expect, test } from 'bun:test';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';

const CAPTAIN = '33333333-3333-4333-8333-333333333333';
const CREW = '44444444-4444-4444-8444-444444444444';
const release = (body?: unknown) => createTestRuntime(({ method }) => (method === 'DELETE' ? { status: body ? 200 : 204, body } : { status: 404, body: { error: 'not found' } }));

describe('ton bots release', () => {
  test('says how many messages the thread had not read', async () => {
    for (const [n, says] of [[1, '1 waiting message was not delivered.'], [2, '2 waiting messages were not delivered.']] as const) {
      const ctx = release({ undeliveredMessages: n });
      expect(await runCli(['node', 'ton', 'bots', 'release', CREW, CAPTAIN], '/repo', ctx.runtime)).toBe(0);
      expect(stripAnsi(ctx.output.stdout)).toContain(says);
    }
    const json = release({ undeliveredMessages: 2 });
    expect(await runCli(['node', 'ton', 'bots', 'release', CREW, CAPTAIN, '--json'], '/repo', json.runtime)).toBe(0);
    expect(JSON.parse(json.output.stdout)).toMatchObject({ action: 'release', undeliveredMessages: 2 });
  });

  test('says nothing more when none waited', async () => {
    const ctx = release();
    expect(await runCli(['node', 'ton', 'bots', 'release', CREW, CAPTAIN], '/repo', ctx.runtime)).toBe(0);
    expect(stripAnsi(ctx.output.stdout)).not.toContain('delivered');
  });
});
