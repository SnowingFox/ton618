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

describe('a deletion while work is only in a sandbox that several threads share (TON-430)', () => {
  const shared = (overrides = {}) =>
    createTestRuntime(({ method, path, query }) => {
      if (method === 'DELETE') {
        return query.get('save') === '1'
          ? new Response(null, { status: 204 })
          : { status: 409, body: { code: 'shared_sandbox_unsaved', message: 'no', details: { sandbox: 'sbx_1', threads: [{ id: 't2', title: 'Secret title' }], hidden: 1 } } };
      }
      if (path === '/api/projects') return { body: [{ id: ID, name: 'Work', slug: 'work' }] };
      return path === '/api/threads' ? { body: [{ id: ID, title: 'Work' }] } : { body: { thread: { id: ID, title: 'Work' }, turns: [], blocks: [] } };
    }, overrides);

  for (const what of ['threads', 'projects']) {
    test(`${what}: --yes alone deletes nothing, names the flag and no thread`, async () => {
      const { runtime, output, requests } = shared();
      expect(await runCli(['node', 'ton', what, 'delete', ID, '--yes', '--ai'], '/repo', runtime)).toBe(1);
      expect(output.stderr + output.stdout).toContain('Work of 2 threads is only in a cloud sandbox');
      expect(output.stderr + output.stdout).toContain('--save-sandbox');
      expect(output.stderr + output.stdout).not.toContain('Secret title');
      expect(deletes(requests)).toHaveLength(1);
    });
    test(`${what}: --save-sandbox goes with the deletion`, async () => {
      const { runtime, requests } = shared();
      expect(await runCli(['node', 'ton', what, 'delete', ID, '--yes', '--save-sandbox', '--ai'], '/repo', runtime)).toBe(0);
      expect(deletes(requests)).toHaveLength(1);
      expect(deletes(requests)[0]).toContain('save=1');
    });
  }
});

describe('what only a person decides, in the app (TON-555)', () => {
  const refused = (what: string) =>
    createTestRuntime(({ method, path }) => {
      const message = `only a person can ${what}. Do it in the app: https://ton618.test/page`;
      if (method === 'DELETE' || method === 'POST') return { status: 403, body: { code: 'people_only', error: message, message } };
      if (path === '/api/projects') return { body: [{ id: ID, name: 'Work', slug: 'work' }] };
      return path === '/api/threads' ? { body: [{ id: ID, title: 'Work' }] } : { body: { thread: { id: ID, title: 'Work' }, turns: [], blocks: [] } };
    });
  for (const [what, args] of [
    ['delete a captain', ['threads', 'delete', ID, '--yes']],
    ['delete a project', ['projects', 'delete', ID, '--yes']],
    ['approve a budget', ['outcomes', 'approve', 'OC-1', '--tier', '2']],
    ['resume an outcome', ['outcomes', 'resume', 'OC-1']],
    ['unlink work from an outcome', ['outcomes', 'unlink', 'OC-1', '--issue', 'TON-1']],
  ] as const) {
    test(`${what}: says where, and nothing about keys or roles`, async () => {
      const { runtime, output } = refused(what);
      expect(await runCli(['node', 'ton', ...args, '--ai'], '/repo', runtime)).toBe(1);
      const text = output.stderr + output.stdout;
      expect(text).toContain(`Only a person can ${what}. Do it in the app: https://ton618.test/page\n`);
      expect(text).not.toContain('Permission denied');
      expect(text).not.toContain('API error');
    });
  }
});
