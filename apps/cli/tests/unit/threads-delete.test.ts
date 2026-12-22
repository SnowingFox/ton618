import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { createTestRuntime } from './helpers';

const ID = '2e12067d-b6d8-424c-82b2-b5ca3e835288';
const refusal = { status: 409, body: { code: 'sandbox_has_work', message: 'Its cloud sandbox would be deleted too' } };

/** A server whose thread has a used cloud sandbox. */
const server = () =>
  createTestRuntime(({ method, path, query }) => {
    if (method === 'DELETE') return query.get('deleteSandbox') === 'true' ? new Response(null, { status: 204 }) : refusal;
    return path === '/api/threads' ? { body: [{ id: ID, title: 'Work' }] } : { body: { thread: { id: ID, title: 'Work' }, turns: [], blocks: [] } };
  });
const del = (...flags: string[]) => ['node', 'ton', 'threads', 'delete', ID, ...flags];

describe('ton threads delete with a used cloud sandbox (TON-362)', () => {
  test('--yes alone deletes nothing and names the flag', async () => {
    const { runtime, output, requests } = server();
    expect(await runCli(del('--yes', '--ai'), '/repo', runtime)).toBe(1);
    expect(output.stderr + output.stdout).toContain('--delete-sandbox');
    expect(requests.filter((r) => r.method === 'DELETE')).toHaveLength(1);
  });
  test('--delete-sandbox deletes both', async () => {
    const { runtime, requests } = server();
    expect(await runCli(del('--yes', '--delete-sandbox', '--ai'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'DELETE', path: `/api/threads/${ID}`, query: expect.stringContaining('deleteSandbox=true') });
  });
});
