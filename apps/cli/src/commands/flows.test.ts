import { describe, expect, test } from 'bun:test';
import type { Flow, FlowStep } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import { missingEndpoint } from '../../tests/unit/cloud-fixtures';
import { describeFlowEvent } from './flow-event-describe';
import { formatFlowLanes, formatFlowList, formatFlowShow, orderSteps, parseStepSpec } from './flows';

const BOT_ID = '22222222-2222-4222-8222-222222222222';
const THREAD_ID = '33333333-3333-4333-8333-333333333333';

let pos = 0;
const step = (key: string, after: string[], status: FlowStep['status'], extra: Partial<FlowStep> = {}): FlowStep => {
  pos += 1;
  return { id: key, key, title: key, position: pos, status, after, updatedAt: '2026-12-14T10:00:00Z', ...extra };
};

const FLOW: Flow = {
  id: 'flow-1',
  captainId: BOT_ID,
  code: 'FL-3',
  number: 3,
  title: 'Safari login fix',
  summary: 'Fix landed; cookies blocked on staging',
  request: { text: '修复 Safari 登录后丢失回跳地址', turnIndex: 4 },
  state: 'active',
  progress: { total: 5, done: 1, inProgress: 1, needsYou: 2, todo: 1 },
  steps: [
    step('repro', [], 'done', { title: 'Reproduce in Safari 18', thread: { id: 't1', code: 'TH-398', status: 'idle' } }),
    step('fix', ['repro'], 'in_progress', {
      title: 'Restore return URL',
      thread: { id: 't2', code: 'TH-402', status: 'running' },
      issue: { id: 'i1', code: 'TON-88', title: 'x', status: 'in_progress', subIssueCount: 3, subIssueDoneCount: 2 },
    }),
    step('cookies', ['repro'], 'needs_you', { title: 'Compare session cookies', note: 'Waiting on staging' }),
    step('private', ['repro'], 'needs_you', { title: 'Private browsing' }),
    step('land', ['fix', 'cookies', 'private'], 'todo', { title: 'Review & land', waiting: true }),
  ],
  createdAt: '2026-12-14T09:00:00Z',
  updatedAt: '2026-12-14T10:00:00Z',
  lastActivityAt: '2026-12-14T10:00:00Z',
};

describe('parseStepSpec', () => {
  test('key:title', () => {
    expect(parseStepSpec("repro:Reproduce in Safari 18")).toEqual({ key: 'repro', title: 'Reproduce in Safari 18', after: undefined });
  });
  test('key<preds:title', () => {
    expect(parseStepSpec('land<fix, cookies:Review & land')).toEqual({ key: 'land', title: 'Review & land', after: ['fix', 'cookies'] });
  });
  test('title only derives the key', () => {
    expect(parseStepSpec('Write the release notes')).toEqual({ key: 'write-the-release-notes', title: 'Write the release notes', after: undefined });
  });
  test('a colon in a sentence is not a key', () => {
    expect(parseStepSpec('Note: check Safari 17 too').key).toBe('note');
    expect(parseStepSpec('Check this: Safari 17 and 18').title).toBe('Check this: Safari 17 and 18');
  });
});

