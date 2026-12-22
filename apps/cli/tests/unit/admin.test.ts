import { describe, expect, test } from 'bun:test';
import type { AdminOverview, AdminTrace } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { buildSpanTree, formatTraceWaterfall } from '../../src/commands/admin';
import { ALL_MACHINES, MACHINE_A, apiError, missingEndpoint, plain, ton } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const TURN = 'turn-7c1e0000';

/** Query params as an object, so assertions don't depend on the client's serialization order. */
const queryParams = (query: string | undefined) => Object.fromEntries(new URLSearchParams(query ?? ''));

const overview: AdminOverview = {
  range: '7d',
  machines: { total: 3, byStatus: { sleeping: 1, active: 1, idle: 1 }, awakeMemoryGb: 12, memoryCapGb: 64 },
  runs: {
    total: 120,
    completed: 110,
    failed: 6,
    cancelled: 4,
    successRate: 0.9167,
    durationMs: { p50: 45_000, p95: 320_000, p99: 900_000, count: 120 },
  },
  coldStartMs: { p50: 8_200, p95: 21_000, p99: 30_000, count: 14 },
  wakeMs: { p50: 3_100, p95: 7_400, p99: 9_000, count: 40 },
  checkpoint: { count: 52, failed: 1, restoreSuccessRate: 0.98, avgSizeBytes: 5 * 1024 * 1024 },
  prebuild: { hitRate: 0.75, ready: 9, failed: 2 },
  gateway: {
    requests: 4321,
    errorRate: 0.012,
    latencyMs: { p50: 850, p95: 4_100, p99: 9_800, count: 4321 },
    costMicros: 18_250_000,
  },
  billing: { machineMinutes: 2_400, machineMicros: 4_000_000, modelMicros: 18_250_000 },
  errors: [
    {
      id: 'ev-9',
      type: 'machine.wake_failed',
      source: 'controller',
      time: '2026-12-09T23:00:00Z',
      machineId: MACHINE_A,
      severity: 'error',
      data: { error: 'image pull EOF' },
    },
  ],
  series: [],
};

const trace: AdminTrace = {
  traceId: 'tr-abc',
  turnId: TURN,
  spans: [
    { traceId: 'tr-abc', spanId: 's-root', name: 'turn', start: '2026-12-09T23:00:00.000Z', end: '2026-12-09T23:00:10.000Z', status: 'ok' },
    { traceId: 'tr-abc', spanId: 's-harness', parentSpanId: 's-root', name: 'harness.run', start: '2026-12-09T23:00:04.000Z', end: '2026-12-09T23:00:10.000Z', status: 'error', statusMessage: 'exit 1' },
    { traceId: 'tr-abc', spanId: 's-ready', parentSpanId: 's-root', name: 'machine.ensure_ready', start: '2026-12-09T23:00:00.000Z', end: '2026-12-09T23:00:04.000Z', status: 'ok', machineId: MACHINE_A },
    { traceId: 'tr-abc', spanId: 's-restore', parentSpanId: 's-ready', name: 'checkpoint.restore', start: '2026-12-09T23:00:01.000Z', end: '2026-12-09T23:00:03.500Z', status: 'ok' },
    { traceId: 'tr-abc', spanId: 's-orphan', parentSpanId: 'missing', name: 'gateway.request', start: '2026-12-09T23:00:05.000Z', end: '2026-12-09T23:00:06.000Z', status: 'ok' },
  ],
  events: [
    { id: 'e1', type: 'machine.ready', source: 'controller', time: '2026-12-09T23:00:04.000Z', severity: 'info', data: { stage: 'ready' } },
  ],
};

