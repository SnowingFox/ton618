import { describe, expect, test } from 'bun:test';
import type { Outcome, OutcomeDetail } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import {
  fmtValue,
  formatDefinition,
  formatOutcomeLine,
  formatOutcomeShow,
  parseBudget,
  parseAfterSpecs,
  parseDefinition,
  parseReadingWindow,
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
  test('definition and window flags (TON-192)', () => {
    expect(parseDefinition({})).toBeUndefined();
    expect(parseDefinition({ stat: 'P90', window: '14d', population: 'merged MRs', minN: '100' })).toEqual({
      statistic: 'p90', window: '14d', population: 'merged MRs', source: undefined, command: undefined, minSample: 100,
    });
    expect(() => parseDefinition({ window: '14d', source: 'x' })).toThrow('--stat is required');
    expect(() => parseDefinition({ stat: 'p42', window: '14d', source: 'x' })).toThrow('--stat p42');
    expect(() => parseDefinition({ stat: 'p90', source: 'x' })).toThrow('--window is required');
    expect(() => parseDefinition({ stat: 'p90', window: '14d' })).toThrow('--population');
    expect(parseReadingWindow({ days: '14', n: '360' })).toEqual({ windowDays: 14, sampleSize: 360 });
    expect(parseReadingWindow({ windowStart: '2026-12-03', windowEnd: '2026-12-17' })).toEqual({ windowStart: '2026-12-03', windowEnd: '2026-12-17' });
    expect(() => parseReadingWindow({ windowEnd: '2026-12-17' })).toThrow('--window-end needs --window-start');
    expect(formatDefinition({ statistic: 'count', window: { kind: 'calendar', period: 'week' }, population: 'P1 bugs' })).toBe('count · calendar week · P1 bugs');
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
  test('show: the definition line; off-definition readings stay off the sparkline', () => {
    const d: OutcomeDetail = {
      ...DETAIL,
      outcome: { ...OUTCOME, definitionVersion: 1, definition: { statistic: 'p90', window: { kind: 'rolling', days: 14 }, population: 'required runs', minSample: 50 } },
      readings: [...DETAIL.readings, { id: 'r4', value: 1, measuredAt: '2026-12-16T09:30:00Z', conformance: 'off', offReason: 'n=5 is below the minimum of 50' }],
    };
    const out = stripAnsi(formatOutcomeShow(d, new Date('2026-12-16T10:00:00Z'), false, '30d'));
    expect(out).toContain('Measured as (v1): p90 · rolling 14 days · required runs · n ≥ 50');
    expect(out).toContain('1 off-definition reading kept off the chart');
    expect(out).toContain('3 readings in 30d');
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
    expect(stripAnsi(output.stdout)).toContain('Proposed OC-1: a Track goal / Dismiss card is in the chat');
    expect(post?.body).not.toHaveProperty('kind'); // the server defaults to one-time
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

  test('propose sends how it is measured and the baseline window (TON-192)', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/outcomes') {
          return { status: 201, body: { ...OUTCOME, status: 'proposed', definition: { statistic: 'p90', window: { kind: 'rolling', days: 14 }, population: 'merged MRs', minSample: 100, source: 'GitLab CI' }, definitionVersion: 1 } };
        }
        return { status: 404, body: { message: 'not found' } };
      },
      { env: { TON618_BOT_ID: BOT_ID, TON618_THREAD_ID: BOT_ID } }
    );
    expect(await runCli(['node', 'ton', 'outcomes', 'propose', '--metric', 'MR CI p90', '--unit', 's', '--direction', 'lower',
      '--stat', 'p90', '--window', '14d', '--population', 'merged MRs', '--source', 'GitLab CI', '--command', 'python measure_ci_wall.py --days 14',
      '--min-n', '100', '--baseline', '366', '--days', '14', '--n', '339', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toMatchObject({
      definition: { statistic: 'p90', window: '14d', population: 'merged MRs', source: 'GitLab CI', command: 'python measure_ci_wall.py --days 14', minSample: 100 },
      baselineWindow: { windowDays: 14, sampleSize: 339 },
    });
    expect(stripAnsi(output.stdout)).toContain('Measured as: p90 · rolling 14 days · merged MRs · n ≥ 100 · source: GitLab CI');
  });

  test('measure sends the window and sample; an off-definition reading says why (TON-192)', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/outcomes/OC-1/readings') {
        return { status: 201, body: { id: 'r9', value: 302, measuredAt: '2026-12-16T18:16:00Z', conformance: 'off', offReason: 'window was 1 day, the definition is rolling 14 days (±10%); n=32 is below the minimum of 100', definitionVersion: 1 } };
      }
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'outcomes', 'measure', 'OC-1', '302', '--days', '1', '--n', '32', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ value: 302, windowDays: 1, sampleSize: 32 });
    const out = stripAnsi(output.stdout);
    expect(out).toContain('Recorded 302 on OC-1 as OFF-DEFINITION: window was 1 day');
    expect(out).toContain("doesn't move the status");
    expect(await runCli(['node', 'ton', 'outcomes', 'measure', 'OC-1', '302', '--days', '14', '--window-start', '2026-12-03', '--ai'], '/repo', runtime)).not.toBe(0);
  });

  test('update --stat/--window proposes a definition change; decide-definition decides it', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'PATCH' && path === '/api/outcomes/OC-1') {
        return { body: { ...OUTCOME, definitionVersion: 1, pendingDefinition: { requestId: 'rq', definition: { statistic: 'p90', window: { kind: 'rolling', days: 7 }, source: 'GitLab CI' }, requestedAt: '2026-12-17T10:00:00Z' } } };
      }
      if (method === 'POST' && path === '/api/outcomes/OC-1/definition/decide') return { body: { ...OUTCOME, definitionVersion: 2 } };
      return { status: 404, body: { message: 'not found' } };
    });
    expect(await runCli(['node', 'ton', 'outcomes', 'update', 'OC-1', '--stat', 'p90', '--window', '7d', '--source', 'GitLab CI', '--reason', 'post-!2672 only'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ definition: { statistic: 'p90', window: '7d', source: 'GitLab CI' }, definitionReason: 'post-!2672 only' });
    expect(stripAnsi(output.stdout)).toContain('Definition change sent for OC-1; the owner approves it on a card.');
    expect(await runCli(['node', 'ton', 'outcomes', 'decide-definition', 'OC-1', '--approve', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ approve: true });
    expect(await runCli(['node', 'ton', 'outcomes', 'decide-definition', 'OC-1', '--ai'], '/repo', runtime)).not.toBe(0);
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

  test('a refused decision surfaces the server message', async () => {
    const { runtime, output } = createTestRuntime(() => ({
      status: 403, body: { code: 'forbidden', message: "agents can't decide on outcomes; the owner confirms on the card" },
    }));
    const code = await runCli(['node', 'ton', 'outcomes', 'track', 'OC-1', '--ai'], '/repo', runtime);
    expect(code).not.toBe(0);
    expect(stripAnsi(output.stderr + output.stdout)).toContain("agents can't decide on outcomes");
  });
});