describe('rendering', () => {
  test('orderSteps puts predecessors first', () => {
    expect(orderSteps([...FLOW.steps].reverse()).map((s) => s.key)).toEqual(['repro', 'fix', 'cookies', 'private', 'land']);
  });

  test('lane graph forks after repro and joins at land', () => {
    const lines = formatFlowLanes(FLOW, false);
    const text = lines.join('\n');
    expect(text).toContain('├─┬─╮');
    expect(text).toContain('├─┴─╯');
    expect(text).toMatch(/◐ .*Restore return URL  in progress/);
    expect(text).toContain('[fix] TH-402 · TON-88 2/3');
    expect(text).toContain('[cookies] Waiting on staging');
    expect(text).toContain('[land] after fix, cookies, private');
  });

  test('an idle step says so after its note (TON-205)', () => {
    const idle = {
      ...FLOW,
      steps: FLOW.steps.map((s) =>
        s.key === 'cookies' ? { ...s, idle: { since: '2026-12-13T20:00:00Z' } } : s.key === 'fix' ? { ...s, idle: { since: '2026-12-14T09:00:00Z', released: true } } : s,
      ),
    };
    const text = formatFlowLanes(idle, false, new Date('2026-12-14T10:00:00Z')).join('\n');
    expect(text).toContain('[cookies] Waiting on staging · idle 14h');
    expect(text).toContain('· idle 1h, crew released');
  });

  test('a ready gate step and quiet crew say so (TON-350)', () => {
    const flow = {
      ...FLOW,
      steps: FLOW.steps.map((s) =>
        s.key === 'land'
          ? { ...s, status: 'todo' as const, waiting: false, ready: true, idle: { since: '2026-12-14T08:00:00Z' } }
          : s.key === 'fix'
            ? { ...s, idle: { since: '2026-12-14T07:00:00Z', quiet: true } }
            : s,
      ),
    };
    const text = formatFlowLanes(flow, false, new Date('2026-12-14T10:00:00Z')).join('\n');
    expect(text).toMatch(/Review & land\s+ready/);
    expect(text).toContain('ready 2h, everything before it finished');
    expect(text).toContain('idle 3h, crew finished its turn');
  });

  test('timeline lines for dropped pins and automatic closes (TON-350)', () => {
    const ev = { id: 'e', flowId: 'f', actorKind: 'system' as const, createdAt: '2026-12-14T10:00:00Z' };
    expect(describeFlowEvent({ ...ev, kind: 'step_unpinned', stepKey: 'fix', from: 'in_progress', to: 'TON-9 done' })).toBe(
      '[fix] TON-9 done closed: dropped the manual in_progress status',
    );
    expect(describeFlowEvent({ ...ev, kind: 'auto_closed', from: 'active', to: 'done' })).toBe('every step finished: closed the flow');
    expect(describeFlowEvent({ ...ev, kind: 'step_idle', stepKey: 'a', from: 'delivered' })).toBe('[a] idle: nudged the captain');
    expect(describeFlowEvent({ ...ev, kind: 'step_idle', stepKey: 'a', from: 'claimed' })).toBe('[a] idle: nudging the captain');
    expect(describeFlowEvent({ ...ev, kind: 'step_idle', stepKey: 'a' })).toBe('[a] idle: nudge sent or tried');
    expect(describeFlowEvent({ ...ev, kind: 'close_nudge', from: 'delivered' })).toBe('every step finished: asked the captain to close it');
    expect(describeFlowEvent({ ...ev, kind: 'step_idle', stepKey: '_close', from: 'delivered' })).toBe('[_close] idle: nudged the captain');
  });

  test('show prints the request, summary and progress', () => {
    const out = stripAnsi(formatFlowShow(FLOW, new Date('2026-12-14T10:05:00Z'), false));
    expect(out).toContain('Safari login fix  FL-3');
    expect(out).toContain('“修复 Safari 登录后丢失回跳地址” — owner');
    expect(out).toContain('1/5  2 needs you · 1 in progress');
  });

  test('list shows one line per flow', () => {
    const out = stripAnsi(formatFlowList([FLOW], new Date('2026-12-14T10:05:00Z'), false));
    expect(out).toMatch(/^FL-3 {2}▰+▱+ +1\/5 {2}Safari login fix {2}· 2 needs you · 1 in progress {2}5m/);
  });
});

