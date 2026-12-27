import { describe, expect, test } from 'bun:test';
import type { Outcome, OutcomeDetail } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import {
  fmtBudgetShape,
  fmtValue,
  formatOutcomeLine,
  formatOutcomeShow,
  parseBudget,
  parseBudgetTiers,
  parseAfterSpecs,
  parseKind,
  parseTaskSpec,
  readingsInRange,
  sparkline,
} from './outcomes';

const BOT_ID = '22222222-2222-4222-8222-222222222222';

const OUTCOME: Outcome = {
  id: 'oc-1',
  code: 'OC-1',
  captainId: BOT_ID,
  captain: { id: BOT_ID, title: 'infra-bot' },
  title: 'Keep required CI under 5 minutes',
  metric: 'PR required-CI p90',
  unit: 'min',
  direction: 'lower',
  kind: 'one_time',
  baseline: 7.9,
  target: 5,
  current: 5.9,
  weekChange: -1,
  progress: 0.69,
  status: 'running',
  cadence: 'daily',
  budget: { oneTimeUsd: 240, recurringUsd: 8, recurringPeriod: 'monthly', totalUsd: 248, spentUsd: 131.4, leftUsd: 116.6, approved: true },
  tasks: [
    { key: 'cache-deps', title: 'Cache dependencies', effect: '-1.5 min', costUsd: 60, status: 'done' },
    { key: 'drop-checks', title: 'Drop redundant required checks', effect: '-0.8 min', costUsd: 40, status: 'in_progress' },
  ],
  readings: [],
  links: [{ kind: 'thread', id: 't5', code: 'TH-5', title: 'Cache dependencies in required CI', status: 'idle', costUsd: 48.2 }],
  createdAt: '2026-12-01T10:00:00Z',
  updatedAt: '2026-12-16T10:00:00Z',
};

const DETAIL: OutcomeDetail = {
  outcome: OUTCOME,
  readings: [
    { id: 'r1', value: 7.9, measuredAt: '2026-12-02T09:00:00Z' },
    { id: 'r2', value: 6.9, measuredAt: '2026-12-09T09:00:00Z' },
    { id: 'r3', value: 5.9, measuredAt: '2026-12-16T09:00:00Z', note: 'gh run list' },
  ],
  events: [
    { id: 'e1', kind: 'reading', actorKind: 'bot', actorName: 'infra-bot', data: { value: 5.9 }, createdAt: '2026-12-16T09:00:00Z' },
  ],
};

