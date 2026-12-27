import { describe, expect, test } from 'bun:test';
import type { Automation, AutomationRun, ThreadWakeup } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import { everyToCron, formatAutomationList, formatRunLine, parseDuration, parseWhen } from './automations';

const BOT_ID = '22222222-2222-4222-8222-222222222222';
const THREAD_ID = '33333333-3333-4333-8333-333333333333';
const AID = 'aa98cc70-4786-44ef-bd5e-efff3648fcc2';
const NOW = new Date('2026-12-16T12:00:00Z');

const AUTO: Automation = {
  id: AID,
  name: 'Daily PR sweep',
  instructions: 'Sweep open PRs',
  targetKind: 'captain',
  captainId: BOT_ID,
  captainTitle: 'ton618',
  threadMode: 'single',
  runAs: { userId: 'u-1', name: 'Owner' },
  enabled: true,
  maxRunsPerDay: 2,
  triggers: [{ id: 't1', kind: 'schedule', cron: '0 9 * * 1-5', timezone: 'Asia/Shanghai', summary: 'Weekdays at 9:00 AM Asia/Shanghai', position: 0 }],
  whenSummary: 'Weekdays at 9:00 AM Asia/Shanghai',
  nextRunAt: '2026-12-17T01:00:00Z',
  runs30d: 19,
  costUsd30d: 6.18,
  createdAt: '2026-12-16T10:00:00Z',
  updatedAt: '2026-12-16T10:00:00Z',
  canEdit: true,
};

describe('schedule flags', () => {
  test('--every presets compile to cron', () => {
    expect(everyToCron('weekday', '09:00', undefined)).toBe('0 9 * * 1-5');
    expect(everyToCron('day', '9:30pm', undefined)).toBe('30 21 * * *');
    expect(everyToCron('week', '10:30', 'fri')).toBe('30 10 * * 5');
    expect(everyToCron('hour', ':15', undefined)).toBe('15 * * * *');
    expect(() => everyToCron('minute', '09:00', undefined)).toThrow();
  });

  test('durations', () => {
    expect(parseDuration('2h')).toBe(7_200_000);
    expect(parseDuration('1h30m')).toBe(5_400_000);
    expect(parseDuration('1d')).toBe(86_400_000);
    expect(() => parseDuration('soon')).toThrow();
    // Long unit names (review #11).
    expect(parseDuration('30min')).toBe(1_800_000);
    expect(parseDuration('45mins')).toBe(2_700_000);
    expect(parseDuration('2hours')).toBe(7_200_000);
    expect(parseDuration('1day')).toBe(86_400_000);
    expect(parseDuration('90secs')).toBe(90_000);
    expect(parseDuration('1hour30minutes')).toBe(5_400_000);
    expect(parseDuration('1week')).toBe(604_800_000);
    expect(() => parseDuration('2hx')).toThrow();
  });

  test('HH:MM is the next such time in the zone (today, else tomorrow)', () => {
    // 12:00Z = 20:00 in Shanghai: 21:00 is today, 09:00 is tomorrow.
    expect(parseWhen('21:00', 'Asia/Shanghai', NOW).toISOString()).toBe('2026-12-16T13:00:00.000Z');
    expect(parseWhen('09:00', 'Asia/Shanghai', NOW).toISOString()).toBe('2026-12-17T01:00:00.000Z');
    expect(parseWhen('2026-12-20T09:00', 'America/New_York', NOW).toISOString()).toBe('2026-12-20T14:00:00.000Z');
    expect(parseWhen('2026-12-20T09:00:00Z', 'Asia/Shanghai', NOW).toISOString()).toBe('2026-12-20T09:00:00.000Z');
  });
});

