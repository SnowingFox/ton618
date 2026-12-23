import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { createTestRuntime } from './helpers';

const ID = '2e12067d-b6d8-424c-82b2-b5ca3e835288';

/** A server whose thread has a used cloud sandbox. `uses`: how often it was used at each request to delete it. */
const server = (uses: number[], overrides = {}) => {
  let asked = 0;
  return createTestRuntime(({ method, path, query }) => {
    if (method === 'DELETE') {
      const use = uses[Math.min(asked++, uses.length - 1)]!;
      return query.get('disks') === `sbx_1:${use}:2`
        ? new Response(null, { status: 204 })
        : { status: 409, body: { code: 'sandbox_has_work', message: 'no', details: { disks: [{ id: 'sbx_1', use, failure: 2 }] } } };
    }
    return path === '/api/threads' ? { body: [{ id: ID, title: 'Work' }] } : { body: { thread: { id: ID, title: 'Work' }, turns: [], blocks: [] } };
  }, overrides);
};
const del = (...flags: string[]) => ['node', 'ton', 'threads', 'delete', ID, ...flags];
const deletes = (requests: { method: string; query: string }[]) => requests.filter((r) => r.method === 'DELETE').map((r) => decodeURIComponent(r.query));

describe('ton threads delete with a used cloud sandbox (TON-362)', () => {
  test('--yes alone deletes nothing and names the flag', async () => {
    const { runtime, output, requests } = server([2]);
    expect(await runCli(del('--yes', '--ai'), '/repo', runtime)).toBe(1);
    expect(output.stderr + output.stdout).toContain('--delete-sandbox');
    expect(deletes(requests)).toHaveLength(1);
  });
  test('--delete-sandbox confirms exactly the disk and use that the server named', async () => {
    const { runtime, requests } = server([2]);
    expect(await runCli(del('--yes', '--delete-sandbox', '--ai'), '/repo', runtime)).toBe(0);
    expect(deletes(requests).at(-1)).toContain('disks=sbx_1:2:2');
  });
  test('work that came in between is not part of that decision', async () => {
    const { runtime, output, requests } = server([2, 3]);
    expect(await runCli(del('--yes', '--delete-sandbox', '--ai'), '/repo', runtime)).toBe(1);
    expect(output.stderr + output.stdout).toContain('Something ran in it since');
    expect(deletes(requests)).toHaveLength(2);
  });
});
