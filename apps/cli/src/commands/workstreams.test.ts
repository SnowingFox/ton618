import { describe, expect, test } from 'bun:test';
import type { WorkstreamCard, WorkstreamDetail } from '@ton618/core/protocol';
import { runCli } from '../cli/app';
import { createTestRuntime } from '../../tests/unit/helpers';
import { formatWorkstreamList, formatWorkstreamShow, resolveMemberRefs } from './workstreams';

const WS: WorkstreamDetail = {
  id: 'ws-1',
  title: 'Billing v2',
  status: 'idle',
  harness: 'claude-code',
  modelKey: 'm',
  routeId: 'r',
  effort: 'high',
  targetId: 'tgt-cloud-default',
  cwd: '',
  isCaptain: true,
  captainKind: 'workstream',
  crewCount: 3,
  openCrewCount: 1,
  needsYou: false,
  lastActivityAt: '2026-12-19T10:00:00Z',
  createdAt: '2026-12-19T09:00:00Z',
  updatedAt: '2026-12-19T10:00:00Z',
  createdByUserId: 'u-ana',
  members: [
    { userId: 'u-ana', name: 'Ana Ruiz', email: 'ana@example.com', owner: true },
    { userId: 'u-ben', name: 'Ben Okafor', email: 'ben@example.com' },
  ],
  goal: 'Move every account to Billing v2.',
  cloudAvailable: true,
} as WorkstreamDetail;

const MEMBERS = [
  { userId: 'u-ana', name: 'Ana Ruiz', email: 'ana@example.com', role: 'owner', joinedAt: '' },
  { userId: 'u-ben', name: 'Ben Okafor', email: 'ben@example.com', role: 'member', joinedAt: '' },
  { userId: 'u-chi', name: 'Chi Nguyen', email: 'chi@example.com', role: 'member', joinedAt: '' },
] as const;

