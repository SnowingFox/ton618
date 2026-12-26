import { describe, expect, test } from 'bun:test';
import { sandboxEventLine, savedWorkDetail } from './sandbox-event-line';

describe('savedWorkDetail', () => {
  test('names every secret file that stayed behind', () => {
    expect(
      savedWorkDetail({
        type: 'wip_pushed',
        data: { branch: 'ton/fix', commit: '5d1e9a07c3b2d4e5', not_saved: ['.env', 'a\nb.pem'], not_saved_count: 9 },
      })
    ).toBe('ton/fix @ 5d1e9a0 · not saved: .env, "a\\nb.pem" and 7 more');
  });
  test('names the pull request that has the work', () => {
    expect(savedWorkDetail({ type: 'wip_pushed', data: { branch: 'ton/fix', pulls: [7], not_saved: ['.env'] } })).toBe(
      'ton/fix · kept on GitHub in pull request #7 · not saved: .env'
    );
  });
  test('says a list of names once, and keeps other errors', () => {
    expect(savedWorkDetail({ type: 'wip_failed', data: { branch: 'ton/fix', error: 'not saved: .env', not_saved: ['.env'] } })).toBe(
      'ton/fix · not saved: .env'
    );
    expect(savedWorkDetail({ type: 'wip_failed', data: { branch: 'ton/fix', error: 'exit 128: no network' } })).toBe(
      'ton/fix · exit 128: no network'
    );
    expect(savedWorkDetail({ type: 'created', data: {} })).toBeUndefined();
  });
});

test('says whose shell somebody joined', () => {
  const base = { id: 1, sandboxId: 'sbx_1', type: 'shell_joined', at: '2026-12-26T08:00:00Z', actorKind: 'user', actorName: 'Bob' };
  expect(sandboxEventLine({ ...base, data: { opened_by: 'u-1', opened_by_name: 'Ada', pid: 42 } } as never, (r) => r)).toBe('opened by Ada');
  expect(sandboxEventLine({ ...base, data: { pid: 42 } } as never, (r) => r)).toBe('pid=42');
});

test('a saved-work line is not cut, other lines are', () => {
  const base = { id: 1, sandboxId: 'sbx_1', requestId: 'req_1', at: '2026-12-22T08:00:00Z', actorKind: 'policy' };
  const names = Array.from({ length: 12 }, (_, i) => `deploy/keys/server-${i}.pem`);
  const saved = sandboxEventLine({ ...base, type: 'wip_failed', data: { branch: 'ton/fix', not_saved: names } } as never, (r) => r);
  expect(saved).toEndWith('deploy/keys/server-11.pem');
  expect(sandboxEventLine({ ...base, type: 'created', data: { note: 'x'.repeat(200) } } as never, (r) => r).length).toBeLessThanOrEqual(70);
});