describe('parsing', () => {
  test('budget specs', () => {
    expect(parseBudget('240')).toEqual({ oneTimeUsd: 240, recurringUsd: undefined, recurringPeriod: undefined });
    expect(parseBudget('240+8/mo')).toEqual({ oneTimeUsd: 240, recurringUsd: 8, recurringPeriod: 'monthly' });
    expect(parseBudget('$120 + 20/wk')).toEqual({ oneTimeUsd: 120, recurringUsd: 20, recurringPeriod: 'weekly' });
    expect(() => parseBudget('lots')).toThrow();
  });
  test('budget tiers specs (TON-226)', () => {
    expect(parseBudgetTiers('15:Pilot wave,45:Full sweep:suggested,120:Sweep plus follow-up', undefined)).toEqual([
      { oneTimeUsd: 15, label: 'Pilot wave' },
      { oneTimeUsd: 45, label: 'Full sweep', suggested: true },
      { oneTimeUsd: 120, label: 'Sweep plus follow-up' },
    ]);
    expect(parseBudgetTiers(undefined, ['20:Pilot', '*60+8/mo:Full', '150:Extended'])).toEqual([
      { oneTimeUsd: 20, label: 'Pilot' },
      { oneTimeUsd: 60, recurringUsd: 8, recurringPeriod: 'monthly', label: 'Full', suggested: true },
      { oneTimeUsd: 150, label: 'Extended' },
    ]);
    expect(parseBudgetTiers('[{"oneTimeUsd":10,"label":"Small"},{"oneTimeUsd":30,"label":"Med","suggested":true}]', undefined)).toEqual([
      { oneTimeUsd: 10, label: 'Small' },
      { oneTimeUsd: 30, label: 'Med', suggested: true },
    ]);
    expect(() => parseBudgetTiers('10:A,20:B,30:C,40:D', undefined)).toThrow('at most 3 tiers');
  });
  test('goal kinds', () => {
    expect(parseKind('one-time')).toBe('one_time');
    expect(parseKind('one_time')).toBe('one_time');
    expect(parseKind('Ongoing')).toBe('ongoing');
    expect(parseKind(undefined)).toBeUndefined();
    expect(() => parseKind('weekly')).toThrow('--kind is one-time or ongoing');
  });
  test('task dependencies (TON-182)', () => {
    expect(parseTaskSpec('shard-e2e<cache-deps,drop-checks:Shard the e2e job:-1 min:25')).toEqual({
      key: 'shard-e2e', title: 'Shard the e2e job', effect: '-1 min', costUsd: 25, after: ['cache-deps', 'drop-checks'],
    });
    expect(parseAfterSpecs(['shard-e2e=cache-deps', 'shard-e2e=drop-checks']).get('shard-e2e')).toEqual(['cache-deps', 'drop-checks']);
    expect(() => parseAfterSpecs(['shard-e2e'])).toThrow('--after');
  });
  test('task specs', () => {
    expect(parseTaskSpec('cache-deps:Cache dependencies:-1.5 min:60')).toEqual({
      key: 'cache-deps', title: 'Cache dependencies', effect: '-1.5 min', costUsd: 60,
    });
    expect(parseTaskSpec('Shard the e2e job')).toEqual({ key: undefined, title: 'Shard the e2e job', effect: undefined, costUsd: undefined });
    expect(parseTaskSpec('Cache deps|-1.5 min|60')).toEqual({ key: undefined, title: 'Cache deps', effect: '-1.5 min', costUsd: 60 });
  });
});