describe('ton workstreams (TON-228)', () => {
  test('list formats people and crew', () => {
    const text = formatWorkstreamList([WS as WorkstreamCard], false, new Date('2026-12-19T10:05:00Z'));
    expect(text).toContain('Workstreams (1):');
    expect(text).toContain('Billing v2');
    expect(text).toContain('1/3');
  });

  test('member refs resolve by email, id or name', () => {
    expect(resolveMemberRefs(['chi@example.com', 'u-ben', 'Chi Nguyen'], MEMBERS as never)).toEqual(['u-chi', 'u-ben']);
    expect(() => resolveMemberRefs(['nobody@example.com'], MEMBERS as never)).toThrow();
  });

  test('create posts the goal and resolved members', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/auth/whoami') return { body: { kind: 'user', workspaceId: 'w1', userId: 'u-ana' } };
      if (method === 'GET' && path === '/api/workspaces/w1/members') return { body: MEMBERS };
      if (method === 'POST' && path === '/api/workstreams') return { status: 201, body: WS };
      return { status: 404, body: { code: 'not_found', message: 'nope' } };
    });
    const code = await runCli(
      ['node', 'ton', 'workstreams', 'create', '--name', 'Billing v2', '--goal', 'Move every account', '--member', 'ben@example.com', '--ai'],
      '/repo',
      runtime
    );
    expect(code).toBe(0);
    expect(requests.find((r) => r.method === 'POST' && r.path === '/api/workstreams')?.body).toMatchObject({
      name: 'Billing v2',
      goal: 'Move every account',
      template: 'custom',
      memberUserIds: ['u-ben'],
    });
  });

  test('create allows omitting --goal (TON-242)', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/workstreams') return { status: 201, body: { ...WS, goal: '' } };
      return { status: 404, body: { code: 'not_found', message: 'nope' } };
    });
    const code = await runCli(['node', 'ton', 'workstreams', 'create', '--name', 'Billing v2', '--ai'], '/repo', runtime);
    expect(code).toBe(0);
    const body = requests.find((r) => r.method === 'POST' && r.path === '/api/workstreams')?.body as Record<string, unknown>;
    expect(body).toMatchObject({ name: 'Billing v2', template: 'custom', memberUserIds: [] });
    expect(body.goal).toBeUndefined();
  });

  test('show displays actual runtime for Cloud and device workstreams (TON-321)', async () => {
    const now = new Date('2026-12-19T10:05:00Z');
    const cloudText = formatWorkstreamShow({ ...WS, runOn: 'cloud', cloudAvailable: true }, false, now);
    expect(cloudText).toContain('Runs on: Cloud');
    expect(cloudText).not.toContain('Cloud is off');

    const cloudOffText = formatWorkstreamShow({ ...WS, runOn: 'cloud', cloudAvailable: false }, false, now);
    expect(cloudOffText).toContain('Runs on: Cloud (Cloud is off on this server)');

    const deviceText = formatWorkstreamShow(
      { ...WS, targetId: 'local-target', targetName: 'Local Machine', runOn: undefined, cloudAvailable: false },
      false,
      now
    );
    expect(deviceText).toContain('Runs on: Local Machine');
    expect(deviceText).not.toContain('Runs on: Cloud');
    expect(deviceText).not.toContain('Cloud is off');

    // When targetName isn't returned by an older server, `show` resolves it via /api/targets.
    const { runtime, output } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/workstreams/ws-local') {
        return {
          body: { ...WS, id: 'ws-local', targetId: 'local-target', targetName: undefined, runOn: undefined, cloudAvailable: false },
        };
      }
      if (method === 'GET' && path === '/api/targets') {
        return { body: [{ id: 'local-target', name: 'Local Machine', kind: 'local', status: 'online' }] };
      }
      return { status: 404, body: { code: 'not_found', message: 'nope' } };
    });
    expect(await runCli(['node', 'ton', 'workstreams', 'show', 'ws-local'], '/repo', runtime)).toBe(0);
    expect(output.stdout).toContain('Runs on: Local Machine');
    expect(output.stdout).not.toContain('Runs on: Cloud');
  });

  test('create supports --target and --device for device or Cloud workstreams (TON-321)', async () => {
    const targets = [
      { id: 'local-target', name: 'Local Machine', kind: 'local', status: 'online' },
      { id: 'ssh-box', name: 'Devbox', kind: 'ssh', status: 'online' },
    ];
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/targets') return { body: targets };
      if (method === 'POST' && path === '/api/workstreams') {
        return { status: 201, body: { ...WS, targetId: 'local-target', targetName: 'Local Machine', runOn: undefined } };
      }
      return { status: 404, body: { code: 'not_found', message: 'nope' } };
    });

    expect(
      await runCli(['node', 'ton', 'workstreams', 'create', '--name', 'Mac Room', '--target', 'Local Machine', '--ai'], '/repo', runtime)
    ).toBe(0);
    expect(requests.filter((r) => r.method === 'POST' && r.path === '/api/workstreams').at(-1)?.body).toMatchObject({
      name: 'Mac Room',
      runOn: 'target',
      targetId: 'local-target',
    });

    expect(
      await runCli(['node', 'ton', 'workstreams', 'create', '--name', 'Box Room', '--device', 'ssh-box', '--ai'], '/repo', runtime)
    ).toBe(0);
    expect(requests.filter((r) => r.method === 'POST' && r.path === '/api/workstreams').at(-1)?.body).toMatchObject({
      name: 'Box Room',
      runOn: 'target',
      targetId: 'ssh-box',
    });

    expect(
      await runCli(['node', 'ton', 'workstreams', 'create', '--name', 'Cloud Room', '--target', 'cloud', '--ai'], '/repo', runtime)
    ).toBe(0);
    const cloudBody = requests.filter((r) => r.method === 'POST' && r.path === '/api/workstreams').at(-1)?.body as Record<string, unknown>;
    expect(cloudBody).toMatchObject({ name: 'Cloud Room', runOn: 'cloud' });
    expect(cloudBody.targetId).toBeUndefined();

    // Conflicting flags or --device cloud fail cleanly.
    expect(
      await runCli(['node', 'ton', 'workstreams', 'create', '--name', 'Bad', '--target', 'local-target', '--device', 'ssh-box'], '/repo', runtime)
    ).toBe(1);
    expect(
      await runCli(['node', 'ton', 'workstreams', 'create', '--name', 'Bad', '--device', 'cloud'], '/repo', runtime)
    ).toBe(1);
  });

  test('invite keeps existing members and adds the new one', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'GET' && path === '/api/workstreams/ws-1') return { body: WS };
      if (method === 'GET' && path === '/api/auth/whoami') return { body: { kind: 'user', workspaceId: 'w1', userId: 'u-ana' } };
      if (method === 'GET' && path === '/api/workspaces/w1/members') return { body: MEMBERS };
      if (method === 'PUT' && path === '/api/workstreams/ws-1/members') return { body: WS };
      return { status: 404, body: { code: 'not_found', message: 'nope' } };
    });
    expect(await runCli(['node', 'ton', 'workstreams', 'invite', 'ws-1', 'chi@example.com', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.find((r) => r.method === 'PUT')?.body).toEqual({ userIds: ['u-ben', 'u-chi'] });
    expect(await runCli(['node', 'ton', 'workstreams', 'remove', 'ws-1', 'u-ben', '--ai'], '/repo', runtime)).toBe(0);
    expect(requests.filter((r) => r.method === 'PUT').at(-1)?.body).toEqual({ userIds: [] });
  });

  test('bind-lark binds and unbinds one Lark group (TON-229)', async () => {
    const { runtime, requests } = createTestRuntime(({ method, path }) => {
      if (method === 'PUT' && path === '/api/workstreams/ws-1/chat-binding') {
        return {
          body: {
            available: true,
            provider: 'lark',
            connectorId: 'conn-1',
            externalChatId: 'oc_billing',
            name: 'Billing Room',
          },
        };
      }
      if (method === 'DELETE' && path === '/api/workstreams/ws-1/chat-binding') {
        return { status: 204 };
      }
      return { status: 404, body: { code: 'not_found', message: 'nope' } };
    });

    expect(
      await runCli(
        ['node', 'ton', 'workstreams', 'bind-lark', 'ws-1', 'oc_billing', '--connector', 'conn-1', '--name', 'Billing Room', '--ai'],
        '/repo',
        runtime
      )
    ).toBe(0);
    expect(requests.find((r) => r.method === 'PUT' && r.path === '/api/workstreams/ws-1/chat-binding')?.body).toEqual({
      connectorId: 'conn-1',
      externalChatId: 'oc_billing',
      externalChatName: 'Billing Room',
    });

    expect(
      await runCli(['node', 'ton', 'workstreams', 'bind-lark', 'ws-1', '--unbind', '--ai'], '/repo', runtime)
    ).toBe(0);
    expect(requests.some((r) => r.method === 'DELETE' && r.path === '/api/workstreams/ws-1/chat-binding')).toBe(true);
  });
});

describe('ton workstreams create with a start error', () => {
  test('reports it and exits non-zero', async () => {
    const { runtime, output } = createTestRuntime(({ method, path }) => {
      if (method === 'POST' && path === '/api/workstreams') return { status: 201, body: { ...WS, startError: 'Pick a model for this thread' } };
      return { status: 404, body: { code: 'not_found', message: 'nope' } };
    });
    const code = await runCli(['node', 'ton', 'workstreams', 'create', '--name', 'X', '--goal', 'Y'], '/repo', runtime);
    expect(code).toBe(1);
    expect(output.stdout).toContain("couldn't start: Pick a model");
  });
});
