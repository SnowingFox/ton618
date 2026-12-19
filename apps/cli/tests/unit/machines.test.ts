import { describe, expect, test } from 'bun:test';
import type { MachineDetail } from '@galaxia/core/protocol';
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
  galaxia,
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

describe('galaxia machines', () => {
  test('list renders the machine table and --json prints the raw payload', async () => {
    const { runtime, output, requests } = createTestRuntime(listHandler());

    expect(await runCli(galaxia('machines'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Machines (3):');
    expect(text).toMatch(/ID\s+NAME\s+STATUS\s+SIZE\s+PROVIDER\s+GEN\s+SLEEPS IN\/SLEPT\s+THREADS/);
    // a1b2c3d4 and a1b2ffff share 4 chars; 8-char prefixes are already unique.
    expect(text).toMatch(/a1b2c3d4\s+api-box\s+active\s+medium\s+docker\s+2\s+held by run\s+2/);
    expect(text).toMatch(/a1b2ffff\s+web-box\s+idle\s+small\s+docker\s+1\s+in 1m 35s\s+0/);
    expect(text).toMatch(/c9d8e7f6\s+batch\s+sleeping\s+large\s+cloudflare\s+4\s+slept 2h ago\s+1/);

    output.stdout = '';
    expect(await runCli(galaxia('m', 'list', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(ALL_MACHINES);
    expect(requests.every((r) => r.method === 'GET' && r.path === '/api/machines')).toBe(true);
  });

  test('list --project resolves the project and filters with ?projectId=', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (path === '/api/projects') {
        return { body: [{ id: 'proj-0123', name: 'galaxia', targetId: 'local-target', cwd: '/r', createdAt: '', updatedAt: '' }] };
      }
      if (method === 'GET' && path === '/api/machines') return { body: [] };
      return { status: 404, body: {} };
    });
    expect(await runCli(galaxia('machines', 'list', '--project', 'galaxia'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ path: '/api/machines', query: '?projectId=proj-0123' });
  });

  test('create posts CreateMachineInput with --no-start and an all-digit name', async () => {
    const { runtime, output, requests } = createTestRuntime(({ method, path, body }) => {
      if (method === 'POST' && path === '/api/machines') {
        return {
          body: { ...idleMachine, ...(body as object), displayStatus: 'sleeping', state: 'sleeping' },
        };
      }
      return { status: 404, body: {} };
    });

    expect(
      await runCli(
        galaxia('machines', 'create', '--name', '42', '--size', 'large', '--provider', 'cloudflare', '--no-start'),
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({
      method: 'POST',
      path: '/api/machines',
      body: { name: '42', size: 'large', provider: 'cloudflare', start: false },
    });
    expect(plain(output.stdout)).toContain('Created machine 42');
    expect(plain(output.stdout)).toContain('Start it with `galaxia devices wake a1b2ffff`');

    output.stdout = '';
    expect(await runCli(galaxia('machines', 'create'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({ start: true });
    expect(plain(output.stdout)).toContain('Provisioning in the background');
  });

  test('create rejects an unknown provider before calling the API', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: {} }));
    expect(await runCli(galaxia('machines', 'create', '--provider', 'gcp'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--provider must be one of cloudflare, aws (got "gcp")');
    expect(output.stderr).toContain('Run galaxia machines -h for detailed usage.');
    expect(requests).toHaveLength(0);
  });

  test('create refuses the retired docker provider (TON-207)', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: {} }));
    expect(await runCli(galaxia('machines', 'create', '--provider', 'docker'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--provider must be one of cloudflare, aws (got "docker")');
    expect(requests).toHaveLength(0);
  });

  test('show resolves an id prefix and renders leases, instance, checkpoints, metrics', async () => {
    const detail: MachineDetail = {
      ...activeMachine,
      instance: {
        id: 'inst-0001',
        machineId: MACHINE_A,
        generation: 2,
        provider: 'docker',
        providerRef: 'galaxia-machine-a1b2',
        volumeRef: 'galaxia-vol-a1b2',
        state: 'running',
        startedAt: '2026-12-09T23:00:00Z',
        createdAt: '2026-12-09T23:00:00Z',
      },
      checkpoints: [
        {
          id: 'ckpt-aaaa1111',
          machineId: MACHINE_A,
          kind: 'portable',
          generation: 1,
          reason: 'idle_sleep',
          sizeBytes: 3 * 1024 * 1024,
          fileCount: 12,
          status: 'committed',
          createdAt: '2026-12-09T22:00:00Z',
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
    const { runtime, output, requests } = createTestRuntime(
      listHandler(({ path }) => (path === `/api/machines/${MACHINE_A}` ? { body: detail } : undefined))
    );

    expect(await runCli(galaxia('machines', 'show', 'a1b2c'), '/repo', runtime)).toBe(0);
    expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual([
      'GET /api/machines',
      `GET /api/machines/${MACHINE_A}`,
    ]);
    const text = plain(output.stdout);
    expect(text).toContain(`Machine api-box ${MACHINE_A}`);
    expect(text).toContain('status:      active');
    expect(text).toMatch(/agent_run\s+turn-1\s+2\s+in 1m 30s\s+in 6h 0m 0s/);
    expect(text).toContain('Instance:');
    expect(text).toContain('ref=galaxia-machine-a1b2');
    expect(text).toMatch(/ckpt-aaa\w*\s+portable\s+committed\s+1\s+3\.0 MB\s+12\s+idle_sleep/);
    expect(text).toContain('cpu 42.5%');
    expect(text).toContain('mem 2.0 GB / 8.0 GB');

    output.stdout = '';
    expect(await runCli(galaxia('machines', 'show', MACHINE_A, '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(detail);
    // A full UUID skips the list lookup.
    expect(requests.at(-1)?.path).toBe(`/api/machines/${MACHINE_A}`);
    expect(requests.at(-2)?.path).toBe(`/api/machines/${MACHINE_A}`);
  });

  test('an ambiguous prefix lists the candidates and calls nothing else', async () => {
    const { runtime, output, requests } = createTestRuntime(listHandler());
    expect(await runCli(galaxia('machines', 'show', 'a1b2'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Ambiguous machine "a1b2" matches 2');
    expect(output.stderr).toContain(`${MACHINE_A} (api-box)`);
    expect(requests).toHaveLength(1);
  });

  test('an unknown prefix says so and points at the list command', async () => {
    const { runtime, output } = createTestRuntime(listHandler());
    expect(await runCli(galaxia('machines', 'wake', 'zzz'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No machine matches "zzz". Run `galaxia devices list` to see valid ids.');
  });

  test('a name resolves like an id', async () => {
    const { runtime, requests } = createTestRuntime(
      listHandler(({ method, path }) =>
        method === 'POST' && path === `/api/machines/${MACHINE_C}/sleep` ? { body: sleepingMachine } : undefined
      )
    );
    expect(await runCli(galaxia('machines', 'sleep', 'batch'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: `/api/machines/${MACHINE_C}/sleep` });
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

    expect(await runCli(galaxia('machines', 'wake', 'c9d8', '--wait', '--ai'), '/repo', runtime)).toBe(0);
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
    expect(await runCli(galaxia('machines', 'wake', MACHINE_C, '--wait'), '/repo', runtime)).toBe(1);
    expect(output.stdout).toContain('\r\x1b[2KWaking batch (c9d8e7f6): waking');
    expect(output.stderr).toContain('Machine batch (c9d8e7f6) failed to wake: image pull failed');
    expect(output.stderr).toContain('galaxia devices events c9d8e7f6');
    expect(requests[0]?.path).toBe(`/api/machines/${MACHINE_C}/wake`);
  });

  test('wake --wait --json prints only the final machine', async () => {
    const ready = { ...idleMachine };
    const { runtime, output } = createTestRuntime(
      listHandler(({ method, path }) => (method === 'POST' && path.endsWith('/wake') ? { body: ready } : undefined))
    );
    expect(await runCli(galaxia('machines', 'wake', 'web-box', '--wait', '--json'), '/repo', runtime)).toBe(0);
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
    expect(await runCli(galaxia('machines', 'wake', 'batch'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Waking machine batch (c9d8e7f6): waking. Pass --wait');
  });

  test('keep-awake sends {hours} and validates the 1-4 range', async () => {
    const kept = { ...idleMachine, keepAwakeUntil: '2026-12-10T02:00:00Z' };
    const { runtime, output, requests } = createTestRuntime(
      listHandler(({ method, path }) => {
        if (path === `/api/machines/${MACHINE_B}/keep-awake`) return method === 'POST' ? { body: kept } : { body: idleMachine };
        return undefined;
      })
    );

    expect(await runCli(galaxia('machines', 'keep-awake', 'a1b2f', '--hours', '2'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: `/api/machines/${MACHINE_B}/keep-awake`,
      body: { hours: 2 },
    });
    expect(plain(output.stdout)).toContain('until 2026-12-10T02:00:00Z (in 2h 0m 0s)');

    expect(await runCli(galaxia('machines', 'keep-awake', 'a1b2f'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)?.body).toEqual({});

    output.stderr = '';
    const before = requests.length;
    expect(await runCli(galaxia('machines', 'keep-awake', 'a1b2f', '--hours', '6'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--hours must be a whole number 1..4 (got "6")');
    expect(requests.length).toBe(before + 1); // only the id lookup

    expect(await runCli(galaxia('machines', 'cancel-keep-awake', 'a1b2f'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'DELETE', path: `/api/machines/${MACHINE_B}/keep-awake` });
    expect(plain(output.stdout)).toContain('Released the keep-awake lease on web-box');
  });

  test('checkpoint and restore (checkpoint id prefix) hit the right routes', async () => {
    const ckpt = {
      id: 'ckpt-0f0f0f0f',
      machineId: MACHINE_A,
      kind: 'portable',
      generation: 2,
      reason: 'manual',
      sizeBytes: 2048,
      fileCount: 4,
      status: 'committed',
      createdAt: '2026-12-10T00:00:00Z',
    };
    const { runtime, output, requests } = createTestRuntime(
      listHandler(({ method, path }) => {
        if (method === 'POST' && path === `/api/machines/${MACHINE_A}/checkpoint`) return { body: ckpt };
        if (method === 'GET' && path === `/api/machines/${MACHINE_A}`) return { body: { ...activeMachine, checkpoints: [ckpt] } };
        if (method === 'POST' && path === `/api/machines/${MACHINE_A}/restore`) return { body: { ...activeMachine, state: 'waking', displayStatus: 'waking' } };
        return undefined;
      })
    );

    expect(await runCli(galaxia('machines', 'checkpoint', 'api-box'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Checkpoint ckpt-0f0f0f0f (portable) committed: 2.0 KB, 4 files.');

    expect(await runCli(galaxia('machines', 'restore', 'api-box', 'ckpt-0f'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: `/api/machines/${MACHINE_A}/restore`,
      body: { checkpointId: 'ckpt-0f0f0f0f' },
    });
    expect(plain(output.stdout)).toContain('Restoring machine api-box from checkpoint ckpt-0f0');

    output.stderr = '';
    expect(await runCli(galaxia('machines', 'restore', 'api-box'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia devices restore <id> <checkpointId>');
  });

  test('delete refuses without --yes in --ai, prompts in a TTY, and deletes with --yes', async () => {
    const handler = listHandler(({ method, path }) =>
      method === 'DELETE' && path === `/api/machines/${MACHINE_C}` ? { status: 204 } : undefined
    );

    const ai = createTestRuntime(handler, { isTTY: true });
    expect(await runCli(galaxia('machines', 'delete', 'batch', '--ai'), '/repo', ai.runtime)).toBe(1);
    expect(ai.output.stderr).toContain('Refusing to delete machine c9d8e7f6 without --yes in non-interactive mode');
    expect(ai.requests.some((r) => r.method === 'DELETE')).toBe(false);

    const asked: string[] = [];
    const declined = createTestRuntime(handler, {
      isTTY: true,
      confirm: async (q) => {
        asked.push(q);
        return false;
      },
    });
    expect(await runCli(galaxia('machines', 'delete', 'batch'), '/repo', declined.runtime)).toBe(1);
    expect(asked).toEqual(['Delete machine c9d8e7f6? Its disk, snapshots and checkpoints are removed.']);
    expect(declined.output.stderr).toContain('Cancelled.');
    expect(declined.requests.some((r) => r.method === 'DELETE')).toBe(false);

    const accepted = createTestRuntime(handler, { isTTY: true, confirm: async () => true });
    expect(await runCli(galaxia('machines', 'delete', 'batch'), '/repo', accepted.runtime)).toBe(0);
    expect(accepted.requests.at(-1)).toMatchObject({ method: 'DELETE', path: `/api/machines/${MACHINE_C}` });

    const yes = createTestRuntime(handler, {
      confirm: async () => {
        throw new Error('must not prompt');
      },
    });
    expect(await runCli(galaxia('machines', 'rm', 'batch', '--yes', '--json'), '/repo', yes.runtime)).toBe(0);
    expect(JSON.parse(yes.output.stdout)).toEqual({ ok: true, machineId: MACHINE_C, action: 'delete' });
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
    expect(await runCli(galaxia('machines', 'events', 'api-box', '--limit', '5'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ path: `/api/machines/${MACHINE_A}/events`, query: '?limit=5' });
    const text = plain(output.stdout);
    expect(text).toMatch(/1m ago\s+info\s+machine\.wake\s+controller\s+woke from checkpoint ms=4210/);
    expect(text).toMatch(/2m ago\s+error\s+machine\.oom\s+daemon\s+process=node/);
  });

  test('sizes shows $/h, machine-min/min and the locked marker; config shows the policy', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/machines/config' ? { body: MACHINES_CONFIG } : { status: 404, body: {} }
    );
    expect(await runCli(galaxia('machines', 'sizes'), '/repo', runtime)).toBe(0);
    const sizes = plain(output.stdout);
    expect(sizes).toMatch(/SIZE\s+LABEL\s+VCPU\s+MEMORY\s+DISK\s+PRICE\s+MACHINE-MIN\/MIN\s+MIN PLAN\s+AVAILABILITY/);
    expect(sizes).toMatch(/small\s+Small\s+1\s+4 GB\s+64 GB\s+\$0\.10\/h\s+1\s+lite\s+available/);
    expect(sizes).toMatch(/ultra\s+Ultra\s+8\s+32 GB\s+64 GB\s+\$0\.80\/h\s+8\s+pro\s+locked: needs pro plan/);

    output.stdout = '';
    expect(await runCli(galaxia('machines', 'sizes', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(MACHINES_CONFIG.sizes);

    output.stdout = '';
    expect(await runCli(galaxia('machines', 'config'), '/repo', runtime)).toBe(0);
    const config = plain(output.stdout);
    expect(config).toContain('Cloud machines: enabled   default provider: docker');
    expect(config).toContain('idle sleep after:     2m 0s');
    expect(config).toContain('hibernate after:      1d 0h 0m 0s asleep');
    expect(config).toContain('Sizes: small, ultra (locked)');
  });

  test('API errors become actionable: 404, 409 machine_asleep, 402 out_of_credits, missing API', async () => {
    const cases: Array<[ReturnType<typeof apiError>, string[], string]> = [
      [apiError(404, 'not_found', 'machine not found'), ['show', MACHINE_A], 'Machine "' + MACHINE_A + '" not found: machine not found. Run `galaxia devices list`'],
      [apiError(409, 'machine_asleep', 'machine is sleeping'), ['checkpoint', MACHINE_A], `is asleep: machine is sleeping. Wake it first: \`galaxia devices wake ${MACHINE_A} --wait\``],
      [apiError(402, 'out_of_credits', 'your workspace is out of credits'), ['wake', MACHINE_A], 'Out of credits: your workspace is out of credits. Check `galaxia billing account`'],
      [apiError(402, 'plan_size_locked', 'size ultra needs the pro plan'), ['create', '--size', 'ultra'], 'Not allowed on the current plan (plan_size_locked)'],
      [apiError(409, 'state_conflict', 'machine state changed concurrently'), ['sleep', MACHINE_A], `Conflict (state_conflict): machine state changed concurrently. Check its state with \`galaxia devices show ${MACHINE_A}\``],
      [missingEndpoint(), ['list'], 'This galaxia-server has no cloud machines API'],
    ];
    for (const [response, args, expected] of cases) {
      const { runtime, output } = createTestRuntime(() => response);
      expect(await runCli(galaxia('machines', ...args), '/repo', runtime)).toBe(1);
      expect(output.stderr).toContain(expected);
      expect(output.stderr).toContain('Run galaxia machines -h for detailed usage.');
    }
  });

  test('unknown subcommand and missing id print usage', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: [] }));
    expect(await runCli(galaxia('machines', 'explode'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Unknown devices subcommand "explode"');
    output.stderr = '';
    expect(await runCli(galaxia('machines', 'show'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: galaxia devices show <id>');
  });

  test('ids used by the fixtures stay distinct', () => {
    expect(new Set([MACHINE_A, MACHINE_B, MACHINE_C]).size).toBe(3);
  });
});

describe('galaxia devices setup-key --pool (TON-207)', () => {
  test('is retired with a clear pointer to --shared, before calling the API', async () => {
    const { runtime, output, requests } = createTestRuntime(() => ({ body: {} }));
    expect(await runCli(galaxia('devices', 'setup-key', '--pool'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Pool hosts are retired with the docker machines');
    expect(output.stderr).toContain('galaxia devices setup-key --shared');
    expect(requests).toHaveLength(0);
  });
});
