import type {
  MachineDetail,
  MachinesConfig,
} from '@ton618/core/protocol';

/** Fixed clock for every test runtime (see helpers.ts). */
export const NOW = '2026-12-10T00:00:00.000Z';

export const MACHINE_A = 'a1b2c3d4-0000-4000-8000-000000000001';
export const MACHINE_B = 'a1b2ffff-0000-4000-8000-000000000002';
export const MACHINE_C = 'c9d8e7f6-0000-4000-8000-000000000003';

const base = {
  workspaceId: 'default',
  provider: 'docker' as const,
  stateVersion: 3,
  desiredState: 'ready' as const,
  createdAt: '2026-12-09T00:00:00Z',
  updatedAt: '2026-12-09T23:00:00Z',
};

export const activeMachine: MachineDetail = {
  ...base,
  id: MACHINE_A,
  nodeId: `machine-${MACHINE_A}`,
  name: 'api-box',
  size: 'medium',
  state: 'ready',
  displayStatus: 'active',
  generation: 2,
  lastActiveAt: '2026-12-09T23:59:00Z',
  awakeSince: '2026-12-09T23:00:00Z',
  sleepsInSeconds: null,
  activeLeases: [
    {
      id: 'lease-1',
      machineId: MACHINE_A,
      kind: 'agent_run',
      holder: 'turn-1',
      generation: 2,
      expiresAt: '2026-12-10T00:01:30Z',
      maxUntil: '2026-12-10T06:00:00Z',
      createdAt: '2026-12-09T23:58:00Z',
    },
  ],
  threadId: '11111111-1111-1111-1111-111111111111',
  threadIds: ['11111111-1111-1111-1111-111111111111'],
  threadTitle: 'Fix login flow',
  threadLastActivityAt: '2026-12-09T23:59:00Z',
  checkpoint: {
    id: 'ckpt-aaaa1111',
    machineId: MACHINE_A,
    threadId: '11111111-1111-1111-1111-111111111111',
    kind: 'portable',
    generation: 1,
    reason: 'sleep',
    baseCommit: '0123456789abcdef',
    sizeBytes: 3 * 1024 * 1024,
    fileCount: 12,
    summary: {
      repos: [{ path: '/workspace/api', branch: 'feat/login', unpushedCommits: 2, changedFiles: 3, untrackedFiles: 1 }],
      workspaceFiles: 4,
      sessionBytes: 1024 * 1024,
    },
    status: 'committed',
    createdAt: '2026-12-09T22:00:00Z',
  },
  checkpointExpiresAt: '2026-12-16T23:59:00Z',
};

export const idleMachine: MachineDetail = {
  ...base,
  id: MACHINE_B,
  nodeId: `machine-${MACHINE_B}`,
  name: 'web-box',
  size: 'small',
  state: 'ready',
  displayStatus: 'idle',
  generation: 1,
  lastActiveAt: '2026-12-09T23:59:00Z',
  sleepsInSeconds: 95,
  activeLeases: [],
  threadIds: [],
};

export const sleepingMachine: MachineDetail = {
  ...base,
  id: MACHINE_C,
  nodeId: `machine-${MACHINE_C}`,
  name: 'batch',
  provider: 'cloudflare',
  size: 'large',
  state: 'sleeping',
  displayStatus: 'sleeping',
  generation: 4,
  lastActiveAt: '2026-12-09T21:00:00Z',
  sleptAt: '2026-12-09T22:00:00Z',
  hibernatesAt: '2026-12-10T22:00:00Z',
  activeLeases: [],
  threadId: '33333333-3333-3333-3333-333333333333',
  threadIds: ['33333333-3333-3333-3333-333333333333'],
  threadTitle: 'Nightly batch',
};

export const ALL_MACHINES = [activeMachine, idleMachine, sleepingMachine];

export const MACHINES_CONFIG: MachinesConfig = {
  enabled: true,
  defaultProvider: 'docker',
  sizes: [
    {
      id: 'small',
      label: 'Small',
      vcpu: 1,
      memoryGb: 4,
      diskGb: 64,
      machineMinutesPerMinute: 1,
      hourlyMicros: 100_000,
      minPlan: 'lite',
      diskTier: '64',
    },
    {
      id: 'ultra',
      label: 'Ultra',
      vcpu: 8,
      memoryGb: 32,
      diskGb: 64,
      machineMinutesPerMinute: 8,
      hourlyMicros: 800_000,
      minPlan: 'pro',
      diskTier: '64',
      locked: true,
      lockedReason: 'needs pro plan',
    },
  ],
  providers: [
    {
      id: 'docker',
      available: true,
      isDefault: true,
      capabilities: {
        persistentDisk: true,
        stopStart: true,
        nativeSnapshot: false,
        snapshotTtl: '',
        memorySnapshot: false,
        portForward: true,
        maxVcpu: 16,
        maxMemoryGb: 64,
        maxDiskGb: 256,
        managedLifecycle: true,
        local: true,
      },
    },
  ],
  policy: {
    idleSleepAfterSeconds: 120,
    windDownSeconds: 120,
    hibernateAfterSeconds: 86_400,
    reclaimAfterSeconds: 1_209_600,
    manualKeepAwakeSeconds: 14_400,
    runLeaseMaxSeconds: 21_600,
    checkpointTtlSeconds: 604_800,
  },
};

/** The error envelope `writeError` produces. */
export const apiError = (status: number, code: string, message: string) => ({
  status,
  body: { code, error: message, message },
});

/** What older servers answer for an unknown `/api/*` route. */
export const missingEndpoint = () => apiError(404, 'not_found', 'endpoint not found');

/** Strip ANSI escapes so assertions don't depend on colour. */
export const plain = (s: string): string => s.replace(/\x1B\[[0-9;]*m/g, '');

/** `ton <args...>` argv. */
export const ton = (...args: string[]): string[] => ['node', 'ton', ...args];
