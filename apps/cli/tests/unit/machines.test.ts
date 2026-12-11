import { describe, expect, test } from 'bun:test';
import type { MachineDetail } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import {
  ALL_MACHINES,
  MACHINE_A,
  MACHINE_B,
  MACHINE_C,
  MACHINES_CONFIG,
  activeMachine,
  apiError,
  idleMachine,
  missingEndpoint,
  plain,
  sleepingMachine,
  ton,
} from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const listHandler =
  (extra: (req: { method: string; path: string; body?: unknown }) => { status?: number; body?: unknown } | undefined = () => undefined) =>
  (req: { method: string; path: string; query: URLSearchParams; body?: unknown }) => {
    const hit = extra(req);
    if (hit) return hit;
    if (req.method === 'GET' && req.path === '/api/machines') return { body: ALL_MACHINES };
    return { status: 404, body: { code: 'not_found', error: 'not found' } };
  };

describe('ton machines', () => {
  test('list renders the machine table and --json prints the raw payload', async () => {
    const { runtime, output, requests } = createTestRuntime(listHandler());

    expect(await runCli(ton('machines'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Cloud sandboxes (3):');
    expect(text).toMatch(/ID\s+THREAD\s+THREAD ID\s+STATUS\s+SIZE\s+PROVIDER\s+SLEEPS IN\/SLEPT\s+CHECKPOINT/);
    // a1b2c3d4 and a1b2ffff share 4 chars; 8-char prefixes are already unique.
    expect(text).toMatch(/a1b2c3d4\s+Fix login flow\s+11111111\s+active\s+medium\s+docker\s+held by run\s+3\.0 MB 2h ago/);
    expect(text).toMatch(/a1b2ffff\s+web-box\s+-\s+idle\s+small\s+docker\s+in 1m 35s\s+-/);
    expect(text).toMatch(/c9d8e7f6\s+Nightly batch\s+33333333\s+sleeping\s+large\s+cloudflare\s+slept 2h ago\s+-/);

    output.stdout = '';
    expect(await runCli(ton('m', 'list', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(ALL_MACHINES);
    expect(requests.every((r) => r.method === 'GET' && r.path === '/api/machines')).toBe(true);
  });

  test('list --project resolves the project and filters with ?projectId=', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (path === '/api/projects') {
        return { body: [{ id: 'proj-0123', name: 'ton618', targetId: 'local-target', cwd: '/r', createdAt: '', updatedAt: '' }] };
      }
      if (method === 'GET' && path === '/api/machines') return { body: [] };
      return { status: 404, body: {} };
    });
    expect(await runCli(ton('machines', 'list', '--project', 'ton618'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ path: '/api/machines', query: '?projectId=proj-0123' });
  });

  test('create, sleep, keep-awake, checkpoint, restore and delete are gone', async () => {
    const { runtime, output, requests } = createTestRuntime(listHandler());
    for (const sub of ['create', 'sleep', 'keep-awake', 'cancel-keep-awake', 'checkpoint', 'restore', 'delete']) {
      output.stderr = '';
      expect(await runCli(ton('machines', sub, 'api-box'), '/repo', runtime)).toBe(1);
      expect(output.stderr).toContain(`Unknown machines subcommand "${sub}"`);
    }
    expect(requests.some((r) => r.method !== 'GET')).toBe(false);
  });
  test('show resolves an id prefix and renders thread, leases, instance, checkpoint, metrics, lifecycle', async () => {
    const detail: MachineDetail = {
      ...activeMachine,
      instance: {
        id: 'inst-0001',
        machineId: MACHINE_A,
        generation: 2,
        provider: 'docker',
        providerRef: 'ton618-machine-a1b2',
        volumeRef: 'ton618-vol-a1b2',
        state: 'running',
        startedAt: '2026-12-09T23:00:00Z',
        createdAt: '2026-12-09T23:00:00Z',
      },
      checkpoints: [
        activeMachine.checkpoint!,
        {
          id: 'ckpt-bbbb2222',
          machineId: MACHINE_A,
          kind: 'portable',
          generation: 1,
          reason: 'idle_sleep',
          sizeBytes: 1024 * 1024,
          fileCount: 9,
          status: 'superseded',
          createdAt: '2026-12-09T20:00:00Z',
        },
      ],
      latestMetrics: {
        time: '2026-12-09T23:59:50Z',
        machineId: MACHINE_A,
        nodeId: `machine-${MACHINE_A}`,
        cpuPercent: 42.5,
        memUsedBytes: 2 * 1024 ** 3,
        memLimitBytes: 8 * 1024 ** 3,
        diskUsedBytes: 10 * 1024 ** 3,
        diskTotalBytes: 64 * 1024 ** 3,
        processes: 31,
        oomKills: 0,
        netRxBytes: 1024,
        netTxBytes: 2048,
      },
    };
    const events = [
      { id: 'ev-1', type: 'machine.ready', source: 'controller', time: '2026-12-09T23:00:00Z', machineId: MACHINE_A, severity: 'info', data: { durationMs: 72_000 } },
    ];
    const { runtime, output, requests } = createTestRuntime(
      listHandler(({ path }) =>
        path === `/api/machines/${MACHINE_A}`
          ? { body: detail }
          : path === `/api/machines/${MACHINE_A}/events`
            ? { body: events }
            : undefined
      )
    );

    expect(await runCli(ton('machines', 'show', 'a1b2c'), '/repo', runtime)).toBe(0);
    expect(requests.map((r) => `${r.method} ${r.path}`).sort()).toEqual([
      'GET /api/machines',
      `GET /api/machines/${MACHINE_A}`,
      `GET /api/machines/${MACHINE_A}/events`,
    ]);
    const text = plain(output.stdout);
    expect(text).toContain(`Sandbox Fix login flow ${MACHINE_A}`);
    expect(text).toContain('thread:      11111111-1111-1111-1111-111111111111   last active 1m ago');
    expect(text).toContain('status:      active');
    expect(text).toMatch(/agent_run\s+turn-1\s+2\s+in 1m 30s\s+in 6h 0m 0s/);
    expect(text).toContain('Instance:');
    expect(text).toContain('ref=ton618-machine-a1b2');
    expect(text).toContain('Checkpoint:');
    expect(text).toContain('3.0 MB, sleep, 2h ago   base 0123456   expires in 6d 23h 59m 0s');
    expect(text).toContain('feat/login /workspace/api: 2 unpushed, 3 changed, 1 untracked');
    expect(text).toContain('History (1):');
    expect(text).toMatch(/ckpt-bbb\w*\s+portable\s+superseded\s+1\s+1\.0 MB\s+9\s+idle_sleep/);
    expect(text).toContain('cpu 42.5%');
    expect(text).toContain('mem 2.0 GB / 8.0 GB');
    expect(text).toContain('Lifecycle (1):');
    expect(text).toMatch(/1h ago\s+info\s+machine\.ready\s+controller/);

    output.stdout = '';
    expect(await runCli(ton('machines', 'show', MACHINE_A, '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(detail);
    // A full UUID skips the list lookup.
    expect(requests.slice(-2).map((r) => r.path).sort()).toEqual([
      `/api/machines/${MACHINE_A}`,
      `/api/machines/${MACHINE_A}/events`,
    ]);
  });

  test('an ambiguous prefix lists the candidates and calls nothing else', async () => {
    const { runtime, output, requests } = createTestRuntime(listHandler());
    expect(await runCli(ton('machines', 'show', 'a1b2'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Ambiguous machine "a1b2" matches 2');
    expect(output.stderr).toContain(`${MACHINE_A} (api-box)`);
    expect(requests).toHaveLength(1);
  });

  test('an unknown prefix says so and points at the list command', async () => {
    const { runtime, output } = createTestRuntime(listHandler());
    expect(await runCli(ton('machines', 'wake', 'zzz'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No machine matches "zzz". Run `ton machines list` to see valid ids.');
  });

  test('a name resolves like an id', async () => {
    const { runtime, requests } = createTestRuntime(
      listHandler(({ method, path }) =>
        method === 'POST' && path === `/api/machines/${MACHINE_C}/wake` ? { body: sleepingMachine } : undefined
      )
    );
    expect(await runCli(ton('machines', 'wake', 'batch'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: `/api/machines/${MACHINE_C}/wake` });
  });

  test('wake --wait polls until ready and prints plain progress lines in --ai', async () => {
    const waking = { ...sleepingMachine, state: 'waking' as const, displayStatus: 'waking' as const, stateReason: 'restoring checkpoint' };
    const booting = { ...waking, state: 'booting' as const, displayStatus: 'starting' as const, stateReason: 'running setup' };
    const ready = { ...sleepingMachine, state: 'ready' as const, displayStatus: 'idle' as const, sleepsInSeconds: 120 };
    const polls = [booting, booting, ready];
    let sleeps = 0;
    const { runtime, output, requests } = createTestRuntime(
      listHandler(({ method, path }) => {
        if (method === 'POST' && path === `/api/machines/${MACHINE_C}/wake`) return { body: waking };
        if (method === 'GET' && path === `/api/machines/${MACHINE_C}`) return { body: polls.shift() };
        return undefined;
      }),
      { sleep: async () => { sleeps += 1; } }
    );

    expect(await runCli(ton('machines', 'wake', 'c9d8', '--wait', '--ai'), '/repo', runtime)).toBe(0);
    expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual([
      'GET /api/machines',
      `POST /api/machines/${MACHINE_C}/wake`,
      `GET /api/machines/${MACHINE_C}`,
      `GET /api/machines/${MACHINE_C}`,
      `GET /api/machines/${MACHINE_C}`,
    ]);
    expect(sleeps).toBe(3);
    const lines = plain(output.stdout).trim().split('\n');
    // One line per change, no carriage returns or spinners.
    expect(lines).toEqual([
      'batch (c9d8e7f6): waking: restoring checkpoint',
      'batch (c9d8e7f6): starting (booting): running setup',
      expect.stringMatching(/^Machine batch \(c9d8e7f6\) is ready \(idle\) after \d+s\.$/),
    ]);
    expect(output.stdout).not.toContain('\r');
  });

  test('wake --wait rewrites one progress line in a TTY and fails on error', async () => {
    const failed = { ...sleepingMachine, state: 'error' as const, displayStatus: 'error' as const, error: 'image pull failed' };
    const { runtime, output, requests } = createTestRuntime(
      listHandler(({ method, path }) => {
        if (method === 'POST' && path.endsWith('/wake')) {
          return { body: { ...sleepingMachine, state: 'waking', displayStatus: 'waking' } };
        }
        if (method === 'GET' && path === `/api/machines/${MACHINE_C}`) return { body: failed };
        return undefined;
      }),
      { isTTY: true, env: { NO_COLOR: '1' } }
    );
    expect(await runCli(ton('machines', 'wake', MACHINE_C, '--wait'), '/repo', runtime)).toBe(1);
    expect(output.stdout).toContain('\r\x1b[2KWaking batch (c9d8e7f6): waking');
    expect(output.stderr).toContain('Machine batch (c9d8e7f6) failed to wake: image pull failed');
    expect(output.stderr).toContain('ton machines events c9d8e7f6');
    expect(requests[0]?.path).toBe(`/api/machines/${MACHINE_C}/wake`);
  });

  test('wake --wait --json prints only the final machine', async () => {
    const ready = { ...idleMachine };
    const { runtime, output } = createTestRuntime(
      listHandler(({ method, path }) => (method === 'POST' && path.endsWith('/wake') ? { body: ready } : undefined))
    );
    expect(await runCli(ton('machines', 'wake', 'web-box', '--wait', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(ready);
  });

  test('wake without --wait reports the current stage', async () => {
    const { runtime, output } = createTestRuntime(
      listHandler(({ method, path }) =>
        method === 'POST' && path.endsWith('/wake')
          ? { body: { ...sleepingMachine, state: 'waking', displayStatus: 'waking' } }
          : undefined
      )
    );
    expect(await runCli(ton('machines', 'wake', 'batch'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Waking machine batch (c9d8e7f6): waking. Pass --wait');
  });

  test('events passes --limit and summarises event data', async () => {
    const events = [
      {
        id: 'ev-1',
        type: 'machine.wake',
        source: 'controller',
        time: '2026-12-09T23:59:00Z',
        machineId: MACHINE_A,
        severity: 'info',
        data: { message: 'woke from checkpoint', ms: 4210 },
      },
      {
        id: 'ev-2',
        type: 'machine.oom',
        source: 'daemon',
        time: '2026-12-09T23:58:00Z',
        machineId: MACHINE_A,
        severity: 'error',
        data: { process: 'node' },
      },
    ];
    const { runtime, output, requests } = createTestRuntime(
      listHandler(({ path }) => (path === `/api/machines/${MACHINE_A}/events` ? { body: events } : undefined))
    );
    expect(await runCli(ton('machines', 'events', 'api-box', '--limit', '5'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ path: `/api/machines/${MACHINE_A}/events`, query: '?limit=5' });
    const text = plain(output.stdout);
    expect(text).toMatch(/1m ago\s+info\s+machine\.wake\s+controller\s+woke from checkpoint ms=4210/);
    expect(text).toMatch(/2m ago\s+error\s+machine\.oom\s+daemon\s+process=node/);
  });

  test('sizes shows $/h, machine-min/min and the locked marker; config shows the policy', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/machines/config' ? { body: MACHINES_CONFIG } : { status: 404, body: {} }
    );
    expect(await runCli(ton('machines', 'sizes'), '/repo', runtime)).toBe(0);
    const sizes = plain(output.stdout);
    expect(sizes).toMatch(/SIZE\s+LABEL\s+VCPU\s+MEMORY\s+DISK\s+PRICE\s+MACHINE-MIN\/MIN\s+MIN PLAN\s+AVAILABILITY/);
    expect(sizes).toMatch(/small\s+Small\s+1\s+4 GB\s+64 GB\s+\$0\.10\/h\s+1\s+lite\s+available/);
    expect(sizes).toMatch(/ultra\s+Ultra\s+8\s+32 GB\s+64 GB\s+\$0\.80\/h\s+8\s+pro\s+locked: needs pro plan/);

    output.stdout = '';
    expect(await runCli(ton('machines', 'sizes', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(MACHINES_CONFIG.sizes);

    output.stdout = '';
    expect(await runCli(ton('machines', 'config'), '/repo', runtime)).toBe(0);
    const config = plain(output.stdout);
    expect(config).toContain('Cloud sandboxes: enabled   default provider: docker');
    expect(config).toContain('idle sleep after:     2m 0s');
    expect(config).toContain('hibernate after:      1d 0h 0m 0s asleep');
    expect(config).toContain('disk deleted after:   14d 0h 0m 0s asleep');
    expect(config).toContain('checkpoint kept:      7d 0h 0m 0s after last use');
    expect(config).toContain('Sizes: small, ultra (locked)');
  });

  test('API errors become actionable: 404, 409 machine_asleep, 402 out_of_credits, missing API', async () => {
    const cases: Array<[ReturnType<typeof apiError>, string[], string]> = [
      [apiError(404, 'not_found', 'machine not found'), ['show', MACHINE_A], 'Machine "' + MACHINE_A + '" not found: machine not found. Run `ton machines list`'],
      [apiError(409, 'machine_asleep', 'machine is sleeping'), ['events', MACHINE_A], `is asleep: machine is sleeping. Wake it first: \`ton machines wake ${MACHINE_A} --wait\``],
      [apiError(402, 'out_of_credits', 'your workspace is out of credits'), ['wake', MACHINE_A], 'Out of credits: your workspace is out of credits. Check `ton billing account`'],
      [apiError(402, 'plan_size_locked', 'size ultra needs the pro plan'), ['wake', MACHINE_A], 'Not allowed on the current plan (plan_size_locked)'],
      [apiError(409, 'state_conflict', 'machine state changed concurrently'), ['wake', MACHINE_A], `Conflict (state_conflict): machine state changed concurrently. Check its state with \`ton machines show ${MACHINE_A}\``],
      [missingEndpoint(), ['list'], 'This ton618-server has no cloud machines API'],
    ];
    for (const [response, args, expected] of cases) {
      const { runtime, output } = createTestRuntime(() => response);
      expect(await runCli(ton('machines', ...args), '/repo', runtime)).toBe(1);
      expect(output.stderr).toContain(expected);
      expect(output.stderr).toContain('Run ton machines -h for detailed usage.');
    }
  });

  test('unknown subcommand and missing id print usage', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: [] }));
    expect(await runCli(ton('machines', 'explode'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Unknown machines subcommand "explode"');
    output.stderr = '';
    expect(await runCli(ton('machines', 'show'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: ton machines show <id>');
  });

  test('ids used by the fixtures stay distinct', () => {
    expect(new Set([MACHINE_A, MACHINE_B, MACHINE_C]).size).toBe(3);
  });
});