describe('rendering', () => {
  test('list shows schedule, state and next run', () => {
    const out = stripAnsi(formatAutomationList([AUTO, { ...AUTO, id: 'b', name: 'Release notes', enabled: false, approval: 'pending', nextRunAt: undefined }], NOW, false));
    expect(out).toContain('aa98cc70  Daily PR sweep  on');
    expect(out).toContain('Weekdays at 9:00 AM Asia/Shanghai · @ton618 · next in 13h 0m · 19 runs/30d $6.18');
    expect(out).toContain('Release notes  needs approval');
  });

  test('run lines show skipped reasons and folded runs', () => {
    const skipped: AutomationRun = { id: 'r1', automationId: AID, triggerKind: 'manual', status: 'skipped', reason: 'Daily cap of 2 runs reached', costUsd: 0, createdAt: '2026-12-16T11:00:00Z' };
    const folded: AutomationRun = { id: 'r2', automationId: AID, triggerKind: 'schedule', status: 'done', folded: 3, threadCode: 'TH-1', costUsd: 0.51, createdAt: '2026-12-10T01:00:00Z' };
    expect(formatRunLine(skipped, NOW, false)).toContain('○ skipped  manual — Daily cap of 2 runs reached');
    expect(formatRunLine(folded, NOW, false)).toContain('● done  schedule · 3 missed runs folded · TH-1 · $0.51');
  });
});