const handler = ({ path }: { method: string; path: string }) => {
  switch (path) {
    case '/api/admin/overview':
      return { body: overview };
    case '/api/admin/runs':
      return {
        body: [
          {
            turnId: TURN,
            threadId: 'th-1',
            threadTitle: 'Fix login',
            machineId: MACHINE_A,
            targetKind: 'local',
            harness: 'claude-code',
            model: 'claude-opus-5-5',
            status: 'failed',
            startedAt: '2026-12-09T23:00:00Z',
            durationMs: 10_000,
            wakeMs: 4_000,
            costMicros: 120_000,
            errorCode: 'harness_exit',
          },
        ],
      };
    case `/api/admin/runs/${TURN}/trace`:
      return { body: trace };
    case '/api/admin/events':
      return { body: overview.errors };
    case '/api/admin/stability':
      return {
        body: {
          range: '30d',
          machineErrors: [{ machineId: MACHINE_A, name: 'api-box', errors: 3, lastError: 'image pull EOF' }],
          failureCodes: [{ code: 'machine_unavailable', count: 3 }],
          lifecycle: [{ type: 'wake', count: 40, failed: 2, p95Ms: 7400 }],
          oomKills: 1,
          daemonDisconnects: 5,
          reconcilerRepairs: 2,
          series: [],
        },
      };
    case '/api/admin/gateway':
      return {
        body: [
          {
            id: 'g1',
            time: '2026-12-09T23:59:00Z',
            workspaceId: 'default',
            principalKind: 'turn',
            turnId: TURN,
            route: 'official',
            endpoint: '/v1/messages',
            model: 'claude-opus-5-5',
            status: 200,
            stream: true,
            latencyMs: 4200,
            ttfbMs: 650,
            inputTokens: 12_000,
            outputTokens: 800,
            cacheReadTokens: 0,
            cacheWriteTokens: 0,
            costMicros: 90_000,
          },
          {
            id: 'g2',
            time: '2026-12-09T23:58:00Z',
            workspaceId: 'default',
            principalKind: 'api_key',
            apiKeyId: 'key-ab12cd34',
            route: 'official',
            endpoint: '/v1/messages',
            model: 'claude-opus-5-5',
            status: 429,
            stream: false,
            latencyMs: 12,
            ttfbMs: 0,
            inputTokens: 0,
            outputTokens: 0,
            cacheReadTokens: 0,
            cacheWriteTokens: 0,
            costMicros: 0,
            error: 'rate limited',
          },
        ],
      };
    case '/api/admin/audit':
      return {
        body: [
          {
            id: 7,
            time: '2026-12-09T23:30:00Z',
            workspaceId: 'default',
            actorKind: 'user',
            actorId: 'u-1',
            action: 'billing.topup',
            resource: 'billing:default',
            outcome: 'allowed',
            detail: { amountMicros: 25_000_000 },
          },
        ],
      };
    case '/api/machines':
      return { body: ALL_MACHINES };
    default:
      return { status: 404, body: { code: 'not_found', error: 'not found' } };
  }
};

