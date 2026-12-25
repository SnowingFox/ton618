import { describe, expect, test } from 'bun:test';
import type {
  CloudConfig,
  CloudProjectSnapshots,
  CloudSandbox,
  CloudSandboxDetail,
} from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { parseSince } from '../../src/commands/cloud';
import { apiError, plain, ton } from './cloud-fixtures';
import { createTestRuntime, type MockRouteHandler } from './helpers';

const SBX_RUN = 'sbx_aaaa1111bbbb2222cccc3333';
const SBX_END = 'sbx_aaaa9999dddd4444eeee5555';
const REQ_RUN = 'req_4k2p9x7m3q8r1t6v5w0y2z4a';
const REQ_END = 'req_7h3j5k1m9n2p4q6r8s0t1u3v';
const THREAD = '11111111-2222-4333-8444-555555555555';

const running: CloudSandbox = {
  id: SBX_RUN,
  kind: 'thread',
  threadId: THREAD,
  thread: { id: THREAD, code: 'TH-12', title: 'Fix login' },
  projectId: 'proj-web',
  projectName: 'web',
  provider: 'e2b',
  providerLabel: 'E2B',
  serviceId: 'svc_env_default',
  serviceName: 'default',
  requestId: REQ_RUN,
  providerRef: 'i8x2k4p0',
  used: true,
  useCount: 4,
  savesFirst: true,
  size: 'large',
  vcpu: 4,
  memoryMb: 8192,
  diskMb: 40960,
  state: 'running',
  display: 'running',
  busy: true,
  agentConnected: true,
  startedFrom: 'snapshot',
  requestedAt: '2026-12-09T23:40:00Z',
  startedAt: '2026-12-09T23:40:01Z',
  lastRunningAt: '2026-12-09T23:40:01Z',
  expiresAt: '2026-12-10T00:05:00Z',
  runSeconds: 1140,
  meteredAt: '2026-12-09T23:59:00Z',
  costMicros: 41_000,
  runs: 1,
};

const ended: CloudSandbox = {
  ...running,
  id: SBX_END,
  requestId: REQ_END,
  state: 'killed',
  display: 'ended',
  busy: false,
  endReason: 'idle',
  endedAt: '2026-12-09T20:00:00Z',
  requestedAt: '2026-12-09T18:00:00Z',
  runSeconds: 600,
  meteredAt: undefined,
  costMicros: 21_500,
};

const config: CloudConfig = {
  enabled: true,
  provider: {
    id: 'e2b',
    label: 'E2B',
    available: true,
    isolation: 'container',
    pause: true,
    memoryPause: false,
    snapshots: true,
    memorySnapshot: false,
    metrics: true,
    logs: true,
  },
  sizes: [
    { id: 'large', label: 'Large', vcpu: 4, memoryMb: 8192, diskMb: 40960 },
    { id: 'xlarge', label: 'XL', vcpu: 8, memoryMb: 16384, diskMb: 81920 },
  ],
  defaultSize: 'large',
  limits: {
    maxRunning: 5,
    idleAction: 'kill',
    idleAfterSeconds: 300,
    pausedRetentionSeconds: 604_800,
    maxRunSeconds: 86_400,
    snapshotExpireAfterSeconds: 604_800,
  },
  running: 1,
  ratePerHourMicros: 330_000,
  services: [
    { id: 'svc_env_default', name: 'default', provider: 'e2b', providerLabel: 'E2B', available: true },
    { id: 'svc_backup', name: 'backup', provider: 'e2b', providerLabel: 'E2B', available: false },
  ],
};

const detail: CloudSandboxDetail = {
  sandbox: running,
  canManage: true,
  events: [
    { id: 1, sandboxId: SBX_RUN, type: 'requested', toState: 'requested', actorKind: 'turn', requestId: REQ_RUN, at: '2026-12-09T23:40:00Z' },
    {
      id: 2,
      sandboxId: SBX_RUN,
      type: 'create_attempt_failed',
      actorKind: 'provider',
      requestId: REQ_RUN,
      serviceName: 'backup',
      data: { error: '503 capacity' },
      at: '2026-12-09T23:40:00Z',
    },
    {
      id: 3,
      sandboxId: SBX_RUN,
      type: 'created',
      fromState: 'creating',
      toState: 'running',
      actorKind: 'provider',
      requestId: REQ_RUN,
      providerRequestId: 'prov-77',
      data: { started_from: 'snapshot' },
      at: '2026-12-09T23:40:01Z',
    },
  ],
};