describe('ton automations', () => {
  test('create from inside a captain: --every compiles, captain defaults to $TON618_BOT_ID, idempotency key sent', async () => {
    const { runtime, output, requests } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'POST' && path === '/api/automations') return { status: 201, body: { ...AUTO, approval: 'pending', enabled: false } };
        return { status: 404, body: { message: 'not found' } };
      },
      { env: { TON618_BOT_ID: BOT_ID, TON618_THREAD_ID: BOT_ID }, now: () => NOW }
    );
    const code = await runCli(
      ['node', 'ton', 'automations', 'create', '--name', 'Daily PR sweep', '--instructions', 'Sweep open PRs', '--every', 'weekday', '--at', '09:00', '--tz', 'Asia/Shanghai', '--mode', 'single', '--max-per-day', '2', '--run-when', 'there are open PRs'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    const req = requests.find((r) => r.method === 'POST' && r.path === '/api/automations')!;
    expect(req.body).toMatchObject({
      name: 'Daily PR sweep',
      targetKind: 'captain',
      captainId: BOT_ID,
      threadMode: 'single',
      maxRunsPerDay: 2,
      preflight: 'there are open PRs',
      triggers: [{ kind: 'schedule', cron: '0 9 * * 1-5', timezone: 'Asia/Shanghai' }],
    });
    expect(stripAnsi(output.stdout)).toContain(`off until somebody approves it in the app: http://127.0.0.1:8618/automations/${AID}`);
  });

  test('idempotency key covers the whole request (review #9)', async () => {
    const keys: string[] = [];
    const { runtime } = createTestRuntime(
      ({ method, path, headers }) => {
        if (method === 'POST' && path === '/api/automations') {
          keys.push(headers.get('Idempotency-Key') ?? '');
          return { status: 201, body: AUTO };
        }
        return { status: 404, body: { message: 'not found' } };
      },
      { env: { TON618_BOT_ID: BOT_ID }, now: () => NOW }
    );
    const base = ['node', 'ton', 'automations', 'create', '--name', 'Same name', '--every', 'day', '--at', '09:00', '--tz', 'UTC'];
    await runCli([...base, '--instructions', 'first'], '/repo', runtime);
    await runCli([...base, '--instructions', 'first'], '/repo', runtime);
    await runCli([...base, '--instructions', 'second'], '/repo', runtime);
    expect(keys[0]).toMatch(/^cli-[0-9a-f]{64}$/);
    expect(keys[1]).toBe(keys[0]);
    expect(keys[2]).not.toBe(keys[0]);
  });

  test('wake in accepts long unit names', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === `/api/threads/${THREAD_ID}/wakeups`) return { status: 201, body: { id: 'w', threadId: THREAD_ID, fireAt: '2026-12-16T12:30:00Z', message: 'x', source: 'timer', status: 'pending', createdAt: NOW.toISOString() } };
      return { status: 404, body: { message: 'not found' } };
    }, { env: { TON618_THREAD_ID: THREAD_ID }, now: () => NOW });
    expect(await runCli(['node', 'ton', 'wake', 'in', '30min', '--message', 'x'], '/repo', runtime)).toBe(0);
    expect((requests.at(-1)?.body as { fireAt: string }).fireAt).toBe('2026-12-16T12:30:00Z');
    expect(await runCli(['node', 'ton', 'wake', 'in', '2hours', '--message', 'x'], '/repo', runtime)).toBe(0);
    expect((requests.at(-1)?.body as { fireAt: string }).fireAt).toBe('2026-12-16T14:00:00Z');
  });

  test('create needs a schedule unless --manual-only', async () => {
    const { runtime, output } = createTestRuntime(() => ({ status: 201, body: AUTO }), { env: { TON618_BOT_ID: BOT_ID }, now: () => NOW });
    const code = await runCli(['node', 'ton', 'automations', 'create', '--name', 'x', '--instructions', 'y'], '/repo', runtime);
    expect(code).not.toBe(0);
    expect(output.stderr + output.stdout).toContain('Add a schedule');
  });

  test('list, run, disable and runs resolve an id prefix', async () => {
    const run: AutomationRun = { id: 'run-1', automationId: AID, triggerKind: 'manual', status: 'running', threadCode: 'TH-1', costUsd: 0, createdAt: NOW.toISOString() };
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/automations') return { body: [AUTO] };
      if (method === 'POST' && path === `/api/automations/${AID}/run`) return { status: 202, body: run };
      if (method === 'PATCH' && path === `/api/automations/${AID}`) return { body: { ...AUTO, enabled: false } };
      if (method === 'GET' && path === `/api/automations/${AID}/runs`) return { body: [run] };
      return { status: 404, body: { message: 'not found' } };
    }, { now: () => NOW });
    expect(await runCli(['node', 'ton', 'automations', 'run', 'aa98'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('Run started in TH-1');
    expect(await runCli(['node', 'ton', 'automations', 'disable', 'aa98'], '/repo', runtime)).toBe(0);
    expect(requests.find((r) => r.method === 'PATCH')?.body).toEqual({ enabled: false });
    expect(await runCli(['node', 'ton', 'automations', 'runs', 'aa98', '--json'], '/repo', runtime)).toBe(0);
  });

  test('delete refuses without --yes in --ai, --json, and non-TTY modes (TON-299)', async () => {
    const modes: Array<{ name: string; extraArgs: string[]; isTTY: boolean }> = [
      { name: '--ai', extraArgs: ['--ai'], isTTY: true },
      { name: '--json', extraArgs: ['--json'], isTTY: true },
      { name: 'non-TTY', extraArgs: [], isTTY: false },
    ];
    for (const mode of modes) {
      const { runtime, output, requests } = createTestRuntime(
        ({ method, path }) => {
          if (method === 'DELETE' && path === `/api/automations/${AID}`) return { status: 204, body: null };
          return { status: 404, body: { message: 'not found' } };
        },
        { isTTY: mode.isTTY, now: () => NOW }
      );
      const code = await runCli(['node', 'ton', 'automations', 'delete', AID, ...mode.extraArgs], '/repo', runtime);
      expect(code).not.toBe(0);
      expect(output.stderr + output.stdout).toContain('--yes');
      expect(requests.filter((r) => r.method === 'DELETE')).toHaveLength(0);
    }
  });

  test('delete succeeds with --yes or -y in non-interactive modes and prompts in TTY (TON-299)', async () => {
    for (const flag of ['--yes', '-y']) {
      const { runtime, output, requests } = createTestRuntime(
        ({ method, path }) => {
          if (method === 'DELETE' && path === `/api/automations/${AID}`) return { status: 204, body: null };
          return { status: 404, body: { message: 'not found' } };
        },
        { isTTY: false, now: () => NOW }
      );
      const code = await runCli(['node', 'ton', 'automations', 'delete', AID, '--ai', flag], '/repo', runtime);
      expect(code).toBe(0);
      expect(requests.filter((r) => r.method === 'DELETE')).toHaveLength(1);
      expect(stripAnsi(output.stdout)).toContain(`Deleted ${AID.slice(0, 8)}.`);
    }

    // Interactive TTY: cancel aborts without sending DELETE; confirm proceeds.
    let prompted = '';
    const cancelHarness = createTestRuntime(
      ({ method, path }) => {
        if (method === 'DELETE' && path === `/api/automations/${AID}`) return { status: 204, body: null };
        return { status: 404, body: { message: 'not found' } };
      },
      {
        isTTY: true,
        now: () => NOW,
        confirm: async (msg) => {
          prompted = msg;
          return false;
        },
      }
    );
    expect(await runCli(['node', 'ton', 'automations', 'delete', AID], '/repo', cancelHarness.runtime)).not.toBe(0);
    expect(prompted).toContain(AID.slice(0, 8));
    expect(cancelHarness.requests.filter((r) => r.method === 'DELETE')).toHaveLength(0);

    const okHarness = createTestRuntime(
      ({ method, path }) => {
        if (method === 'DELETE' && path === `/api/automations/${AID}`) return { status: 204, body: null };
        return { status: 404, body: { message: 'not found' } };
      },
      { isTTY: true, now: () => NOW, confirm: async () => true }
    );
    expect(await runCli(['node', 'ton', 'automations', 'delete', AID], '/repo', okHarness.runtime)).toBe(0);
    expect(okHarness.requests.filter((r) => r.method === 'DELETE')).toHaveLength(1);
  });
});