describe('rendering', () => {
  test('values carry their unit', () => {
    expect(fmtValue(5.9, 'min')).toBe('5.9 min');
    expect(fmtValue(96, '%')).toBe('96%');
    expect(fmtValue(14, '')).toBe('14');
    expect(fmtValue(null, 'min')).toBe('–');
  });
  test('one line per outcome', () => {
    const line = stripAnsi(formatOutcomeLine(OUTCOME, false));
    expect(line).toContain('OC-1');
    expect(line).toContain('5.9 min → 5 min');
    expect(line).toContain('↓1 wk');
    expect(line).toContain('running · spent $131 of $248');
    expect(line).toContain('infra-bot');
  });
  test('show: history, budget, plan, work', () => {
    const out = stripAnsi(formatOutcomeShow(DETAIL, new Date('2026-12-16T10:00:00Z'), false, '30d'));
    expect(out).toContain('Keep required CI under 5 minutes  OC-1');
    expect(out).toContain('running · one-time · infra-bot · checks daily');
    expect(out).toContain('PR required-CI p90: 5.9 min  baseline 7.9 min · target 5 min (lower is better) · 69% of the way');
    expect(out).toContain('3 readings in 30d · ↓2 since 2026-12-02');
    expect(out).toContain('Budget: spent $131 of $248 · +$8/mo');
    expect(out).toContain('● Cache dependencies  -1.5 min  ~$60  [cache-deps]');
    expect(out).toContain('TH-5 Cache dependencies in required CI idle · $48');
  });
  test('pending approval and budget tiers always display recurring charges in list, show and approve', () => {
    expect(fmtBudgetShape(45, 800, 'weekly')).toBe('$45 + $800/wk');
    expect(fmtBudgetShape(45, 10, 'monthly')).toBe('$45 + $10/mo');
    expect(fmtBudgetShape(0, 20, 'monthly')).toBe('$20/mo');
    expect(fmtBudgetShape(45)).toBe('$45');

    const proposedWeekly: Outcome = {
      ...OUTCOME,
      status: 'proposed',
      budget: { oneTimeUsd: 0, totalUsd: 0, spentUsd: 0, leftUsd: 0, approved: false },
      pendingApproval: {
        id: 'req-wk',
        tiers: [
          { oneTimeUsd: 15, recurringUsd: 400, recurringPeriod: 'weekly', label: 'Pilot' },
          { oneTimeUsd: 45, recurringUsd: 800, recurringPeriod: 'weekly', label: 'Full', suggested: true },
          { oneTimeUsd: 120, recurringUsd: 10, recurringPeriod: 'monthly', label: 'Extended' },
        ],
        requestedAt: '2026-12-19T00:00:00Z',
      },
    };
    const listLine = stripAnsi(formatOutcomeLine(proposedWeekly, false));
    expect(listLine).toContain('awaiting approval ($45 + $800/wk suggested)');

    const showOut = stripAnsi(
      formatOutcomeShow({ outcome: proposedWeekly, readings: [], events: [] }, new Date('2026-12-19T10:00:00Z'), false, '30d')
    );
    expect(showOut).toContain('$15 + $400/wk Pilot');
    expect(showOut).toContain('$45 + $800/wk Full (suggested)');
    expect(showOut).toContain('$120 + $10/mo Extended');

    const recurringOnly: Outcome = {
      ...OUTCOME,
      status: 'proposed',
      budget: { oneTimeUsd: 0, totalUsd: 0, spentUsd: 0, leftUsd: 0, approved: false },
      pendingApproval: {
        id: 'req-rec',
        tiers: [
          { oneTimeUsd: 0, recurringUsd: 10, recurringPeriod: 'monthly', label: 'Pilot' },
          { oneTimeUsd: 0, recurringUsd: 20, recurringPeriod: 'monthly', label: 'Suggested', suggested: true },
          { oneTimeUsd: 0, recurringUsd: 40, recurringPeriod: 'monthly', label: 'Extended' },
        ],
        requestedAt: '2026-12-19T00:00:00Z',
      },
    };
    expect(stripAnsi(formatOutcomeLine(recurringOnly, false))).toContain('awaiting approval ($20/mo suggested)');
    const recShow = stripAnsi(
      formatOutcomeShow({ outcome: recurringOnly, readings: [], events: [] }, new Date('2026-12-19T10:00:00Z'), false, '30d')
    );
    expect(recShow).toContain('$10/mo Pilot · $20/mo Suggested (suggested) · $40/mo Extended');
    expect(recShow).not.toContain('$0 Pilot');
  });

  test('ranges and sparkline', () => {
    const now = new Date('2026-12-16T10:00:00Z');
    expect(readingsInRange(DETAIL.readings, '7d', now).map((r) => r.id)).toEqual(['r3']);
    expect(readingsInRange(DETAIL.readings, '14d', now).map((r) => r.id)).toEqual(['r2', 'r3']);
    expect(readingsInRange(DETAIL.readings, 'all', now)).toHaveLength(3);
    expect(() => readingsInRange(DETAIL.readings, 'week', now)).toThrow();
    expect(sparkline([7.9, 6.9, 5.9])).toBe('█▄▁');
  });
});