const snapshots: CloudProjectSnapshots = {
  projectId: 'proj-web',
  supported: true,
  enabled: true,
  repo: 'github.com/acme/web',
  defaultBranch: 'main',
  expireAfterSeconds: 604_800,
  snapshots: [
    {
      id: 'snp_main',
      repo: 'github.com/acme/web',
      branch: 'main',
      isDefaultBranch: true,
      status: 'ready',
      sourceCommit: 'a1b2c3d4e5f6',
      snapshotAt: '2026-12-09T22:00:00Z',
      lastUsedAt: '2026-12-09T23:40:01Z',
      expiresAt: '2026-12-16T23:40:01Z',
      provider: 'e2b',
      serviceName: 'default',
      sizeBytes: 1_073_741_824,
      hasSnapshot: true,
    },
    {
      id: 'snp_feat',
      repo: 'github.com/acme/web',
      branch: 'feat/pnpm',
      isDefaultBranch: false,
      status: 'failed',
      error: 'setup failed: pnpm install exit 1',
      hasSnapshot: false,
    },
  ],
};

const project = { id: 'proj-web', name: 'web', targetId: '', cwd: '', createdAt: '', updatedAt: '' };

const handler: MockRouteHandler = ({ method, path, query, body }) => {
  if (method === 'GET' && path === '/api/cloud') return { body: config };
  if (method === 'GET' && path === '/api/cloud/sandboxes') {
    if (query.get('threadId') === THREAD) return { body: { sandboxes: [running, ended].slice(0, Number(query.get('limit') ?? 50)) } };
    return { body: { sandboxes: [running, ended], next: query.get('cursor') ? undefined : undefined } };
  }
  if (method === 'GET' && path === `/api/cloud/sandboxes/${SBX_RUN}`) return { body: detail };
  if (method === 'GET' && path === `/api/cloud/sandboxes/${SBX_END}`) return { body: { ...detail, sandbox: ended } };
  if (method === 'POST' && path === `/api/cloud/sandboxes/${SBX_RUN}/kill`) return { body: { ...running, state: 'killing', display: 'ended' } };
  if (method === 'POST' && path === `/api/cloud/sandboxes/${SBX_RUN}/timeout`) {
    return { body: { ...running, expiresAt: '2026-12-10T01:30:00Z', minutes: (body as { minutes: number }).minutes } };
  }
  if (method === 'GET' && path === `/api/cloud/sandboxes/${SBX_RUN}/logs`) {
    return {
      body: {
        lines: [
          { at: '2026-12-09T23:40:02Z', level: 'info', message: 'daemon connected' },
          { at: '2026-12-09T23:41:00Z', level: 'warn', message: 'startup dev not ready' },
        ],
      },
    };
  }
  if (method === 'GET' && path === `/api/threads/${THREAD}/sandbox`) return { body: running };
  if (method === 'GET' && path === '/api/threads/TH-12/activity') {
    return { body: { threadId: THREAD, code: 'TH-12' } };
  }
  if (method === 'GET' && path === '/api/projects') return { body: [project] };
  if (method === 'GET' && path === '/api/projects/proj-web') return { body: project };
  if (method === 'GET' && path === '/api/projects/proj-web/cloud-snapshots') return { body: snapshots };
  if (method === 'GET' && path === '/api/projects/proj-web/cloud-snapshots/snp_feat/log') {
    return { body: { log: 'cloning\npnpm install\nERR_PNPM exit 1' } };
  }
  if (method === 'POST' && path === '/api/projects/proj-web/cloud-snapshots/rebuild') {
    return { body: { ...snapshots.snapshots[0], status: 'queued', branch: (body as { branch?: string }).branch ?? 'main' } };
  }
  return { status: 404, body: { code: 'not_found', error: 'not found' } };
};