describe('ton admin', () => {
  test('overview passes --range and renders the summary', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('admin', 'overview', '--range', '7d'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ path: '/api/admin/overview', query: '?range=7d' });
    const text = plain(output.stdout);
    // Status counts keep a fixed order regardless of the payload's key order.
    expect(text).toContain('Machines:    3 total | 1 active | 1 idle | 1 sleeping  awake memory 12/64 GB');
    expect(text).toContain('Runs:        120 total | 110 completed | 6 failed | 4 cancelled | success 91.7%');
    expect(text).toContain('Run time:    p50 45.0s  p95 5m 20s  p99 15m 0s  (n=120)');
    expect(text).toContain('Wake:        p50 3.1s  p95 7.4s  p99 9.0s  (n=40)');
    expect(text).toContain('Gateway:     4,321 requests  errors 1.2%');
    expect(text).toContain('Billing:     2,400 machine min ($4.00)  model $18.25  total $22.25');
    expect(text).toContain('machine.wake_failed  machine a1b2c3d4  image pull EOF');

    output.stdout = '';
    expect(await runCli(ton('admin', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(overview);

    output.stderr = '';
    expect(await runCli(ton('admin', 'overview', '--range', '1y'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--range must be one of 24h, 7d, 30d (got "1y")');
  });

  test('runs passes filters and renders a table', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('admin', 'runs', '--status', 'failed', '--limit', '10'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ path: '/api/admin/runs', query: '?status=failed&limit=10' });
    expect(plain(output.stdout)).toMatch(
      /turn-7c1e0000\s+Fix login\s+failed\s+machine a1b2c3d4\s+claude-code\s+claude-opus-5-5\s+1h ago\s+10\.0s\s+4\.0s\s+\$0\.12\s+harness_exit/
    );
  });

  test('trace renders an indented waterfall with offsets and durations', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('admin', 'trace', TURN), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.path).toBe(`/api/admin/runs/${TURN}/trace`);
    const lines = plain(output.stdout).split('\n');
    expect(lines[0]).toBe(`Trace tr-abc  turn ${TURN}  total 10000ms (10.0s)  spans 5`);
    expect(lines[1]).toMatch(/^SPAN\s+OFFSET\s+DURATION\s+TIMELINE\s+STATUS\s*$/);
    const rows = lines.slice(2, 7).map((l) => l.replace(/\s+/g, ' ').trim());
    expect(rows[0]).toBe('turn +0ms 10000ms ████████████████████████ ok');
    expect(rows[1]).toBe('├─ machine.ensure_ready machine a1b2c3d4 +0ms 4000ms ██████████ ok');
    expect(rows[2]).toBe('│ └─ checkpoint.restore +1000ms 2500ms ██████ ok');
    expect(rows[3]).toBe('└─ harness.run +4000ms 6000ms ██████████████ error: exit 1');
    // A span whose parent is missing becomes its own root.
    expect(rows[4]).toBe('gateway.request +5000ms 1000ms ██ ok');
    expect(plain(output.stdout)).toContain('+4000ms    info  machine.ready  ready\n');

    output.stdout = '';
    expect(await runCli(ton('admin', 'trace', TURN, '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(trace);
  });

  test('buildSpanTree nests children and sorts by start', () => {
    const roots = buildSpanTree(trace.spans);
    expect(roots.map((r) => r.span.name)).toEqual(['turn', 'gateway.request']);
    expect(roots[0]!.children.map((c) => c.span.name)).toEqual(['machine.ensure_ready', 'harness.run']);
    expect(formatTraceWaterfall({ ...trace, spans: [], events: [] }, false)).toContain('(no spans recorded for this run)');
  });

  test('trace 404 points at runs; missing turn id is a usage error', async () => {
    const gone = createTestRuntime(() => apiError(404, 'not_found', 'trace not found'));
    expect(await runCli(ton('admin', 'trace', 'turn-x'), '/repo', gone.runtime)).toBe(1);
    expect(gone.output.stderr).toContain('Run "turn-x" not found: trace not found. Run `ton admin runs`');

    const usage = createTestRuntime(handler);
    expect(await runCli(ton('admin', 'trace'), '/repo', usage.runtime)).toBe(1);
    expect(usage.output.stderr).toContain('Usage: ton admin trace <turnId>');
  });

  test('events resolves --machine and passes every filter', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(
      await runCli(ton('admin', 'events', '--type', 'machine.wake_failed', '--machine', 'api-box', '--severity', 'error', '--limit', '5'), '/repo', runtime)
    ).toBe(0);
    const last = requests.at(-1)!;
    expect(last.path).toBe('/api/admin/events');
    expect(new URLSearchParams(last.query).toString()).toBe(
      `type=machine.wake_failed&machineId=${MACHINE_A}&severity=error&limit=5`
    );
    expect(plain(output.stdout)).toMatch(/1h ago\s+error\s+machine\.wake_failed\s+controller\s+a1b2c3d4\s+-\s+image pull EOF/);

    output.stderr = '';
    expect(await runCli(ton('admin', 'events', '--severity', 'fatal'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--severity must be one of info, warn, error');
  });

  test('stability, gateway, audit render', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('admin', 'stability', '--range', '30d'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.query).toBe('?range=30d');
    let text = plain(output.stdout);
    expect(text).toContain('OOM kills: 1   daemon disconnects: 5   reconciler repairs: 2');
    expect(text).toMatch(/wake\s+40\s+2\s+5\.0%\s+7\.4s/);
    expect(text).toMatch(/machine_unavailable\s+3/);
    expect(text).toMatch(/a1b2c3d4\s+api-box\s+3\s+image pull EOF/);

    output.stdout = '';
    expect(await runCli(ton('admin', 'gateway', '--limit', '2', '--api-key', 'key-ab12cd34'), '/repo', runtime)).toBe(0);
    expect(queryParams(requests.at(-1)?.query)).toEqual({ limit: '2', apiKeyId: 'key-ab12cd34' });
    text = plain(output.stdout);
    expect(text).toMatch(/1m ago\s+200\s+official\s+\/v1\/messages\s+claude-opus-5-5\s+turn turn-7c1\s+4\.2s\s+650ms\s+12\.0k\s+800\s+\$0\.09/);
    expect(text).toMatch(/2m ago\s+429\s+official.*key key-ab12\s+12ms\s+-\s+0\s+0\s+\$0\.00\s+rate limited/);

    output.stdout = '';
    expect(await runCli(ton('admin', 'audit', '--action', 'billing.topup'), '/repo', runtime)).toBe(0);
    expect(queryParams(requests.at(-1)?.query)).toEqual({ limit: '50', action: 'billing.topup' });
    expect(plain(output.stdout)).toMatch(/30m ago\s+user:u-1\s+billing\.topup\s+billing:default\s+allowed\s+\{"amountMicros":25000000\}/);
  });

  test('403 for non-admins and missing API are explained', async () => {
    const forbidden = createTestRuntime(() => apiError(403, 'forbidden', 'admin role required'));
    expect(await runCli(ton('admin', 'runs'), '/repo', forbidden.runtime)).toBe(1);
    expect(forbidden.output.stderr).toContain('Permission denied: admin role required.');

    const missing = createTestRuntime(() => missingEndpoint());
    expect(await runCli(ton('admin', 'audit'), '/repo', missing.runtime)).toBe(1);
    expect(missing.output.stderr).toContain('This ton618-server has no admin observability API');

    const unknown = createTestRuntime(handler);
    expect(await runCli(ton('admin', 'dashboards'), '/repo', unknown.runtime)).toBe(1);
    expect(unknown.output.stderr).toContain('Unknown admin subcommand "dashboards"');
  });
});

describe('ton admin hold | resume | status (TON-386)', () => {
  const off = { active: false, ready: false, runningTurns: 0, awaitingPerson: 0, startingSandboxes: 0, waitingMessages: 0, waitingThreads: 0 };

  test('holds for 15 minutes by default, and says what to wait for', async () => {
    const { runtime, requests, output } = createTestRuntime(() => ({
      body: { ...off, active: true, heldUntil: '2027-01-01T00:00:00Z', runningTurns: 2, awaitingPerson: 1, waitingMessages: 3, waitingThreads: 2 },
    }));
    expect(await runCli(ton('admin', 'hold'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: '/api/admin/turn-hold', body: { minutes: 15, changeEnd: false } });
    const text = plain(output.stdout);
    expect(text).toContain('still running:   2 turns, 1 wait for a person');
    expect(text).toContain('waiting:         3 messages in 2 threads');
    expect(text).toContain('Wait until no turn runs');
    expect(text).toContain('A hold was already on, so nothing changed. Add --change-end to move its end.');
    expect(await runCli(ton('admin', 'hold', '--minutes', '45', '--change-end'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ minutes: 45, changeEnd: true });
  });

  test('says who holds and why, and recommends the update only when the server is ready', async () => {
    let hold = { ...off, active: true, startedBy: 'deploy script', reason: 'install 1.4.2', heldUntil: '2027-01-01T00:00:00Z', startingSandboxes: 1 };
    const { runtime, output } = createTestRuntime(() => ({ body: hold }));
    expect(await runCli(ton('admin', 'status'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('by deploy script: install 1.4.2');
    expect(plain(output.stdout)).not.toContain('you can install');
    hold = { ...hold, startingSandboxes: 0, ready: true };
    expect(await runCli(ton('admin', 'status'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('you can install the update');
  });

  test('refuses more than an hour before it asks the server', async () => {
    const { runtime, requests } = createTestRuntime(() => ({ body: off }));
    expect(await runCli(ton('admin', 'hold', '--minutes', '61'), '/repo', runtime)).toBe(1);
    expect(requests).toHaveLength(0);
  });

  test('resume and status', async () => {
    const { runtime, requests, output } = createTestRuntime(() => ({ body: { ...off, waitingMessages: 1, waitingThreads: 1 } }));
    expect(await runCli(ton('admin', 'resume'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: '/api/admin/turn-hold/resume' });
    expect(await runCli(ton('admin', 'status'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'GET', path: '/api/admin/turn-hold' });
    expect(plain(output.stdout)).toContain('Hold on new turns: off');
  });
});