describe('ton flows', () => {
  test('create sends the whole graph and the captain from env', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/flows') return { status: 201, body: FLOW };
        return { status: 404, body: { error: 'not_found', message: 'not found' } };
      },
      { env: { TON618_BOT_ID: BOT_ID, TON618_THREAD_ID: BOT_ID } }
    );
    const code = await runCli(
      [
        'node', 'ton', 'flows', 'create', 'Safari login fix',
        '--step', 'repro:Reproduce in Safari 18',
        '--step', 'fix<repro:Restore return URL',
        '--step', 'cookies<repro:Compare session cookies',
        '--step', 'land<fix,cookies:Review & land',
      ],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    const post = requests.find((r) => r.method === 'POST' && r.path === '/api/flows');
    expect(post?.body).toEqual({
      title: 'Safari login fix',
      captainId: BOT_ID,
      steps: [
        { key: 'repro', title: 'Reproduce in Safari 18' },
        { key: 'fix', title: 'Restore return URL', after: ['repro'] },
        { key: 'cookies', title: 'Compare session cookies', after: ['repro'] },
        { key: 'land', title: 'Review & land', after: ['fix', 'cookies'] },
      ],
    });
    expect(stripAnsi(output.stdout)).toContain('Drew FL-3');
  });

  test('step set maps flags to a patch and accepts a bare number', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'PATCH' && path === '/api/flows/FL-3/steps/cookies') return { body: FLOW };
      return { status: 404, body: { message: 'not found' } };
    }, { env: { TON618_THREAD_ID: THREAD_ID } });
    const code = await runCli(
      ['node', 'ton', 'flows', 'step', 'set', '3', 'cookies', '--status', 'blocked', '--note', 'Waiting on staging', '--thread', 'me', '--json'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ status: 'needs_you', note: 'Waiting on staging', thread: THREAD_ID });
  });

  test('step add with --after/--before', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/flows/FL-3/steps') return { status: 201, body: FLOW };
      return { status: 404, body: { message: 'not found' } };
    });
    expect(
      await runCli(['node', 'ton', 'flows', 'step', 'add', 'FL-3', 'private:Private browsing', '--after', 'repro', '--before', 'land', '--json'], '/repo', runtime)
    ).toBe(0);
    expect(requests.at(-1)?.body).toMatchObject({ key: 'private', title: 'Private browsing', after: ['repro'], before: ['land'] });
  });

  test('rejects an unknown status before calling the server', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: FLOW }));
    const code = await runCli(['node', 'ton', 'flows', 'step', 'set', 'FL-3', 'fix', '--status', 'paused'], '/repo', runtime);
    expect(code).not.toBe(0);
    expect(output.stderr).toContain('--status must be one of');
    expect(requests.length).toBe(0);
  });

  test('crew propose a change; the captain accepts it', async () => {
    const proposal = { id: 'abcdef12-0000-4000-8000-000000000000', flowId: 'flow-1', kind: 'split_step', summary: 'Split e2e', state: 'pending', fromKind: 'thread', createdAt: '2026-12-14T10:00:00Z' };
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/flows/FL-3/proposals') return { status: 201, body: proposal };
      if (method === 'POST' && path === '/api/flows/FL-3/proposals/abcdef12/accept') return { body: { ...proposal, state: 'accepted' } };
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'flows', 'propose', 'FL-3', 'Split e2e', '--detail', 'Firefox needs a shim', '--kind', 'split'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ summary: 'Split e2e', detail: 'Firefox needs a shim', kind: 'split' });
    expect(stripAnsi(output.stdout)).toContain('ton flows accept|decline FL-3 abcdef12');
    expect(await runCli(['node', 'ton', 'flows', 'accept', 'FL-3', 'abcdef12'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('Accepted: Split e2e');
  });

  test('older servers get an upgrade hint', async () => {
    const { runtime, output } = createTestRuntime(() => missingEndpoint(), {
      env: { TON618_BOT_ID: BOT_ID },
    });
    const code = await runCli(['node', 'ton', 'flows', 'list', '--captain', BOT_ID], '/repo', runtime);
    expect(code).not.toBe(0);
    expect(output.stderr).toContain('has no flows API');
  });
});