describe('ton cloud', () => {
  test('availability names the provider and service, running count, sizes and the idle policy', async () => {
    const { runtime, output } = createTestRuntime(handler);
    expect(await runCli(ton('cloud'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Cloud: on · E2B · default');
    expect(text).toContain('default (up) · backup (down)');
    expect(text).toContain('running:    1 of 5 per workspace');
    expect(text).toContain('large: 4 vCPU, 8 GiB, 40 GiB (default)');
    expect(text).toContain('ends after 5m idle (work is committed and pushed first)');
    expect(text).toContain('snapshots:  yes, deleted after 7d unused');
    expect(text).toContain('pause: files only');

    expect(text).not.toContain('yours:');

    output.stdout = '';
    expect(await runCli(ton('sandbox', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(config);
  });

  test("a person's own number, where they have a limit", async () => {
    const { runtime, output } = createTestRuntime(() => ({ status: 200, body: { ...config, limits: { ...config.limits, maxRunning: 0 }, ownRunning: { running: 15, allowed: 16 } } }));
    expect(await runCli(ton('cloud'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('yours:      15 of 16 sandboxes running, over all workspaces');
  });

  test('availability surfaces template, OS, and interactive capabilities (pty, desktop, ports)', async () => {
    const withDesktop: CloudConfig = {
      ...config,
      provider: {
        ...config.provider!,
        pty: true,
        desktop: true,
        ports: true,
        desktopPort: 6080,
        template: 'ton618-agent',
        os: 'ubuntu-24.04',
      },
    };
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/cloud' ? { body: withDesktop } : { status: 404, body: {} }
    );
    expect(await runCli(ton('cloud'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('template:   ton618-agent (ubuntu-24.04)');
    expect(text).toContain('features:   pty · desktop (:6080) · ports');
  });

  test('Cloud off says so without failing', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/cloud' ? { body: { ...config, enabled: false, services: [], provider: undefined } } : { status: 404, body: {} }
    );
    expect(await runCli(ton('cloud'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain('Cloud: off');
  });

  test('list shows state, thread, service, cost and request id; filters map to the contract query', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('cloud', 'list'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Cloud sandboxes (2):');
    expect(text).toMatch(/ID\s+STATE\s+THREAD\s+PROJECT\s+SERVICE\s+SIZE\s+RAN\s+COST\s+WHEN\s+REQUEST ID/);
    // 1140s metered + 60s live since meteredAt = 20m 0s.
    expect(text).toMatch(new RegExp(`${SBX_RUN}\\s+working\\s+TH-12\\s+web\\s+E2B · default\\s+large\\s+20m 0s\\s+\\$0\\.04\\s+.*${REQ_RUN}`));
    expect(text).toMatch(new RegExp(`${SBX_END}\\s+ended \\(idle\\)\\s+TH-12.*${REQ_END}`));

    requests.length = 0;
    expect(
      await runCli(ton('cloud', 'list', '--state', 'running,paused', '--thread', 'TH-12', '--project', 'web', '--since', '7d', '--limit', '20'), '/repo', runtime)
    ).toBe(0);
    const list = requests.find((r) => r.path === '/api/cloud/sandboxes')!;
    const q = new URLSearchParams(list.query);
    expect(q.get('state')).toBe('running,paused');
    expect(q.get('threadId')).toBe(THREAD);
    expect(q.get('projectId')).toBe('proj-web');
    expect(q.get('from')).toBe('2026-12-03T00:00:00.000Z');
    expect(q.get('limit')).toBe('20');

    expect(await runCli(ton('cloud', 'list', '--state', 'sleeping'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--state must be one of');
  });

  test('show resolves sbx ids, prefixes, request ids and threads; prints the timeline with request ids', async () => {
    const { runtime, output } = createTestRuntime(handler);
    expect(await runCli(ton('cloud', 'show', 'TH-12'), '/repo', runtime)).toBe(0);
    let text = plain(output.stdout);
    expect(text).toContain(`Sandbox ${SBX_RUN} (thread TH-12 "Fix login")`);
    expect(text).toContain(`E2B · default · ${REQ_RUN}`);
    expect(text).toContain('started from snapshot');
    expect(text).toContain('Timeline (3):');
    expect(text).toMatch(/create_attempt_failed\s+-\s+provider\s+req_4k2p9x7m3q8r1t6v5w0y2z4a\s+backup · 503 capacity/);
    expect(text).toContain('provider prov-77');

    output.stdout = '';
    expect(await runCli(ton('cloud', 'show', REQ_END), '/repo', runtime)).toBe(0);
    text = plain(output.stdout);
    expect(text).toContain(`Sandbox ${SBX_END}`);
    expect(text).toContain('ended (idle)');
    expect(text).toContain('Ended when idle');

    output.stdout = '';
    expect(await runCli(ton('cloud', 'show', 'sbx_aaaa1', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout).sandbox.id).toBe(SBX_RUN);

    expect(await runCli(ton('cloud', 'show', 'sbx_aaaa'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Ambiguous sandbox "sbx_aaaa"');
    expect(await runCli(ton('cloud', 'show', 'req_nope'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('No sandbox of yours has request id "req_nope"');
  });

  test('inside a thread, show with no ref means me', async () => {
    const { runtime, output } = createTestRuntime(handler, { env: { TON618_THREAD_ID: THREAD } });
    expect(await runCli(ton('cloud', 'show'), '/repo', runtime)).toBe(0);
    expect(plain(output.stdout)).toContain(`Sandbox ${SBX_RUN}`);
  });

  test('kill needs --yes without a TTY and posts to the live sandbox', async () => {
    const ai = createTestRuntime(handler);
    expect(await runCli(ton('cloud', 'kill', 'TH-12', '--ai'), '/repo', ai.runtime)).toBe(1);
    expect(ai.output.stderr).toContain('without --yes');
    expect(ai.requests.some((r) => r.method === 'POST')).toBe(false);

    const yes = createTestRuntime(handler);
    expect(await runCli(ton('cloud', 'kill', 'TH-12', '--yes'), '/repo', yes.runtime)).toBe(0);
    expect(yes.requests.at(-1)).toMatchObject({
      method: 'POST',
      path: `/api/cloud/sandboxes/${SBX_RUN}/kill`,
      body: { id: SBX_RUN, use: 4, failure: 0, noSave: false },
    });
    expect(plain(yes.output.stdout)).toContain(`Ending sandbox ${SBX_RUN} (E2B · default · ${REQ_RUN})`);
  });

  test('kill asks with the names of the other threads whose work is in a shared sandbox (TON-430)', async () => {
    const asked: string[] = [];
    const ask = async (sharing: Partial<CloudSandbox>) => {
      const { runtime } = createTestRuntime(
        (request) =>
          request.method === 'GET' && request.path === `/api/cloud/sandboxes/${SBX_RUN}`
            ? { body: { ...detail, sandbox: { ...running, ...sharing } } }
            : handler(request),
        { isTTY: true, confirm: async (question) => { asked.push(question); return false; } }
      );
      expect(await runCli(ton('cloud', 'kill', SBX_RUN), '/repo', runtime)).toBe(1);
    };
    await ask({});
    await ask({ sharedWith: [{ id: 'th-2', code: 'TH-13', title: 'Prices' }], sharedHidden: 1 });
    expect(asked[0]).toStartWith(`End sandbox ${SBX_RUN}? Its work is saved first.`);
    expect(asked[1]).toStartWith(`End sandbox ${SBX_RUN}? It holds work of "Fix login", "Prices" and 1 more thread. Every turn that runs in it stops. Its work is saved first.`);
  });

  test('kill says that a paused sandbox may wake up to be saved', async () => {
    const asked: string[] = [];
    const paused: MockRouteHandler = (req) =>
      req.method === 'GET' && req.path === `/api/cloud/sandboxes/${SBX_RUN}`
        ? { body: { ...detail, sandbox: { ...running, state: 'paused', display: 'paused', busy: false } } }
        : handler(req);
    const { runtime, requests } = createTestRuntime(paused, {
      isTTY: true,
      confirm: async (question) => {
        asked.push(question);
        return false;
      },
    });
    expect(await runCli(ton('cloud', 'kill', SBX_RUN), '/repo', runtime)).toBe(1);
    expect(asked.join()).toContain('it may have to wake up for that');
    expect(requests.some((r) => r.method === 'POST')).toBe(false);
  });

  test('extend posts {minutes} and validates the range', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('cloud', 'extend', SBX_RUN, '--minutes', '90'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: `/api/cloud/sandboxes/${SBX_RUN}/timeout`, body: { minutes: 90 } });
    expect(plain(output.stdout)).toContain('stays up until 2026-12-10T01:30:00Z (in 1h 30m 0s)');

    expect(await runCli(ton('cloud', 'extend', SBX_RUN, '--minutes', '500'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--minutes must be a whole number 1..240');
  });

  test('logs prints levels and passes --level', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('cloud', 'logs', SBX_RUN, '--level', 'warn'), '/repo', runtime)).toBe(0);
    expect(new URLSearchParams(requests.at(-1)!.query).get('level')).toBe('warn');
    const text = plain(output.stdout);
    expect(text).toContain('2026-12-09T23:41:00Z  warn   startup dev not ready');
  });

  test('logs -f polls until the sandbox ends, printing each line once', async () => {
    let polls = 0;
    const { runtime, output } = createTestRuntime((req) => {
      if (req.path === `/api/cloud/sandboxes/${SBX_RUN}/logs`) {
        polls += 1;
        const lines = [{ at: '2026-12-09T23:40:02Z', level: 'info', message: 'daemon connected' }];
        if (polls > 1) lines.push({ at: '2026-12-09T23:42:00Z', level: 'info', message: 'turn ended' });
        return { body: { lines } };
      }
      if (req.path === `/api/cloud/sandboxes/${SBX_RUN}`) {
        return { body: polls > 5 ? { ...detail, sandbox: { ...running, state: 'killed', display: 'ended', endReason: 'idle' } } : detail };
      }
      return handler(req);
    });
    expect(await runCli(ton('cloud', 'logs', SBX_RUN, '-f'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text.match(/daemon connected/g)).toHaveLength(1);
    expect(text.match(/turn ended/g)).toHaveLength(1);
    expect(text).toContain('(sandbox ended: Ended when idle)');
  });

  test('snapshot lists branches with expiry and the failing build log; rebuild posts the branch', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('cloud', 'snapshot', 'web'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Cloud snapshots for project web (github.com/acme/web)');
    expect(text).toMatch(/main \*\s+ready\s+a1b2c3d\s+2h ago\s+19m ago\s+in 6d 23h 40m 1s\s+E2B · default\s+1\.0 GB/);
    expect(text).toContain('feat/pnpm: setup failed: pnpm install exit 1');
    expect(text).toContain('Build log (feat/pnpm, last 3 lines):');
    expect(text).toContain('ERR_PNPM exit 1');

    expect(await runCli(ton('cloud', 'snapshot', 'rebuild', 'web', '--branch', 'feat/pnpm'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/projects/proj-web/cloud-snapshots/rebuild',
      body: { branch: 'feat/pnpm' },
    });
    expect(plain(output.stdout)).toContain('Rebuilding the feat/pnpm snapshot of github.com/acme/web (queued)');
  });

  test('API errors keep their hints (credits, missing route)', async () => {
    const credits = createTestRuntime((req) =>
      req.path === `/api/cloud/sandboxes/${SBX_RUN}/timeout` ? apiError(402, 'out_of_credits', 'no credits left') : handler(req)
    );
    expect(await runCli(ton('cloud', 'extend', SBX_RUN), '/repo', credits.runtime)).toBe(1);
    expect(credits.output.stderr).toContain('Out of credits');

    const old = createTestRuntime(() => ({ status: 404, body: { code: 'not_found', error: 'endpoint not found' } }));
    expect(await runCli(ton('cloud'), '/repo', old.runtime)).toBe(1);
    expect(old.output.stderr).toContain('no cloud sandboxes API');
  });

  test('size lists the ladder with the default marked; --set PATCHes it and rejects unknown ids', async () => {
    let patched: unknown;
    const sized: MockRouteHandler = (req) => {
      if (req.method === 'PATCH' && req.path === '/api/cloud/default-size') {
        patched = req.body;
        return { body: { ...config, defaultSize: 'xlarge', workspaceDefaultSize: 'xlarge', deploymentDefaultSize: 'large' } };
      }
      return handler(req);
    };
    const { runtime, output } = createTestRuntime(sized);
    expect(await runCli(ton('cloud', 'size'), '/repo', runtime)).toBe(0);
    let text = plain(output.stdout);
    expect(text).toContain('Default cloud size: large (server default)');
    expect(text).toContain('ton cloud size --set <id>');

    output.stdout = '';
    expect(await runCli(ton('cloud', 'size', '--set', 'xlarge'), '/repo', runtime)).toBe(0);
    expect(patched).toEqual({ size: 'xlarge' });
    text = plain(output.stdout);
    expect(text).toContain('Default cloud size: xlarge (workspace default)');
    expect(text).toContain('Applies to the next sandbox');

    output.stdout = '';
    output.stderr = '';
    expect(await runCli(ton('cloud', 'size', '--set', 'giant'), '/repo', runtime)).not.toBe(0);
    expect(plain(output.stderr + output.stdout)).toContain('Unknown size "giant"');
  });

  test('parseSince accepts s/m/h/d/w and rejects junk', () => {
    const now = new Date('2026-12-10T00:00:00.000Z');
    expect(parseSince('24h', now)).toBe('2026-12-09T00:00:00.000Z');
    expect(parseSince('2w', now)).toBe('2026-11-26T00:00:00.000Z');
    expect(() => parseSince('yesterday', now)).toThrow('--since must look like');
  });

  test('help: ton help cloud and the sandbox alias', async () => {
    const { runtime, output } = createTestRuntime(() => ({ body: {} }));
    expect(await runCli(ton('help', 'sandbox'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('ton cloud');
    expect(text).toContain('cloud show <sbx_id|req_id|TH-n>');
    expect(text).toContain('cloud snapshot rebuild');
    expect(text).toContain('Aliases: "sandbox", "sandboxes".');
  });
});
