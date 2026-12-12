import { describe, expect, test } from 'bun:test';
import type { FleetSummary } from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { createTestRuntime } from './helpers';

const SAMPLE_FLEET: FleetSummary = {
  totalThreads: 3,
  workingCount: 2,
  waitingCount: 1,
  needsAttentionCount: 1,
  idleCount: 0,
  activeTasks: [
    {
      taskId: 'task-1',
      threadId: '11111111-1111-1111-1111-111111111111',
      kind: 'subagent',
      title: 'Run tests',
      status: 'running',
      liveActivity: 'Running go test',
      startedAt: '2026-12-09T23:55:00.000Z',
    },
  ],
  captains: [
    {
      id: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
      targetId: 'local-target',
      cwd: '/repo',
      title: 'Atlas',
      harness: 'claude-code',
      modelKey: 'claude-opus-5-5',
      routeId: 'magpie',
      effort: 'high',
      status: 'idle',
      isCaptain: true,
      captainDescription: 'Supervises fleet',
      crewCount: 2,
      openCrewCount: 1,
      needsYou: true,
      lastActivityAt: '2026-12-09T23:58:00.000Z',
      createdAt: '2026-12-09T20:00:00.000Z',
      updatedAt: '2026-12-09T23:58:00.000Z',
    },
  ],
  threads: [
    {
      threadId: '11111111-1111-1111-1111-111111111111',
      title: 'Live worker',
      status: 'running',
      harness: 'claude-code',
      branch: 'feat/cli',
      targetId: 'local-target',
      cwd: '/home/dev/repo',
      worktreePath: '/home/dev/.ton618/worktrees/repo/wt-cli',
      captainId: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
      activeTasksCount: 1,
      needsAttention: false,
      liveActive: true,
      lastPreview: 'Building CLI',
      lastActivityAt: '2026-12-09T23:59:30.000Z',
      totalCostUsd: 0.12,
    },
    {
      threadId: '22222222-2222-2222-2222-222222222222',
      title: 'Zombie worker',
      status: 'running',
      harness: 'codex',
      cwd: '/home/dev/repo',
      activeTasksCount: 0,
      needsAttention: false,
      liveActive: false,
      lastPreview: 'Stuck in DB',
      lastActivityAt: '2026-12-09T22:00:00.000Z',
      totalCostUsd: 0.05,
    },
    {
      threadId: '33333333-3333-3333-3333-333333333333',
      title: 'Blocked worker',
      status: 'awaiting_question',
      harness: 'claude-code',
      captainId: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
      activeTasksCount: 0,
      needsAttention: true,
      liveActive: false,
      lastPreview: 'Waiting on answer',
      lastActivityAt: '2026-12-09T23:40:00.000Z',
      totalCostUsd: 0.03,
    },
  ],
};

describe('health, status, and fleet commands', () => {
  test('`ton health` prints ok summary and supports --json', async () => {
    const { runtime, output } = createTestRuntime(({ path }) => {
      if (path === '/api/health') {
        return {
          body: { ok: true, status: 'ok', version: '0.1.0', time: '2026-12-10T00:00:00Z' },
        };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    expect(await runCli(['node', 'ton', 'health'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('ton618-server ok v0.1.0');

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'health', '--json'], '/repo', runtime)).toBe(0);
    const parsed = JSON.parse(output.stdout);
    expect(parsed).toMatchObject({ ok: true, status: 'ok', version: '0.1.0' });
  });

  test('`ton status` surfaces health, gateway, nodes, fleet, stale warnings, and jobs', async () => {
    const { runtime, output } = createTestRuntime(({ path }) => {
      switch (path) {
        case '/api/health':
          return { body: { ok: true, status: 'ok', version: '0.1.0' } };
        case '/api/gateway/status':
          return {
            body: {
              mode: 'relay',
              daemonOnline: true,
              activeNodeName: 'MacBook',
              magpieReachable: true,
              relayBaseUrl: 'http://127.0.0.1:8618/gateway',
              officialAvailable: true,
            },
          };
        case '/api/nodes':
          return {
            body: [
              {
                id: 'local-node',
                name: 'MacBook',
                hostname: 'mac',
                os: 'darwin',
                arch: 'arm64',
                embedded: true,
                status: 'online',
                lastSeenAt: '2026-12-10T00:00:00Z',
              },
            ],
          };
        case '/api/fleet/summary':
          return { body: SAMPLE_FLEET };
        case '/api/jobs':
          return {
            body: [
              {
                id: 'job-1',
                kind: 'harness_install',
                title: 'Install codex',
                status: 'running',
                progress: 60,
                stage: 'downloading',
                startedAt: '2026-12-09T23:59:00Z',
              },
            ],
          };
        default:
          return { status: 404, body: { error: 'not found' } };
      }
    });

    const code = await runCli(['node', 'ton', 'status'], '/repo', runtime);
    expect(code).toBe(0);
    expect(output.stdout).toContain('Gateway:  mode=relay  daemon=online (MacBook)  magpie=online');
    expect(output.stdout).toContain('1/1 online');
    expect(output.stdout).toContain('3 threads | 2 working');
    expect(output.stdout).toContain('Warning:  1 thread(s) marked running with no live turn in coordinator: 22222222 "Zombie worker"');
    expect(output.stdout).toContain('33333333  awaiting_question  Blocked worker');
    expect(output.stdout).toContain('Install codex (60% downloading)');
  });

  test('`ton fleet` filters by --attention, --stale, and --captain me', async () => {
    const { runtime, output } = createTestRuntime(
      ({ path }) =>
        path === '/api/fleet/summary'
          ? { body: SAMPLE_FLEET }
          : { status: 404, body: { error: 'not found' } },
      { env: { TON618_CAPTAIN_ID: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa', HOME: '/home/dev' } }
    );

    expect(await runCli(['node', 'ton', 'fleet'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Atlas (you)');
    expect(output.stdout).toContain('[live]');
    expect(output.stdout).toContain('[stale]');
    expect(output.stdout).toContain('crew:yours');
    expect(output.stdout).toMatch(/TITLE\s+WHERE\s+INFO/);
    expect(output.stdout).toMatch(/Live worker\s+wt:wt-cli @feat\/cli\s+claude-code/);
    expect(output.stdout).toMatch(/Zombie worker\s+~\/repo\s+codex/);

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'fleet', '--stale', '--json'], '/repo', runtime)).toBe(0);
    const staleJson = JSON.parse(output.stdout) as FleetSummary;
    expect(staleJson.threads.map((t) => t.threadId)).toEqual([
      '22222222-2222-2222-2222-222222222222',
    ]);

    output.stdout = '';
    expect(await runCli(['node', 'ton', 'fleet', '--attention', '--json'], '/repo', runtime)).toBe(0);
    const attnJson = JSON.parse(output.stdout) as FleetSummary;
    expect(attnJson.threads.map((t) => t.threadId)).toEqual([
      '33333333-3333-3333-3333-333333333333',
    ]);

    // cac turns an all-digit flag into a number; filtering must not throw.
    output.stdout = '';
    expect(await runCli(['node', 'ton', 'fleet', '--captain', '54060114', '--json'], '/repo', runtime)).toBe(0);
    expect((JSON.parse(output.stdout) as FleetSummary).threads).toEqual([]);
  });
});