describe('ton outcomes', () => {
  test('propose sends the metric, baseline and suggested budget; says nothing is tracked yet', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/outcomes') return { status: 201, body: { ...OUTCOME, status: 'proposed', budget: { ...OUTCOME.budget, approved: false } } };
        return { status: 404, body: { message: 'not found' } };
      },
      { env: { TON618_BOT_ID: BOT_ID, TON618_THREAD_ID: BOT_ID } }
    );
    const code = await runCli(
      ['node', 'ton', 'outcomes', 'propose', '--metric', 'PR required-CI p90', '--unit', 'min', '--direction', 'lower',
        '--baseline', '7.9', '--target', '5', '--cadence', 'daily', '--budget', '240+8/mo', '--ai'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    const post = requests.find((r) => r.method === 'POST' && r.path === '/api/outcomes');
    expect(post?.body).toMatchObject({
      metric: 'PR required-CI p90', unit: 'min', direction: 'lower', baseline: 7.9, target: 5, cadence: 'daily',
      budgetOneTimeUsd: 240, budgetRecurringUsd: 8, budgetRecurringPeriod: 'monthly',
    });
    expect(stripAnsi(output.stdout)).toContain('Proposed OC-1: an Approve goal card is in the chat');
    expect(post?.body).not.toHaveProperty('kind'); // the server defaults to one-time
  });

  test('propose sends budget tiers, machine, models, proof and summary in one call; approve hits /approve (TON-226)', async () => {
    const { runtime, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/outcomes') return { status: 201, body: { ...OUTCOME, status: 'proposed', budget: { ...OUTCOME.budget, approved: false } } };
        if (method === 'POST' && path === '/api/outcomes/OC-1/approve') return { status: 200, body: OUTCOME };
        return { status: 404, body: { message: 'not found' } };
      },
      { env: { TON618_BOT_ID: BOT_ID, TON618_THREAD_ID: BOT_ID } }
    );
    expect(
      await runCli(
        [
          'node', 'ton', 'outcomes', 'propose',
          '--title', 'Tests for 6 untested Go packages',
          '--metric', 'Go packages with tests',
          '--unit', 'packages',
          '--direction', 'higher',
          '--baseline', '42',
          '--target', '48',
          '--summary', '6 packages lack tests; one crew thread per package.',
          '--budget-tiers', '15:Pilot wave,45:Full sweep:suggested,120:Sweep plus follow-up',
          '--machine', 'cloud:medium',
          '--models', 'Opus 5.5, Gemini 4 Neon',
          '--proof', 'go list ./... TestGoFiles non-empty and make test-go passes',
          '--ai',
        ],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests.find((r) => r.method === 'POST' && r.path === '/api/outcomes')?.body).toMatchObject({
      title: 'Tests for 6 untested Go packages',
      metric: 'Go packages with tests',
      baseline: 42,
      target: 48,
      summary: '6 packages lack tests; one crew thread per package.',
      machine: 'cloud:medium',
      models: 'Opus 5.5, Gemini 4 Neon',
      proof: 'go list ./... TestGoFiles non-empty and make test-go passes',
      budgetTiers: [
        { oneTimeUsd: 15, label: 'Pilot wave' },
        { oneTimeUsd: 45, label: 'Full sweep', suggested: true },
        { oneTimeUsd: 120, label: 'Sweep plus follow-up' },
      ],
    });
    expect(await runCli(['node', 'ton', 'outcomes', 'approve', 'OC-1', '--tier', '2', '--machine', 'cloud:large', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/outcomes/OC-1/approve',
      body: { tierIndex: 1, machine: 'cloud:large' },
    });
  });

  test('approve output displays both one-time and recurring charges (including recurring-only)', async () => {
    const approvedWeekly: Outcome = {
      ...OUTCOME,
      budget: { oneTimeUsd: 45, recurringUsd: 800, recurringPeriod: 'weekly', totalUsd: 845, spentUsd: 0, leftUsd: 845, approved: true },
    };
    const approvedRecOnly: Outcome = {
      ...OUTCOME,
      budget: { oneTimeUsd: 0, recurringUsd: 20, recurringPeriod: 'monthly', totalUsd: 20, spentUsd: 0, leftUsd: 20, approved: true },
    };
    let call = 0;
    const { runtime, output } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/outcomes/OC-1/approve') {
        call++;
        return { status: 200, body: call === 1 ? approvedWeekly : approvedRecOnly };
      }
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'outcomes', 'approve', 'OC-1', '--tier', '2', '--ai'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('Approved OC-1 ($45 + $800/wk)');
    expect(stripAnsi(output.stdout)).toContain('(+$800/wk)');

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'outcomes', 'approve', 'OC-1', '--ai'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('Approved OC-1 ($20/mo)');
    expect(stripAnsi(output.stdout)).toContain('(+$20/mo)');
  });

  test('--kind one-time|ongoing on propose and update', async () => {
    const { runtime, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/outcomes') return { status: 201, body: { ...OUTCOME, status: 'proposed', kind: 'ongoing' } };
        if (method === 'PATCH' && path === '/api/outcomes/OC-1') return { status: 200, body: { ...OUTCOME, kind: 'one_time' } };
        return { status: 404, body: { message: 'not found' } };
      },
      { env: { TON618_BOT_ID: BOT_ID, TON618_THREAD_ID: BOT_ID } }
    );
    expect(await runCli(['node', 'ton', 'outcomes', 'propose', '--metric', 'Flaky rate', '--unit', '%', '--direction', 'lower',
      '--target', '2', '--kind', 'ongoing', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.find((r) => r.method === 'POST' && r.path === '/api/outcomes')?.body).toMatchObject({ metric: 'Flaky rate', kind: 'ongoing' });
    expect(await runCli(['node', 'ton', 'outcomes', 'update', 'OC-1', '--kind', 'one-time', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ kind: 'one_time' });
    expect(await runCli(['node', 'ton', 'outcomes', 'propose', '--metric', 'x', '--kind', 'sometimes', '--ai'], '/repo', runtime)).not.toBe(0);
  });

  test('update and show say when a new proof waits for an approval', async () => {
    const waits = { ...OUTCOME, pendingProof: { id: 'pr-1', proof: 'p90 of the last 14 days', requestedAt: '2026-12-27T10:00:00Z' } };
    const run = async (body: unknown, ...args: string[]) => {
      const { runtime, output } = createTestRuntime(({ method, path }) => {
        if (method === 'PATCH' && path === '/api/outcomes/OC-1') return { status: 200, body };
        if (method === 'GET' && path === '/api/outcomes/OC-1') return { status: 200, body: { outcome: body, readings: [], events: [] } };
        return { status: 404, body: { message: 'not found' } };
      });
      expect(await runCli(['node', 'ton', 'outcomes', ...args, '--ai'], '/repo', runtime)).toBe(0);
      return stripAnsi(output.stdout);
    };
    const says = 'waits for an approval in the app: http://127.0.0.1:8618/captains/outcomes/OC-1.';
    expect(await run(waits, 'update', 'OC-1', '--proof', 'p90 of the last 14 days')).toContain(says);
    expect(await run(waits, 'update', 'OC-1', '--cadence', 'hourly')).not.toContain(says);
    expect(await run(OUTCOME, 'update', 'OC-1', '--proof', 'p90 of the last 14 days')).not.toContain(says);
    expect(await run(waits, 'show', 'OC-1')).toContain('Waiting for the owner: new proof: p90 of the last 14 days');
  });

  test('measure records a value with a note; a bare number is OC-n', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/outcomes/OC-1/readings') return { status: 201, body: { id: 'r9', value: 6.4, note: 'gh run list', measuredAt: '2026-12-16T10:00:00Z' } };
      return { status: 404, body: { message: 'not found' } };
    });
    const code = await runCli(['node', 'ton', 'outcomes', 'measure', '1', '6.4', '--note', 'gh run list', '--ai'], '/repo', runtime);
    expect(code).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ value: 6.4, note: 'gh run list' });
    expect(stripAnsi(output.stdout)).toContain('Recorded 6.4 on OC-1 (gh run list)');
  });

  test('set-tasks parses specs; propose-budget sends amounts', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'PUT' && path === '/api/outcomes/OC-1/tasks') return { body: OUTCOME };
      if (method === 'POST' && path === '/api/outcomes/OC-1/budget/request') return { body: { ...OUTCOME, status: 'awaiting_approval' } };
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'outcomes', 'set-tasks', 'OC-1', '--task', 'cache-deps:Cache dependencies:-1.5 min:60',
      '--task', 'drop-checks:Drop redundant required checks:-0.8 min:40', '--json'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ tasks: [
      { key: 'cache-deps', title: 'Cache dependencies', effect: '-1.5 min', costUsd: 60 },
      { key: 'drop-checks', title: 'Drop redundant required checks', effect: '-0.8 min', costUsd: 40 },
    ] });
    expect(await runCli(['node', 'ton', 'outcomes', 'propose-budget', 'OC-1', '--one-time', '240', '--recurring', '8',
      '--reason', 'two plan tasks', '--json'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ oneTimeUsd: 240, recurringUsd: 8, recurringPeriod: 'monthly', reason: 'two plan tasks' });
  });

  test('set-tasks sends dependencies from the key and from --after', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'PUT' && path === '/api/outcomes/OC-1/tasks') return { status: 200, body: OUTCOME };
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'outcomes', 'set-tasks', 'OC-1', '--task', 'cache-deps:Cache dependencies',
      '--task', 'drop-checks:Drop checks', '--task', 'shard-e2e<cache-deps:Shard e2e', '--after', 'shard-e2e=drop-checks', '--ai'], '/repo', runtime)).toBe(0);
    const body = requests.at(-1)?.body as { tasks: Array<{ key?: string; after?: string[] }> };
    expect(body.tasks.map((t) => [t.key, t.after ?? []])).toEqual([
      ['cache-deps', []], ['drop-checks', []], ['shard-e2e', ['cache-deps', 'drop-checks']],
    ]);
    expect(await runCli(['node', 'ton', 'outcomes', 'set-tasks', 'OC-1', '--task', 'a:A', '--after', 'zz=a', '--ai'], '/repo', runtime)).not.toBe(0);
  });

  test('complete sends the acceptance report and evidence', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/outcomes/OC-1/complete') {
        return { body: { ...OUTCOME, status: 'met_monitoring', pendingCompletion: { summary: 'p90 4.8 min', at: '2026-12-16T10:00:00Z' } } };
      }
      return { status: 404, body: { message: 'not found' } };
    });
    const code = await runCli(['node', 'ton', 'outcomes', 'complete', 'OC-1', '--report', 'p90 4.8 min for 7 days',
      '--evidence', 'https://ci.example/run/1', '--ai'], '/repo', runtime);
    expect(code).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ summary: 'p90 4.8 min for 7 days', evidence: ['https://ci.example/run/1'] });
    expect(stripAnsi(output.stdout)).toContain('Completion card sent for OC-1; the owner confirms it.');
  });

  test('list passes filters and prints one line each', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/outcomes') return { body: [OUTCOME] };
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'outcomes', 'list', '--status', 'budget', '--mine', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.query).toContain('status=paused_budget');
    expect(requests.at(-1)?.query).toContain('startedBy=mine');
    // `paused` is the owner's manual pause (its own status since review #1).
    expect(await runCli(['node', 'ton', 'outcomes', 'list', '--status', 'paused', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.query).toContain('status=paused');
    expect(requests.at(-1)?.query).not.toContain('paused_budget');
    expect(stripAnsi(output.stdout)).toContain('OC-1');
  });

  test('ton outcomes lists multiple open outcomes on the same captain (TON-336)', async () => {
    const second: Outcome = {
      ...OUTCOME,
      id: 'oc-2',
      code: 'OC-2',
      title: 'Clear review queue',
      metric: 'Open in_review issues',
      unit: '',
      current: 12,
      target: 5,
      status: 'paused_budget',
      budget: { oneTimeUsd: 15, totalUsd: 15, spentUsd: 15.5, leftUsd: 0, approved: true },
    };
    const { runtime, output } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/outcomes') return { body: [OUTCOME, second] };
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'outcomes', '--ai'], '/repo', runtime)).toBe(0);
    const plain = stripAnsi(output.stdout);
    expect(plain).toContain('OC-1');
    expect(plain).toContain('PR required-CI p90');
    expect(plain).toContain('OC-2');
    expect(plain).toContain('Open in_review issues');
    expect(plain).toContain('paused · budget');
  });

  test('a refused decision surfaces the server message', async () => {
    const { runtime, output } = createTestRuntime(() => ({
      status: 403, body: { code: 'forbidden', message: "agents can't decide on outcomes; the owner confirms on the card" },
    }));
    const code = await runCli(['node', 'ton', 'outcomes', 'track', 'OC-1', '--ai'], '/repo', runtime);
    expect(code).not.toBe(0);
    expect(stripAnsi(output.stderr + output.stdout)).toContain("agents can't decide on outcomes");
  });

  test('readings --edit and --delete reject ambiguous prefixes and require confirmation / --yes on delete (TON-308)', async () => {
    const detailWithSharedPrefix: OutcomeDetail = {
      ...DETAIL,
      readings: [
        { id: 'abc11111-0000-4000-8000-000000000001', value: 7.9, measuredAt: '2026-12-02T09:00:00Z' },
        { id: 'abc12222-0000-4000-8000-000000000002', value: 6.9, measuredAt: '2026-12-09T09:00:00Z' },
        { id: 'def99999-0000-4000-8000-000000000003', value: 5.9, measuredAt: '2026-12-16T09:00:00Z' },
      ],
    };

    const handler = ({ method, path }: { method: string; path: string }) => {
      if (method === 'GET' && path === '/api/outcomes/OC-1') {
        return { status: 200, body: detailWithSharedPrefix };
      }
      if (
        (method === 'PATCH' || method === 'DELETE') &&
        path.startsWith('/api/outcomes/oc-1/readings/')
      ) {
        return { status: 200, body: { ok: true } };
      }
      return { status: 404, body: { message: 'not found' } };
    };

    const mutated = (reqs: Array<{ method: string }>) =>
      reqs.some((r) => r.method === 'PATCH' || r.method === 'DELETE');

    // Ambiguous prefix fails on both --edit and --delete without calling PATCH/DELETE.
    {
      const { runtime, output, requests } = createTestRuntime(handler);
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--edit', 'abc1', '6.1', '--ai'], '/repo', runtime);
      expect(code).not.toBe(0);
      expect(stripAnsi(output.stderr + output.stdout)).toContain('Ambiguous reading "abc1"');
      expect(mutated(requests)).toBe(false);
    }
    {
      const { runtime, output, requests } = createTestRuntime(handler);
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--delete', 'abc1', '--yes', '--ai'], '/repo', runtime);
      expect(code).not.toBe(0);
      expect(stripAnsi(output.stderr + output.stdout)).toContain('Ambiguous reading "abc1"');
      expect(mutated(requests)).toBe(false);
    }

    // Passing both --edit and --delete is rejected.
    {
      const { runtime, output, requests } = createTestRuntime(handler);
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--edit', 'def9', '6.0', '--delete', 'def9', '--yes', '--ai'], '/repo', runtime);
      expect(code).not.toBe(0);
      expect(stripAnsi(output.stderr + output.stdout)).toContain('not both');
      expect(mutated(requests)).toBe(false);
    }

    // Unique prefix succeeds on --edit.
    {
      const { runtime, output, requests } = createTestRuntime(handler);
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--edit', 'abc12', '6.5', '--note', 'fixed', '--ai'], '/repo', runtime);
      expect(code).toBe(0);
      expect(requests.at(-1)).toMatchObject({
        method: 'PATCH',
        path: '/api/outcomes/oc-1/readings/abc12222-0000-4000-8000-000000000002',
        body: { value: 6.5, note: 'fixed' },
      });
      expect(stripAnsi(output.stdout)).toContain('Edited reading abc12222');
    }

    // --delete refuses without --yes in non-interactive / --ai mode.
    {
      const { runtime, output, requests } = createTestRuntime(handler);
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--delete', 'def9', '--ai'], '/repo', runtime);
      expect(code).not.toBe(0);
      expect(stripAnsi(output.stderr + output.stdout)).toContain('--yes');
      expect(mutated(requests)).toBe(false);
    }

    // --delete with --yes succeeds in --ai mode.
    {
      const { runtime, output, requests } = createTestRuntime(handler);
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--delete', 'def9', '--yes', '--ai'], '/repo', runtime);
      expect(code).toBe(0);
      expect(requests.at(-1)).toMatchObject({
        method: 'DELETE',
        path: '/api/outcomes/oc-1/readings/def99999-0000-4000-8000-000000000003',
      });
      expect(stripAnsi(output.stdout)).toContain('Deleted reading def99999');
    }

    // Interactive TTY prompts confirmDestructive: decline cancels, accept deletes.
    {
      let asked = '';
      const { runtime, requests } = createTestRuntime(handler, {
        isTTY: true,
        confirm: async (q) => {
          asked = q;
          return false;
        },
      });
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--delete', 'def9'], '/repo', runtime);
      expect(code).not.toBe(0);
      expect(asked).toContain('Delete reading def99999 on OC-1');
      expect(mutated(requests)).toBe(false);
    }
    {
      const { runtime, requests } = createTestRuntime(handler, {
        isTTY: true,
        confirm: async () => true,
      });
      const code = await runCli(['node', 'ton', 'outcomes', 'readings', 'OC-1', '--delete', 'def9'], '/repo', runtime);
      expect(code).toBe(0);
      expect(requests.at(-1)).toMatchObject({
        method: 'DELETE',
        path: '/api/outcomes/oc-1/readings/def99999-0000-4000-8000-000000000003',
      });
    }
  });
});
