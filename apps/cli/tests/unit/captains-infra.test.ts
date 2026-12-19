import { describe, expect, test } from 'bun:test';
import { runCli } from '../../src/cli/app';
import { createTestRuntime } from './helpers';

describe('captains, tasks, jobs, targets, projects, nodes, and telemetry commands', () => {
  test('captains crew / recruit / release use $GALAXIA_CAPTAIN_ID by default', async () => {
    const capId = 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa';
    const threadId = 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb';

    const { runtime, requests, output } = createTestRuntime(
      ({ method, path }) => {
        if (method === 'GET' && path === `/api/captains/${capId}/crew`) {
          return {
            body: [
              {
                id: threadId,
                targetId: 'local-target',
                cwd: '/repo',
                title: 'Crew 1',
                branch: 'feat/crew',
                worktreePath: '/home/dev/.galaxia/worktrees/repo/wt-crew',
                harness: 'claude-code',
                modelKey: 'claude-opus-5-5',
                routeId: 'magpie',
                effort: 'high',
                status: 'idle',
                captainId: capId,
                lastActivityAt: '2026-12-09T23:55:00Z',
                createdAt: '2026-12-09T23:00:00Z',
                updatedAt: '2026-12-09T23:55:00Z',
              },
            ],
          };
        }
        if (method === 'POST' && path === `/api/captains/${capId}/crew`) {
          return {
            body: {
              id: threadId,
              title: 'Crew 1',
              status: 'idle',
              captainId: capId,
            },
          };
        }
        if (method === 'DELETE' && path === `/api/captains/${capId}/crew/${threadId}`) {
          return { status: 204 };
        }
        return { status: 404, body: { error: 'not found' } };
      },
      { env: { GALAXIA_CAPTAIN_ID: capId } }
    );

    expect(await runCli(['node', 'galaxia', 'captains', 'crew'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Crew 1');
    expect(output.stdout).toMatch(/HARNESS\s+WHERE\s+ACTIVE/);
    expect(output.stdout).toContain('wt:wt-crew @feat/crew');

    expect(await runCli(['node', 'galaxia', 'captains', 'recruit', threadId], '/repo', runtime)).toBe(0);
    expect(await runCli(['node', 'galaxia', 'captains', 'release', threadId], '/repo', runtime)).toBe(0);

    expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual([
      `GET /api/captains/${capId}/crew`,
      `GET /api/bots/${capId}/stack`,
      `POST /api/captains/${capId}/crew`,
      `DELETE /api/captains/${capId}/crew/${threadId}`,
    ]);
  });

  test('tasks list and tasks stop call fleet summary and stopTask endpoints', async () => {
    const threadId = '6fabdd86-69ca-4606-944c-39e4482581d4';
    const { runtime, output, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/fleet/summary') {
        return {
          body: {
            totalThreads: 1,
            workingCount: 0,
            waitingCount: 0,
            needsAttentionCount: 0,
            idleCount: 1,
            threads: [],
            captains: [],
            activeTasks: [
              {
                taskId: 'bbdiq097y',
                threadId,
                kind: 'shell',
                title: 'Loop 60 lines',
                status: 'running',
                liveActivity: 'Running in background',
                startedAt: '2026-12-09T23:50:00Z',
              },
            ],
          },
        };
      }
      if (method === 'POST' && path === `/api/threads/${threadId}/tasks/bbdiq097y/stop`) {
        return { status: 204 };
      }
      return { status: 404, body: { error: 'not found' } };
    });

    expect(await runCli(['node', 'galaxia', 'tasks', 'list'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('bbdiq097y');
    expect(output.stdout).toContain('Loop 60 lines');

    expect(
      await runCli(['node', 'galaxia', 'tasks', 'stop', threadId, 'bbdiq097y'], '/repo', runtime)
    ).toBe(0);
    expect(requests.some((r) => r.path.endsWith('/tasks/bbdiq097y/stop'))).toBe(true);
  });

  test('targets list/git, projects list, nodes, gateway, models, quotas, usage, mcp render cleanly', async () => {
    const { runtime, output } = createTestRuntime(({ path }) => {
      switch (path) {
        case '/api/targets':
          return {
            body: [
              {
                id: 'local-target',
                nodeId: 'local-node',
                name: 'Local Machine',
                kind: 'local',
                status: 'online',
                isDefault: true,
                harnesses: [{ harness: 'claude-code', installed: true }],
                createdAt: '2026-12-09T00:00:00Z',
                updatedAt: '2026-12-09T00:00:00Z',
              },
            ],
          };
        case '/api/targets/local-target/git':
          return {
            body: {
              isRepo: true,
              branch: 'main',
              dirty: true,
              files: [{ path: 'apps/cli/src/cli.ts', status: 'added', staged: false }],
              diffs: [],
              totalAdditions: 42,
              totalDeletions: 0,
            },
          };
        case '/api/projects':
          return {
            body: [
              {
                id: 'proj-1',
                name: 'galaxia',
                targetId: 'local-target',
                cwd: '/workspace/galaxia',
                defaultBranch: 'main',
                defaultHarness: 'claude-code',
                createdAt: '2026-12-09T00:00:00Z',
                updatedAt: '2026-12-09T00:00:00Z',
              },
            ],
          };
        case '/api/models':
          return {
            body: [
              {
                id: 'm1',
                key: 'claude-opus-5-5',
                name: 'Claude Opus 5.5',
                provider: 'anthropic',
                routeId: 'magpie',
                routeKind: 'magpie',
                routeLabel: 'Magpie',
                harnesses: ['claude-code'],
                contextWindow: 1000000,
                efforts: ['low', 'medium', 'high', 'max'],
              },
            ],
          };
        case '/api/quotas':
          return {
            body: [
              {
                targetId: 'local-target',
                nodeId: 'local-node',
                provider: 'codex',
                source: 'magpie',
                authState: 'subscription',
                planTier: 'plus',
                windows: [{ id: '5h', label: '5h', usedPercent: 10, leftPercent: 90 }],
                updatedAt: '2026-12-09T23:59:00Z',
              },
            ],
          };
        case '/api/usage':
          return {
            body: {
              range: '7d',
              totals: {
                totalTokens: 150000,
                inputTokens: 100000,
                outputTokens: 50000,
                cacheReadTokens: 0,
                cacheWriteTokens: 0,
                reasoningTokens: 0,
                totalCostUsd: 1.25,
                turnCount: 3,
                threadCount: 2,
              },
              byHarness: [
                {
                  key: 'claude-code',
                  label: 'Claude Code',
                  tokens: 150000,
                  inputTokens: 100000,
                  outputTokens: 50000,
                  cacheTokens: 0,
                  turns: 3,
                  sessions: 2,
                  costUsd: 1.25,
                },
              ],
              byModel: [],
              daily: [],
              turns: [],
            },
          };
        case '/api/mcp-servers':
          return { body: [] };
        default:
          return { status: 404, body: { error: 'not found' } };
      }
    });

    expect(await runCli(['node', 'galaxia', 'targets', 'list'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Local Machine *');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'targets', 'git', 'local-target', '--cwd', '/repo'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Branch: main');
    expect(output.stdout).toContain('apps/cli/src/cli.ts');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'projects', 'list'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('galaxia');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'models', '--harness', 'claude-code'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('claude-opus-5-5');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'quotas'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('5h:90%left');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'usage', '--range', '7d'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('cost=$1.25');

    output.stdout = '';
    expect(await runCli(['node', 'galaxia', 'mcp'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('MCP Servers (0)');
  });
});

describe('galaxia bots crew stack layers', () => {
  test('shows a LAYER column and a restack hint when crew branches are stacked', async () => {
    const capId = '22222222-2222-4222-8222-222222222222';
    const api = '6fabdd86-69ca-4606-944c-39e4482581d4';
    const ui = '7fabdd86-69ca-4606-944c-39e4482581d5';
    const thread = (id: string, title: string, branch: string) => ({
      id, title, branch, status: 'idle', harness: 'claude-code', captainId: capId,
      worktreePath: `/wt/${branch}`, cwd: '/repo', lastActivityAt: '2026-12-09T23:55:00Z',
      createdAt: '2026-12-09T23:00:00Z', updatedAt: '2026-12-09T23:55:00Z',
    });
    const { runtime, output } = createTestRuntime(({ path }) => {
      if (path === `/api/captains/${capId}/crew`) return { body: [thread(api, 'API layer', 'feat/api'), thread(ui, 'UI layer', 'feat/ui')] };
      if (path === `/api/bots/${capId}/stack`) {
        return {
          body: {
            botId: capId,
            layers: [
              { branch: 'feat/api', parent: 'batch/x', ahead: 3, behind: 0, threadId: api, children: ['feat/ui'] },
              { branch: 'feat/ui', parent: 'feat/api', ahead: 1, behind: 2, threadId: ui, needsRestack: true },
            ],
          },
        };
      }
      return { status: 404, body: {} };
    });
    expect(await runCli(['node', 'galaxia', 'bots', 'crew', capId], '/repo', runtime)).toBe(0);
    expect(output.stdout).toMatch(/WHERE\s+LAYER\s+ACTIVE/);
    expect(output.stdout).toContain('on batch/x +3/-0 1 child');
    expect(output.stdout).toContain('on feat/api +1/-2 RESTACK');
    expect(output.stdout).toContain('1 layer behind its parent (feat/ui)');
  });
});
