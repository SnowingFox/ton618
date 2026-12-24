import { expect, test } from 'bun:test';
import type { TonCommandRuntime } from '../runtime';
import { runCloudCommand } from './cloud';

const run = async (args: string[]) => {
  const calls: string[] = [];
  let out = '';
  const action = (name: string) => async (id: string) => {
    calls.push(`${name} ${id}`);
    return { id, requestId: 'req_1', state: 'running', display: 'running' };
  };
  const client = {
    listThreads: async () => [{ id: 'th-crew', code: 'TH-7' }],
    getThread: async () => ({ id: 'th-crew', code: 'TH-7' }),
    getThreadSandbox: async (id: string) => (id === 'th-crew' ? { id: 'sbx_crew' } : undefined),
    pauseCloudSandbox: action('pause'),
    resumeCloudSandbox: action('resume'),
    restartCloudSandbox: action('restart'),
  };
  const runtime = {
    createClient: () => client,
    env: {},
    now: () => new Date('2026-12-24T00:00:00Z'),
    stdout: (s: string) => void (out += s),
    stderr: () => undefined,
  } as unknown as TonCommandRuntime;
  const code = await runCloudCommand(args, { ai: true } as never, runtime);
  return { calls, out, code };
};

test.each([
  ['wake', 'resume', 'is awake'],
  ['resume', 'resume', 'is awake'],
  ['pause', 'pause', 'is paused; the next message wakes it'],
  ['restart', 'restart', 'has restarted'],
])('ton cloud %s asks for the sandbox of a crew thread', async (command, call, says) => {
  const got = await run([command, 'th-crew']);
  expect(got.code).toBe(0);
  expect(got.calls).toEqual([`${call} sbx_crew`]);
  expect(got.out).toContain(says);
});