describe('ton wake', () => {
  const WAKE: ThreadWakeup = {
    id: 'w-1111',
    threadId: THREAD_ID,
    threadCode: 'TH-9',
    fireAt: '2026-12-16T14:00:00Z',
    message: 'Check the deploy',
    source: 'timer',
    status: 'pending',
    createdAt: NOW.toISOString(),
  };

  test('in 2h targets the current thread', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === `/api/threads/${THREAD_ID}/wakeups`) return { status: 201, body: WAKE };
      return { status: 404, body: { message: 'not found' } };
    }, { env: { TON618_THREAD_ID: THREAD_ID }, now: () => NOW });
    expect(await runCli(['node', 'ton', 'wake', 'in', '2h', '--message', 'Check the deploy'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ fireAt: '2026-12-16T14:00:00Z', message: 'Check the deploy' });
    expect(stripAnsi(output.stdout)).toContain('Wake-up set for 2026-12-16T14:00:00Z (in 2h 0m) on TH-9');
  });

  test('refuses more than 7 days and less than a minute, and needs a message', async () => {
    const { runtime, output } = createTestRuntime(() => ({ status: 201, body: WAKE }), { env: { TON618_THREAD_ID: THREAD_ID }, now: () => NOW });
    expect(await runCli(['node', 'ton', 'wake', 'in', '8d', '--message', 'x'], '/repo', runtime)).not.toBe(0);
    expect(output.stderr + output.stdout).toContain('at most 7 days');
    expect(await runCli(['node', 'ton', 'wake', 'in', '30s', '--message', 'x'], '/repo', runtime)).not.toBe(0);
    expect(await runCli(['node', 'ton', 'wake', 'in', '2h'], '/repo', runtime)).not.toBe(0);
  });

  test('at HH:MM uses --tz; list and cancel', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === `/api/threads/${THREAD_ID}/wakeups`) return { status: 201, body: WAKE };
      if (method === 'GET' && path === '/api/wakeups') return { body: [WAKE] };
      if (method === 'DELETE' && path === '/api/wakeups/w-1111') return { status: 204, body: null };
      return { status: 404, body: { message: 'not found' } };
    }, { env: { TON618_THREAD_ID: THREAD_ID }, now: () => NOW });
    expect(await runCli(['node', 'ton', 'wake', 'at', '09:00', '--tz', 'Asia/Shanghai', '--message', 'Standup'], '/repo', runtime)).toBe(0);
    expect((requests.at(-1)?.body as { fireAt: string }).fireAt).toBe('2026-12-17T01:00:00Z');
    expect(await runCli(['node', 'ton', 'wake', 'list'], '/repo', runtime)).toBe(0);
    expect(stripAnsi(output.stdout)).toContain('w-1111  TH-9  in 2h 0m');
    expect(await runCli(['node', 'ton', 'wake', 'cancel', 'w-1111'], '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.method).toBe('DELETE');
  });
});
