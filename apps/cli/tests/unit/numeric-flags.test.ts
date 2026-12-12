import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import {
  resolveCaptainRef,
  resolveProjectId,
  resolveTargetId,
  resolveThreadId,
} from '../../src/runtime';
import { createTestRuntime } from './helpers';

/**
 * cac parses all-digit flag values (e.g. `--captain 54060114`) as numbers.
 * They must not crash the resolvers with `TypeError: ...trim is not a function`.
 */
describe('numeric flag values', () => {
  const emptyList = () => createTestRuntime(() => ({ body: [] }));

  test('resolvers normalize numbers to trimmed strings', async () => {
    const { runtime } = emptyList();
    const client = runtime.createClient();

    expect(await resolveThreadId(client, 54060114, runtime)).toBe('54060114');
    expect(await resolveCaptainRef(client, 54060114, runtime)).toBe('54060114');
    expect(await resolveProjectId(client, 54060114)).toBe('54060114');
    expect(await resolveTargetId(client, 54060114)).toBe('54060114');
  });

  test('commands accept a numeric --captain without throwing', async () => {
    const { runtime, output, requests } = emptyList();
    expect(await runCli(['node', 'ton', 'threads', 'list', '--captain', '54060114', '--json'], '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual([]);
    expect(requests.some((r) => r.path === '/api/threads' && r.query.includes('captainId=54060114'))).toBe(true);
  });
});
