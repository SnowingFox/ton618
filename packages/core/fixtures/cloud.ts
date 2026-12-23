// Cloud sandbox fixtures (TON-203/204): every state the UI must render, two services (one
// unhealthy), a sandbox that failed over, project snapshots in every status. Shapes mirror the
// server exactly (docs/cloud/CONTRACT.md); times are relative to FIXTURE_NOW so screenshots are
// stable. Import from "@ton618/core/fixtures/cloud".

import type {
  CloudAdminOverview,
  CloudConfig,
  CloudProjectSnapshots,
  CloudSnapshot,
  CloudProviderInfo,
  CloudSandbox,
  CloudSandboxDetail,
  CloudSandboxEvent,
  CloudSandboxLogPage,
  CloudSandboxMetric,
  CloudService,
  CloudServiceTestResult,
  CloudSize,
  CloudUsage,
  ThreadCloudChanges,
} from "../protocol/cloud";
import type { ThreadCheckoutStatus, TurnRecord } from "../protocol/targets";

/** 2026-12-18T14:20:00Z: every fixture time is relative to this. */
export const FIXTURE_NOW = Date.parse("2026-12-18T14:20:00Z");

const at = (minutesAgo: number) => new Date(FIXTURE_NOW - minutesAgo * 60_000).toISOString();
const inMin = (minutes: number) => new Date(FIXTURE_NOW + minutes * 60_000).toISOString();

export const fixtureSizes: CloudSize[] = [
  { id: "large", label: "Large", vcpu: 4, memoryMb: 8192, diskMb: 40960 },
  { id: "xlarge", label: "XL", vcpu: 8, memoryMb: 16384, diskMb: 81920 },
];

export const fixtureE2BCapabilities: CloudProviderInfo = {
  id: "e2b",
  label: "E2B",
  available: true,
  isolation: "microvm",
  pause: true,
  keepsPaused: true,
  memoryPause: true,
  snapshots: true,
  memorySnapshot: true,
  metrics: true,
  logs: true,
  pty: true,
  desktop: true,
  ports: true,
  desktopPort: 6080,
  template: "ton618-agent",
  os: "ubuntu-24.04",
};

/** A self-hosted, filesystem-only E2B-compatible endpoint without a desktop stack. */
export const fixtureFsOnlyCapabilities: CloudProviderInfo = {
  ...fixtureE2BCapabilities,
  isolation: "container",
  memoryPause: false,
  memorySnapshot: false,
  metrics: false,
  desktop: false,
  desktopPort: undefined,
  template: "debian-12",
  os: "debian-12",
};

const limits = {
  maxRunning: 5,
  idleAction: "kill" as const,
  idleAfterSeconds: 300,
  pausedRetentionSeconds: 7 * 86400,
  maxRunSeconds: 24 * 3600,
  snapshotExpireAfterSeconds: 7 * 86400,
};

// ---------------------------------------------------------------------------
// GET /api/cloud
// ---------------------------------------------------------------------------

export const fixtureCloudConfigOn: CloudConfig = {
  enabled: true,
  provider: fixtureE2BCapabilities,
  sizes: fixtureSizes,
  defaultSize: "large",
  limits,
  running: 2,
  ratePerHourMicros: 331_200,
  services: [
    { id: "svc_primary", name: "default", provider: "e2b", providerLabel: "E2B", available: true },
    { id: "svc_backup", name: "backup", provider: "e2b", providerLabel: "E2B", available: false },
  ],
};

export const fixtureCloudConfigOff: CloudConfig = {
  enabled: false,
  sizes: fixtureSizes,
  defaultSize: "large",
  limits,
  running: 0,
  ratePerHourMicros: 0,
  services: [],
};

export const fixtureCloudConfigProblem: CloudConfig = {
  ...fixtureCloudConfigOn,
  running: 0,
  provider: { ...fixtureE2BCapabilities, available: false, problem: "E2B endpoint unreachable" },
  services: [
    { id: "svc_primary", name: "default", provider: "e2b", providerLabel: "E2B", available: false },
    { id: "svc_backup", name: "backup", provider: "e2b", providerLabel: "E2B", available: false },
  ],
};

// ---------------------------------------------------------------------------
// Sandboxes: one per state the UI renders
// ---------------------------------------------------------------------------

const base = {
  workspaceId: "ws_default",
  ownerUserId: "usr_owner",
  ownerName: "Snow",
  kind: "thread" as const,
  provider: "e2b",
  providerLabel: "E2B",
  serviceId: "svc_primary",
  serviceName: "default",
  region: "us-east-1",
  template: "ton618-agent:0.3.0",
  size: "large",
  vcpu: 4,
  memoryMb: 8192,
  diskMb: 40960,
  projectId: "prj_web",
  projectName: "acme/web",
  runs: 1,
  attempts: 1,
};

function sb(p: Partial<CloudSandbox> & Pick<CloudSandbox, "id" | "state" | "display" | "requestId">): CloudSandbox {
  return { ...base, requestedAt: at(10), runSeconds: 0, costMicros: 0, ...p } as CloudSandbox;
}

export const fixtureSandboxRequested = sb({
  id: "sbx_01requested0000000000000",
  requestId: "req_8m2kq4h7v1xz3c9b0n5t6p2r",
  state: "requested",
  display: "starting",
  threadId: "thr_req",
  thread: { id: "thr_req", code: "TH-2740", title: "Add rate limiting to the public API" },
  requestedAt: at(0.1),
  runs: 0,
});

export const fixtureSandboxCreating = sb({
  id: "sbx_01creating00000000000000",
  requestId: "req_b4n9x2k7q1m8v3c6z0h5t2p4",
  state: "creating",
  display: "starting",
  threadId: "thr_creating",
  thread: { id: "thr_creating", code: "TH-2739", title: "Fix flaky checkout test" },
  startedFrom: "snapshot",
  requestedAt: at(0.3),
  runs: 0,
});

export const fixtureSandboxResuming = sb({
  id: "sbx_01resuming00000000000000",
  requestId: "req_q7v2m9k4x1n8c3b6z0t5h2p7",
  providerRef: "i8k2m4q6v9x1c3b5",
  state: "resuming",
  display: "starting",
  threadId: "thr_resuming",
  thread: { id: "thr_resuming", code: "TH-2718", title: "Migrate billing webhooks" },
  startedFrom: "snapshot",
  requestedAt: at(95),
  startedAt: at(94),
  lastRunningAt: at(94),
  pausedAt: at(50),
  runSeconds: 2470,
  meteredAt: at(50),
  costMicros: 227_000,
  runs: 1,
  pauseMode: "full",
});

export const fixtureSandboxRunningBusy = sb({
  id: "sbx_01runbusy000000000000000",
  requestId: "req_7x3k9m2q8v4n1c6b5z0h2t7p",
  providerRef: "ix0f9m2a7k4q1z8c",
  state: "running",
  display: "running",
  busy: true,
  agentConnected: true,
  threadId: "thr_busy",
  thread: { id: "thr_busy", code: "TH-2731", title: "Fix login redirect loop" },
  startedFrom: "snapshot",
  requestedAt: at(12.1),
  startedAt: at(12),
  lastRunningAt: at(12),
  lastActiveAt: at(0.5),
  expiresAt: inMin(15),
  runSeconds: 690,
  meteredAt: at(0.5),
  costMicros: 63_500,
});

export const fixtureSandboxRunningIdle = sb({
  id: "sbx_01runidle000000000000000",
  requestId: "req_c2m8x4k9q1v7n3b6z5h0t2p8",
  providerRef: "j3v7k1m9q2x5c8b4",
  state: "running",
  display: "running",
  busy: false,
  agentConnected: true,
  threadId: "thr_idle",
  thread: { id: "thr_idle", code: "TH-2727", title: "Bump React to 19.2" },
  startedFrom: "snapshot",
  requestedAt: at(31),
  startedAt: at(30.8),
  lastRunningAt: at(30.8),
  lastActiveAt: at(2),
  expiresAt: inMin(3),
  runSeconds: 1790,
  meteredAt: at(1),
  costMicros: 164_700,
});

/** The one pause example: paused by its owner (idle sandboxes end by default, E2B onTimeout=kill). */
export const fixtureSandboxPaused = sb({
  id: "sbx_01paused0000000000000000",
  requestId: "req_n5q1v8k3x9m2c7b4z6h0t1p5",
  providerRef: "k9x2m5q8v1c4b7z3",
  state: "paused",
  display: "paused",
  pauseMode: "full",
  threadId: "thr_paused",
  thread: { id: "thr_paused", code: "TH-2712", title: "Refactor auth middleware" },
  startedFrom: "template",
  requestedAt: at(180),
  startedAt: at(179),
  lastRunningAt: at(120),
  lastActiveAt: at(70),
  pausedAt: at(65),
  expiresAt: inMin(7 * 24 * 60 - 65),
  runSeconds: 4800,
  meteredAt: at(65),
  costMicros: 441_600,
  runs: 2,
});

export const fixtureSandboxUnavailable = sb({
  id: "sbx_01unavail000000000000000",
  requestId: "req_h3k8v1m6x2q9n4c7b0z5t3p6",
  providerRef: "m4q7v1x9k2c5b8z3",
  serviceId: "svc_backup",
  serviceName: "backup",
  state: "running",
  display: "unavailable",
  unavailable: true,
  serviceProblem: "E2B · backup is unreachable (3 failed checks)",
  threadId: "thr_unavail",
  thread: { id: "thr_unavail", code: "TH-2705", title: "Generate API docs" },
  startedFrom: "snapshot",
  requestedAt: at(40),
  startedAt: at(39.5),
  lastRunningAt: at(39.5),
  lastActiveAt: at(31),
  runSeconds: 510,
  meteredAt: at(31),
  costMicros: 46_900,
});

/** Created on the second service after the first one refused (attempts = 2). */
export const fixtureSandboxFailedOver = sb({
  id: "sbx_01failover00000000000000",
  requestId: "req_v9m3k7x1q5n2c8b4z6h0t3p9",
  providerRef: "p2x8m4q1v7k3c9b5",
  serviceId: "svc_backup",
  serviceName: "backup",
  attempts: 2,
  state: "running",
  display: "running",
  busy: true,
  agentConnected: true,
  threadId: "thr_failover",
  thread: { id: "thr_failover", code: "TH-2735", title: "Upgrade Postgres driver" },
  startedFrom: "template",
  requestedAt: at(6),
  startedAt: at(5.6),
  lastRunningAt: at(5.6),
  lastActiveAt: at(0.2),
  expiresAt: inMin(15),
  runSeconds: 320,
  meteredAt: at(0.2),
  costMicros: 29_400,
});

/** The default story: the sandbox ended at the idle timeout after its turn (E2B onTimeout=kill). */
export const fixtureSandboxEndedIdle = sb({
  id: "sbx_01endidle00000000000000",
  template: "acme-web:main",
  requestId: "req_k1x7m3q9v5n2c8b4z6h0t7p1",
  providerRef: "q5v1k8m2x6c9b3z7",
  state: "killed",
  display: "ended",
  endReason: "idle",
  threadId: "thr_old",
  thread: { id: "thr_old", code: "TH-2601", title: "Bump eslint to v10" },
  startedFrom: "snapshot",
  requestedAt: at(9 * 24 * 60),
  startedAt: at(9 * 24 * 60 - 0.1),
  lastRunningAt: at(9 * 24 * 60 - 0.1),
  lastActiveAt: at(9 * 24 * 60 - 7),
  endedAt: at(9 * 24 * 60 - 12),
  runSeconds: 712,
  meteredAt: at(9 * 24 * 60 - 12),
  costMicros: 65_500,
});

/** Kept for older imports: the default ended story is now the idle timeout. */
export const fixtureSandboxKilledRetention = fixtureSandboxEndedIdle;

/** TH-2731's previous sandbox: ended at the idle timeout; the next turn started the running one from the snapshot. */
export const fixtureSandboxEndedIdlePrev = sb({
  id: "sbx_01endprev00000000000000",
  template: "acme-web:main",
  requestId: "req_w2n6k9q3v7x1m5c8b4z0h3t6",
  providerRef: "t4m8q2v6k1x9c3b7",
  state: "killed",
  display: "ended",
  endReason: "idle",
  threadId: "thr_busy",
  thread: { id: "thr_busy", code: "TH-2731", title: "Fix login redirect loop" },
  startedFrom: "snapshot",
  requestedAt: at(95),
  startedAt: at(94.9),
  lastRunningAt: at(94.9),
  lastActiveAt: at(52),
  endedAt: at(47),
  runSeconds: 2870,
  meteredAt: at(47),
  costMicros: 264_000,
});

export const fixtureSandboxKilledByUser = sb({
  id: "sbx_01killusr000000000000000",
  requestId: "req_x6m2k9q3v8n1c7b5z4h0t6p2",
  providerRef: "r8k3m6q9v2x5c1b7",
  state: "killed",
  display: "ended",
  endReason: "request",
  threadId: "thr_flaky",
  thread: { id: "thr_flaky", code: "TH-2688", title: "Flaky e2e on checkout" },
  size: "xlarge",
  vcpu: 8,
  memoryMb: 16384,
  diskMb: 81920,
  requestedAt: at(26 * 60),
  startedAt: at(26 * 60 - 0.5),
  endedAt: at(24 * 60),
  runSeconds: 7380,
  meteredAt: at(24 * 60),
  costMicros: 1_358_000,
  runs: 3,
});

export const fixtureSandboxKilledMoved = sb({
  id: "sbx_01killmov000000000000000",
  requestId: "req_m8q4k1x7v3n9c2b6z5h0t8p4",
  state: "killed",
  display: "ended",
  endReason: "moved",
  threadId: "thr_moved",
  thread: { id: "thr_moved", code: "TH-2650", title: "Investigate memory leak" },
  requestedAt: at(3 * 24 * 60),
  startedAt: at(3 * 24 * 60 - 1),
  endedAt: at(3 * 24 * 60 - 40),
  runSeconds: 2340,
  meteredAt: at(3 * 24 * 60 - 40),
  costMicros: 215_300,
});

export const fixtureSandboxFailedCredits = sb({
  id: "sbx_01failcred00000000000000",
  requestId: "req_q3v9m5k1x7n4c8b2z6h0t9p3",
  state: "failed",
  display: "failed",
  endReason: "out_of_credits",
  error: "Out of credits",
  threadId: "thr_credits",
  thread: { id: "thr_credits", code: "TH-2677", title: "Add Sentry release step" },
  requestedAt: at(2 * 24 * 60),
  endedAt: at(2 * 24 * 60),
  runs: 0,
  attempts: 0,
});

export const fixtureSandboxFailedCreate = sb({
  id: "sbx_01failcrt00000000000000",
  requestId: "req_z4k8m2q6v9x1n5c3b7h0t4p8",
  state: "failed",
  display: "failed",
  endReason: "create_failed",
  error: "Every service refused the sandbox: default 503 (capacity), backup timed out",
  attempts: 2,
  threadId: "thr_createfail",
  thread: { id: "thr_createfail", code: "TH-2670", title: "Port CLI to Bun" },
  requestedAt: at(4 * 24 * 60),
  endedAt: at(4 * 24 * 60 - 0.5),
  runs: 0,
});

export const fixtureSandboxPrebuild = sb({
  id: "sbx_01prebuild0000000000000",
  requestId: "req_p6x2m8k4q1v9n3c7b5z0h6t2",
  providerRef: "s1m7q3v9k5x2c8b4",
  kind: "prebuild",
  state: "running",
  display: "running",
  busy: true,
  agentConnected: true,
  startedFrom: "template",
  requestedAt: at(1.3),
  startedAt: at(1.2),
  lastRunningAt: at(1.2),
  runSeconds: 60,
  meteredAt: at(0.2),
  costMicros: 5_500,
});

/** Every sandbox fixture, newest first (the list order). */
export const fixtureSandboxes: CloudSandbox[] = [
  fixtureSandboxRequested,
  fixtureSandboxCreating,
  fixtureSandboxPrebuild,
  fixtureSandboxFailedOver,
  fixtureSandboxRunningBusy,
  fixtureSandboxRunningIdle,
  fixtureSandboxUnavailable,
  fixtureSandboxEndedIdlePrev,
  fixtureSandboxPaused,
  fixtureSandboxKilledByUser,
  fixtureSandboxFailedCredits,
  fixtureSandboxKilledMoved,
  fixtureSandboxFailedCreate,
  fixtureSandboxEndedIdle,
];

// ---------------------------------------------------------------------------
// Timelines
// ---------------------------------------------------------------------------

function ev(id: number, sandboxId: string, requestId: string, minutesAgo: number, e: Partial<CloudSandboxEvent>): CloudSandboxEvent {
  return {
    id,
    sandboxId,
    type: "updated",
    actorKind: "system",
    requestId,
    serviceId: "svc_primary",
    serviceName: "default",
    at: at(minutesAgo),
    ...e,
  } as CloudSandboxEvent;
}

const busy = fixtureSandboxRunningBusy;
export const fixtureDetailRunningBusy: CloudSandboxDetail = {
  sandbox: busy,
  canManage: true,
  provider: fixtureE2BCapabilities,
  events: [
    ev(1, busy.id, busy.requestId, 12.1, { type: "requested", toState: "requested", actorKind: "turn", turnId: "trn_1", actorName: "Snow" }),
    ev(2, busy.id, busy.requestId, 12.05, { type: "creating", fromState: "requested", toState: "creating", data: { started_from: "snapshot", snapshot_ref: "acme/ton618-prj-web:default" } }),
    ev(3, busy.id, busy.requestId, 12, {
      type: "created",
      fromState: "creating",
      toState: "running",
      actorKind: "provider",
      run: 1,
      providerRequestId: "e2b-7f3a9c21",
      data: { duration_ms: 910, template: "ton618-agent:0.3.0", started_from: "snapshot" },
    }),
    ev(4, busy.id, busy.requestId, 11.95, { type: "agent_connected", run: 1 }),
    ev(5, busy.id, busy.requestId, 11.9, { type: "turn_started", actorKind: "turn", turnId: "trn_1" }),
    ev(6, busy.id, busy.requestId, 4.5, { type: "turn_ended", actorKind: "turn", turnId: "trn_1", data: { duration_ms: 446_000 } }),
    ev(7, busy.id, busy.requestId, 0.6, { type: "turn_started", actorKind: "turn", turnId: "trn_2" }),
  ],
};

const paused = fixtureSandboxPaused;
export const fixtureDetailPaused: CloudSandboxDetail = {
  sandbox: paused,
  canManage: true,
  provider: fixtureE2BCapabilities,
  events: [
    ev(11, paused.id, paused.requestId, 180, { type: "requested", toState: "requested", actorKind: "turn", turnId: "trn_a" }),
    ev(12, paused.id, paused.requestId, 179.9, { type: "creating", fromState: "requested", toState: "creating", data: { started_from: "template" } }),
    ev(13, paused.id, paused.requestId, 179, { type: "created", fromState: "creating", toState: "running", actorKind: "provider", run: 1, data: { duration_ms: 1240 } }),
    ev(14, paused.id, paused.requestId, 178.9, { type: "setup_started", data: { repo: "acme/web" } }),
    ev(15, paused.id, paused.requestId, 176, { type: "setup_finished", data: { ok: true, warnings: 0, duration_ms: 172_000 } }),
    ev(16, paused.id, paused.requestId, 150, { type: "paused", fromState: "pausing", toState: "paused", actorKind: "user", actorId: "usr_owner", actorName: "Snow", reason: "request", run: 1, requestId: "req_u7m3k9q1v5x2n8c4b6z0h7t3", data: { pause_mode: "full", run_ms: 1_740_000, vcpu: 4, memory_mb: 8192 } }),
    ev(17, paused.id, paused.requestId, 120, { type: "resumed", fromState: "resuming", toState: "running", actorKind: "turn", turnId: "trn_b", run: 2, data: { resume_mode: "restore", duration_ms: 1100 } }),
    ev(18, paused.id, paused.requestId, 70, { type: "turn_ended", actorKind: "turn", turnId: "trn_b" }),
    ev(19, paused.id, paused.requestId, 65, { type: "paused", fromState: "pausing", toState: "paused", actorKind: "user", actorId: "usr_owner", actorName: "Snow", reason: "request", run: 2, requestId: "req_u1q5k8m2v9x3n7c6b4z0h1t8", data: { pause_mode: "full", run_ms: 3_060_000 } }),
  ],
};

const fo = fixtureSandboxFailedOver;
export const fixtureDetailFailedOver: CloudSandboxDetail = {
  sandbox: fo,
  canManage: true,
  provider: fixtureE2BCapabilities,
  events: [
    ev(21, fo.id, fo.requestId, 6, { type: "requested", toState: "requested", actorKind: "turn", turnId: "trn_f" }),
    ev(22, fo.id, fo.requestId, 5.95, { type: "creating", fromState: "requested", toState: "creating" }),
    ev(23, fo.id, fo.requestId, 5.8, {
      type: "create_attempt_failed",
      actorKind: "provider",
      providerRequestId: "e2b-1c9d77aa",
      data: { error: "503 Service Unavailable: no capacity", retryable: true, attempt: 1, status: 503 },
    }),
    ev(24, fo.id, fo.requestId, 5.6, {
      type: "created",
      fromState: "creating",
      toState: "running",
      actorKind: "provider",
      run: 1,
      serviceId: "svc_backup",
      serviceName: "backup",
      data: { attempt: 2, duration_ms: 2300, started_from: "template", reason: "project snapshot is on default" },
    }),
    ev(25, fo.id, fo.requestId, 5.5, { type: "agent_connected", run: 1, serviceId: "svc_backup", serviceName: "backup" }),
  ],
};

const cf = fixtureSandboxFailedCreate;
export const fixtureDetailFailedCreate: CloudSandboxDetail = {
  sandbox: cf,
  canManage: true,
  provider: fixtureE2BCapabilities,
  events: [
    ev(31, cf.id, cf.requestId, 4 * 24 * 60, { type: "requested", toState: "requested", actorKind: "turn" }),
    ev(32, cf.id, cf.requestId, 4 * 24 * 60 - 0.1, { type: "creating", fromState: "requested", toState: "creating" }),
    ev(33, cf.id, cf.requestId, 4 * 24 * 60 - 0.2, { type: "create_attempt_failed", actorKind: "provider", data: { error: "503 (capacity)", retryable: true, attempt: 1 } }),
    ev(34, cf.id, cf.requestId, 4 * 24 * 60 - 0.5, {
      type: "create_attempt_failed",
      actorKind: "provider",
      serviceId: "svc_backup",
      serviceName: "backup",
      data: { error: "timed out after 60s", retryable: true, attempt: 2 },
    }),
    ev(35, cf.id, cf.requestId, 4 * 24 * 60 - 0.5, { type: "create_failed", fromState: "creating", toState: "failed", reason: "create_failed" }),
  ],
};

const un = fixtureSandboxUnavailable;
export const fixtureDetailUnavailable: CloudSandboxDetail = {
  sandbox: un,
  canManage: true,
  provider: fixtureFsOnlyCapabilities,
  events: [
    ev(40, un.id, un.requestId, 40, { type: "requested", toState: "requested", actorKind: "turn", turnId: "trn_u1", serviceId: "svc_backup", serviceName: "backup" }),
    ev(41, un.id, un.requestId, 39.5, { type: "created", fromState: "creating", toState: "running", actorKind: "provider", run: 1, serviceId: "svc_backup", serviceName: "backup", data: { started_from: "snapshot", duration_ms: 1700 } }),
    ev(44, un.id, un.requestId, 39.4, { type: "turn_started", actorKind: "turn", turnId: "trn_u1", serviceId: "svc_backup", serviceName: "backup" }),
    ev(45, un.id, un.requestId, 31, { type: "turn_ended", actorKind: "turn", turnId: "trn_u1", serviceId: "svc_backup", serviceName: "backup", data: { duration_ms: 504_000 } }),
    ev(43, un.id, un.requestId, 30, { type: "service_unavailable", serviceId: "svc_backup", serviceName: "backup", data: { error: "connect: connection refused" } }),
  ],
};

export const fixtureDetailKilled: CloudSandboxDetail = {
  sandbox: fixtureSandboxKilledByUser,
  canManage: true,
  provider: fixtureE2BCapabilities,
  events: [
    ev(51, fixtureSandboxKilledByUser.id, fixtureSandboxKilledByUser.requestId, 26 * 60, { type: "created", toState: "running", actorKind: "provider", run: 1 }),
    ev(52, fixtureSandboxKilledByUser.id, fixtureSandboxKilledByUser.requestId, 24 * 60 + 0.1, { type: "killing", fromState: "running", toState: "killing", actorKind: "user", actorName: "Snow", reason: "request", requestId: "req_u2k8m4q9v1x6n3c7b5z0h2t1" }),
    ev(53, fixtureSandboxKilledByUser.id, fixtureSandboxKilledByUser.requestId, 24 * 60, { type: "killed", fromState: "killing", toState: "killed", actorKind: "provider", reason: "request", data: { run_ms: 7_380_000 } }),
  ],
};

function endedIdleEvents(s: CloudSandbox, firstId: number, startMin: number, turnMin: number, endMin: number, branch: string, turnId: string): CloudSandboxEvent[] {
  return [
    ev(firstId, s.id, s.requestId, startMin, { type: "requested", toState: "requested", actorKind: "turn", turnId }),
    ev(firstId + 1, s.id, s.requestId, startMin - 0.05, { type: "creating", fromState: "requested", toState: "creating", data: { started_from: "snapshot" } }),
    ev(firstId + 2, s.id, s.requestId, startMin - 0.1, { type: "created", fromState: "creating", toState: "running", actorKind: "provider", run: 1, data: { started_from: "snapshot", template: "acme-web:main", duration_ms: 880 } }),
    ev(firstId + 3, s.id, s.requestId, startMin - 0.12, { type: "agent_connected", run: 1 }),
    ev(firstId + 4, s.id, s.requestId, startMin - 0.15, { type: "turn_started", actorKind: "turn", turnId }),
    ev(firstId + 5, s.id, s.requestId, turnMin, { type: "turn_ended", actorKind: "turn", turnId, data: { duration_ms: Math.round((startMin - 0.15 - turnMin) * 60_000) } }),
    ev(firstId + 6, s.id, s.requestId, endMin + 0.05, { type: "wip_pushed", actorKind: "system", data: { branch, commit: "5d1e9a07c3b2" } }),
    ev(firstId + 7, s.id, s.requestId, endMin + 0.02, { type: "killing", fromState: "running", toState: "killing", actorKind: "policy", reason: "idle" }),
    ev(firstId + 8, s.id, s.requestId, endMin, { type: "killed", fromState: "killing", toState: "killed", actorKind: "provider", reason: "idle", data: { run_ms: s.runSeconds * 1000 } }),
  ];
}

/** Default story: ran a turn, idled 5 min, work saved, ended at the idle timeout. */
export const fixtureDetailEndedIdle: CloudSandboxDetail = {
  sandbox: fixtureSandboxEndedIdle,
  canManage: true,
  provider: fixtureE2BCapabilities,
  events: endedIdleEvents(fixtureSandboxEndedIdle, 61, 9 * 24 * 60, 9 * 24 * 60 - 7, 9 * 24 * 60 - 12, "ton/eslint-10", "trn_e1"),
};

/** TH-2731's earlier sandbox: ended idle; the next turn started a new one from the snapshot. */
export const fixtureDetailEndedIdlePrev: CloudSandboxDetail = {
  sandbox: fixtureSandboxEndedIdlePrev,
  canManage: true,
  provider: fixtureE2BCapabilities,
  events: endedIdleEvents(fixtureSandboxEndedIdlePrev, 71, 95, 52, 47, "ton/fix-login", "trn_0"),
};

/** Kept for older imports. */
export const fixtureDetailKilledRetention = fixtureDetailEndedIdle;

export const fixtureMetrics: CloudSandboxMetric[] = Array.from({ length: 20 }, (_, i) => ({
  at: at((19 - i) * 0.5),
  cpuCount: 4,
  cpuUsedPct: [8, 14, 29, 44, 58, 49, 34, 22, 18, 31, 64, 72, 55, 41, 28, 36, 48, 39, 24, 19][i] ?? 18,
  memUsed: (1.2 + i * 0.045) * 1024 ** 3,
  memTotal: 8 * 1024 ** 3,
  diskUsed: 7.8 * 1024 ** 3,
  diskTotal: 40 * 1024 ** 3,
}));

export const fixtureMetricsIdle: CloudSandboxMetric[] = Array.from({ length: 20 }, (_, i) => ({
  at: at((19 - i) * 0.5),
  cpuCount: 4,
  cpuUsedPct: [14, 12, 11, 9, 8, 6, 4, 3, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1][i] ?? 1,
  memUsed: 0.52 * 1024 ** 3,
  memTotal: 8 * 1024 ** 3,
  diskUsed: 7.8 * 1024 ** 3,
  diskTotal: 40 * 1024 ** 3,
}));

export const fixtureLogs: CloudSandboxLogPage = {
  lines: [
    { at: at(12), level: "info", message: "Sandbox started from template ton618-agent:0.3.0" },
    { at: at(11.95), level: "info", message: "envd ready on :49983" },
    { at: at(3), level: "warn", message: "Outbound connection limit at 80%" },
  ],
};

// ---------------------------------------------------------------------------
// Snapshots (git-keyed): every status, default branch first
// ---------------------------------------------------------------------------

const EXPIRE_AFTER_MIN = 7 * 24 * 60;
const snapBase = {
  repo: "github.com/acme/web",
  provider: "e2b",
  serviceId: "svc_primary",
  serviceName: "default",
  size: "large",
};

export const fixtureSnapshotMainReady: CloudSnapshot = {
  ...snapBase,
  id: "snp_main0000000000",
  branch: "main",
  isDefaultBranch: true,
  status: "ready",
  hasSnapshot: true,
  sourceCommit: "a1b2c3d4e5f6",
  sizeBytes: 1.2 * 1024 ** 3,
  snapshotAt: at(120),
  lastUsedAt: at(12),
  expiresAt: inMin(EXPIRE_AFTER_MIN - 12),
  trigger: "config",
  buildStartedAt: at(126),
  buildFinishedAt: at(120),
};

export const fixtureSnapshotMainBuilding: CloudSnapshot = {
  ...fixtureSnapshotMainReady,
  status: "building",
  trigger: "lockfile",
  buildSandboxId: fixtureSandboxPrebuild.id,
  buildStartedAt: at(1.2),
  buildFinishedAt: undefined,
};

export const fixtureSnapshotBranchReady: CloudSnapshot = {
  ...snapBase,
  id: "snp_feat0000000000",
  branch: "ton/react-19",
  isDefaultBranch: false,
  status: "ready",
  hasSnapshot: true,
  sourceCommit: "9f8e7d6c5b4a",
  sizeBytes: 1.3 * 1024 ** 3,
  snapshotAt: at(3 * 24 * 60),
  lastUsedAt: at(2 * 24 * 60),
  expiresAt: inMin(EXPIRE_AFTER_MIN - 2 * 24 * 60),
  trigger: "branch",
};

export const fixtureSnapshotBranchFailed: CloudSnapshot = {
  ...snapBase,
  id: "snp_fail0000000000",
  branch: "ton/pnpm-10",
  isDefaultBranch: false,
  status: "failed",
  hasSnapshot: false,
  trigger: "branch",
  buildStartedAt: at(40),
  buildFinishedAt: at(31),
  error: "initialize failed: pnpm install exited 1",
};

export const fixtureSnapshotBranchMissing: CloudSnapshot = {
  ...snapBase,
  id: "snp_miss0000000000",
  branch: "ton/old-experiment",
  isDefaultBranch: false,
  status: "missing",
  hasSnapshot: false,
  sourceCommit: "1b2c3d4e5f60",
  snapshotAt: at(5 * 24 * 60),
  lastUsedAt: at(5 * 24 * 60),
  expiresAt: inMin(EXPIRE_AFTER_MIN - 5 * 24 * 60),
  error: "The service no longer has this snapshot",
};

export const fixtureSnapshotMainNone: CloudSnapshot = {
  ...snapBase,
  id: "snp_none0000000000",
  branch: "main",
  isDefaultBranch: true,
  status: "none",
  hasSnapshot: false,
};

/** GET /api/projects/{id}/cloud-snapshots: a busy repo. */
export const fixtureProjectSnapshots: CloudProjectSnapshots = {
  projectId: "prj_web",
  supported: true,
  enabled: true,
  repo: "github.com/acme/web",
  defaultBranch: "main",
  expireAfterSeconds: 7 * 86400,
  snapshots: [fixtureSnapshotMainReady, fixtureSnapshotBranchReady, fixtureSnapshotBranchFailed, fixtureSnapshotBranchMissing],
};

export const fixtureProjectSnapshotsBuilding: CloudProjectSnapshots = {
  ...fixtureProjectSnapshots,
  snapshots: [fixtureSnapshotMainBuilding, fixtureSnapshotBranchReady],
};

export const fixtureProjectSnapshotsEmpty: CloudProjectSnapshots = {
  ...fixtureProjectSnapshots,
  snapshots: [fixtureSnapshotMainNone],
};

export const fixtureProjectSnapshotsUnsupported: CloudProjectSnapshots = {
  projectId: "prj_web",
  supported: false,
  enabled: true,
  repo: "github.com/acme/web",
  defaultBranch: "main",
  expireAfterSeconds: 7 * 86400,
  snapshots: [],
};

// ---------------------------------------------------------------------------
// Admin: two services, one unhealthy
// ---------------------------------------------------------------------------

export const fixtureServicePrimary: CloudService = {
  id: "svc_primary",
  name: "default",
  provider: "e2b",
  providerLabel: "E2B",
  enabled: true,
  priority: 0,
  maxRunning: 50,
  source: "env",
  e2b: {
    apiUrl: "https://api.e2b.app",
    domain: "e2b.app",
    memorySnapshots: "auto",
    template: "ton618-agent",
    desktop: "auto",
    desktopPort: 6080,
  },
  apiKeySet: true,
  apiKeyHint: "…3f9a",
  capabilities: fixtureE2BCapabilities,
  health: "healthy",
  lastCheckedAt: at(0.3),
  latencyMs: 142,
  consecutiveFailures: 0,
  running: 6,
  createdAt: at(10 * 24 * 60),
  updatedAt: at(0.3),
};

export const fixtureServiceBackup: CloudService = {
  id: "svc_backup",
  name: "backup",
  provider: "e2b",
  providerLabel: "E2B",
  enabled: true,
  priority: 1,
  maxRunning: 20,
  source: "db",
  e2b: {
    apiUrl: "http://10.0.0.5:3000",
    sandboxUrl: "http://10.0.0.5:3002",
    memorySnapshots: "false",
    template: "debian-12",
    desktop: "false",
  },
  sizes: [{ id: "large", label: "Large", vcpu: 4, memoryMb: 8192, diskMb: 40960, template: "debian-12" }],
  apiKeySet: true,
  apiKeyHint: "…71c0",
  capabilities: fixtureFsOnlyCapabilities,
  health: "unhealthy",
  healthError: "GET /health: connect: connection refused",
  lastCheckedAt: at(0.4),
  latencyMs: 0,
  consecutiveFailures: 3,
  circuitOpenUntil: inMin(2),
  running: 1,
  createdAt: at(2 * 24 * 60),
  updatedAt: at(0.4),
};

export const fixtureCloudAdmin: CloudAdminOverview = {
  envSeeded: true,
  defaultTemplate: "ton618-agent",
  defaultSize: "large",
  sizes: fixtureSizes,
  providers: [{ id: "e2b", label: "E2B", services: [fixtureServicePrimary, fixtureServiceBackup] }],
};

export const fixtureServiceTestOk: CloudServiceTestResult = {
  ok: true,
  health: "healthy",
  latencyMs: 142,
  requestId: "req_t1k5m9q3v7x2n6c4b8z0h1p5",
  capabilities: fixtureE2BCapabilities,
  steps: [
    { name: "health", ok: true, ms: 48 },
    { name: "auth", ok: true, ms: 61 },
    { name: "list", ok: true, ms: 33 },
  ],
};

export const fixtureServiceTestFailed: CloudServiceTestResult = {
  ok: false,
  health: "unhealthy",
  error: "GET /health: connect: connection refused",
  latencyMs: 0,
  requestId: "req_t9x3m7k1q5v2n8c6b4z0h9p3",
  steps: [{ name: "health", ok: false, error: "connect: connection refused", ms: 3 }],
};

// ---------------------------------------------------------------------------
// Transcript: Setup environment block (thread.checkoutStatus) and failed starts
// ---------------------------------------------------------------------------


/** Started from the project snapshot (the normal case once a prebuild exists). */
export const fixtureCheckoutFromSnapshot: ThreadCheckoutStatus = {
  phase: "ready",
  repo: "acme/web",
  targetName: "Cloud",
  path: "/workspace/web",
  startedAt: at(12.1),
  updatedAt: at(12.06),
  elapsedMs: 2100,
  sandbox: {
    sandboxId: fixtureSandboxRunningBusy.id,
    requestId: fixtureSandboxRunningBusy.requestId,
    startedFrom: "snapshot",
    snapshotBranch: "main",
    snapshotCommit: "a1b2c3d4e5f6",
    providerLabel: "E2B",
    serviceName: "default",
    size: "large",
  },
  steps: [
    { id: "sandbox_request", label: "Request sandbox", status: "completed", durationMs: 200 },
    { id: "sandbox_start", label: "Start sandbox", status: "completed", detail: "from snapshot · main @ a1b2c3d", durationMs: 910 },
    { id: "agent_bootstrap", label: "Bootstrap agent", status: "completed", durationMs: 1400 },
    { id: "git_fetch", label: "Fetch acme/web", status: "completed", detail: "3 new commits", durationMs: 640 },
    { id: "git_checkout", label: "Switch to ton/fix-login", status: "completed", durationMs: 90 },
    { id: "env_inject", label: "Write project secrets", status: "completed", detail: "4 variables", durationMs: 40 },
    { id: "harness_config", label: "Configure harness", status: "completed", detail: "MCP · instructions", durationMs: 60 },
    { id: "refresh", label: "Run refresh", status: "completed", detail: "skipped: inputs unchanged" },
    { id: "startup:dev", label: "Start dev", status: "completed", command: "pnpm dev", durationMs: 2100 },
  ],
};

/** No snapshot yet: full setup from the template while a prebuild builds in the background. */
export const fixtureCheckoutFromScratch: ThreadCheckoutStatus = {
  phase: "cloning",
  repo: "acme/web",
  targetName: "Cloud",
  step: "Receiving objects",
  percent: 42,
  startedAt: at(0.4),
  updatedAt: at(0.05),
  elapsedMs: 21_000,
  sandbox: {
    sandboxId: fixtureSandboxCreating.id,
    requestId: fixtureSandboxCreating.requestId,
    startedFrom: "template",
    snapshotBuilding: true,
    providerLabel: "E2B",
    serviceName: "default",
    size: "large",
  },
  steps: [
    { id: "sandbox_request", label: "Request sandbox", status: "completed", durationMs: 180 },
    { id: "sandbox_start", label: "Start sandbox", status: "completed", detail: "E2B · default · Large", durationMs: 1240 },
    { id: "agent_bootstrap", label: "Bootstrap agent", status: "completed", durationMs: 1500 },
    { id: "git_fetch", label: "Fetch acme/web", status: "running", detail: "Receiving objects", percent: 42 },
    { id: "git_checkout", label: "Switch to ton/fix-login", status: "pending", detail: "new from main" },
    { id: "env_inject", label: "Write project secrets", status: "pending" },
    { id: "harness_config", label: "Configure harness", status: "pending" },
    { id: "refresh", label: "Run setup", status: "pending", command: "pnpm install" },
  ],
};

/** A paused sandbox resumed on a filesystem-only endpoint (agent restarted). */
export const fixtureCheckoutResumedFsOnly: ThreadCheckoutStatus = {
  phase: "ready",
  repo: "acme/web",
  targetName: "Cloud",
  path: "/workspace/web",
  startedAt: at(1),
  updatedAt: at(0.9),
  elapsedMs: 6400,
  sandbox: {
    sandboxId: fixtureSandboxUnavailable.id,
    requestId: fixtureSandboxUnavailable.requestId,
    startedFrom: "template",
    resumed: true,
    providerLabel: "E2B",
    serviceName: "backup",
    size: "large",
  },
  steps: [
    { id: "sandbox_resume", label: "Resume sandbox", status: "completed", durationMs: 4100 },
    { id: "agent_restart", label: "Restart agent", status: "completed", durationMs: 1800 },
    { id: "fetch", label: "Update acme/web", status: "completed", durationMs: 500 },
  ],
};

/** The project snapshot was missing; the turn set up from scratch and queued a rebuild. */
export const fixtureCheckoutSnapshotUnavailable: ThreadCheckoutStatus = {
  ...fixtureCheckoutFromScratch,
  phase: "ready",
  step: undefined,
  percent: undefined,
  path: "/workspace/web",
  elapsedMs: 94_000,
  sandbox: { ...fixtureCheckoutFromScratch.sandbox!, snapshotBuilding: true, snapshotUnavailable: true },
  steps: [
    { id: "sandbox_request", label: "Request sandbox", status: "completed", durationMs: 150 },
    { id: "sandbox_start", label: "Start sandbox", status: "completed", detail: "E2B · default · Large", durationMs: 1300 },
    { id: "clone", label: "Clone acme/web", status: "completed", durationMs: 21_000 },
    { id: "initialize", label: "Run setup", status: "completed", command: "pnpm install", durationMs: 71_000 },
  ],
};

/** A turn whose sandbox never started (shows "Couldn't start a cloud sandbox · … · Request ID"). */
export const fixtureTurnSandboxFailed: Pick<TurnRecord, "status" | "errorCode" | "errorMessage" | "sandboxRequestId"> = {
  status: "failed",
  errorCode: "sandbox_start_failed",
  errorMessage: "Every service refused the sandbox: default 503 (capacity), backup timed out",
  sandboxRequestId: fixtureSandboxFailedCreate.requestId,
};

export const fixtureTurnOutOfCredits: Pick<TurnRecord, "status" | "errorCode" | "errorMessage" | "sandboxRequestId"> = {
  status: "failed",
  errorCode: "out_of_credits",
  errorMessage: "Out of credits",
  sandboxRequestId: fixtureSandboxFailedCredits.requestId,
};

/** GET /api/usage/summary → cloud, 7 daily buckets. */
export const fixtureCloudUsage: CloudUsage = {
  seconds: 11_524,
  sandboxes: 14,
  micros: 540_000,
  secondsSeries: [0, 1200, 3600, 0, 2400, 3124, 1200],
  microsSeries: [0, 56_000, 168_000, 0, 112_000, 148_000, 56_000],
  includedSeconds: 0,
  includedRemaining: 0,
};

/** TON-213: non-git folder uploaded into a cloud sandbox with skipped secrets. */
export const fixtureCheckoutFolderUploaded: ThreadCheckoutStatus = {
  phase: "ready",
  repo: "ton618-notes",
  targetId: "tgt-cloud-ws",
  targetName: "Cloud",
  path: "/workspace/ton618-notes",
  startedAt: at(1),
  updatedAt: at(0),
  elapsedMs: 12_000,
  sandbox: {
    sandboxId: "sbx_folder01",
    requestId: "req_folder01aaaaaaaaaaaaaaaa",
    startedFrom: "template",
    providerLabel: "E2B",
    serviceName: "default",
    size: "large",
  },
  steps: [
    { id: "sandbox_request", label: "Request sandbox", status: "completed", durationMs: 140 },
    { id: "sandbox_start", label: "Start sandbox", status: "completed", detail: "E2B · default · Large", durationMs: 920 },
    { id: "snapshot", label: "Snapshot", status: "skipped", detail: "skipped: no git remote to key a snapshot on" },
    { id: "agent_bootstrap", label: "Bootstrap agent", status: "completed", durationMs: 410 },
    {
      id: "folder_sync",
      label: "Upload folder",
      status: "completed",
      detail: "1,234 files · 48 MB · from Studio Mac · 2 secret files skipped",
      durationMs: 9_800,
    },
    { id: "git_checkout", label: "Checkout branch", status: "skipped", detail: "skipped: folder copy uses a sandbox-only git baseline" },
    { id: "env_inject", label: "Write secrets", status: "skipped", detail: "skipped: no project variables or secrets" },
    { id: "harness_config", label: "Configure harness", status: "completed", detail: "claude · skills · instructions", durationMs: 320 },
    { id: "refresh", label: "Run setup", status: "skipped", detail: "skipped: no setup script" },
    { id: "startup", label: "Startup", status: "skipped", detail: "skipped: no startup entries" },
  ],
};

/** TON-213: git project with local commits & uncommitted edits applied via bundle overlay. */
export const fixtureCheckoutGitOverlay: ThreadCheckoutStatus = {
  phase: "ready",
  repo: "acme/web",
  targetId: "tgt-cloud-ws",
  targetName: "Cloud",
  path: "/workspace/web",
  startedAt: at(1),
  updatedAt: at(0),
  elapsedMs: 8_000,
  sandbox: {
    sandboxId: "sbx_gitov01",
    requestId: "req_gitov01aaaaaaaaaaaaaaaaa",
    startedFrom: "snapshot",
    snapshotBranch: "main",
    snapshotCommit: "a1b2c3d4",
    providerLabel: "E2B",
    serviceName: "default",
    size: "large",
  },
  steps: [
    { id: "sandbox_request", label: "Request sandbox", status: "completed", durationMs: 120 },
    { id: "sandbox_start", label: "Start sandbox", status: "completed", detail: "E2B · default · Large", durationMs: 860 },
    { id: "snapshot", label: "Restore snapshot ton618-acme-web:main", status: "completed", detail: "a1b2c3d · 1.2 GB · 6h old", durationMs: 400 },
    { id: "agent_bootstrap", label: "Bootstrap agent", status: "completed", durationMs: 310 },
    { id: "git_fetch", label: "Fetch acme/web", status: "completed", detail: "@ a1b2c3d", durationMs: 1_900 },
    { id: "git_checkout", label: "Switch to ton618/fix-auth", status: "completed", detail: "new from main", durationMs: 280 },
    {
      id: "local_changes",
      label: "Apply local changes",
      status: "completed",
      detail: "3 commits · 12 files from Studio Mac · 1 secret file skipped",
      durationMs: 1_650,
    },
    { id: "env_inject", label: "Write secrets", status: "skipped", detail: "skipped: no project variables or secrets" },
    { id: "harness_config", label: "Configure harness", status: "completed", detail: "claude · skills · instructions", durationMs: 290 },
    { id: "refresh", label: "Refresh", status: "skipped", detail: "skipped: inputs unchanged" },
    { id: "startup", label: "Startup", status: "skipped", detail: "skipped: no startup entries" },
  ],
};

/** TON-213: over-cap folder refused cleanly before upload. */
export const fixtureCheckoutFolderOverCap: ThreadCheckoutStatus = {
  phase: "ready",
  repo: "ml-dataset",
  targetId: "tgt-cloud-ws",
  targetName: "Cloud",
  path: "/workspace",
  startedAt: at(1),
  updatedAt: at(0),
  elapsedMs: 3_000,
  sandbox: {
    sandboxId: "sbx_overcap1",
    requestId: "req_overcap1aaaaaaaaaaaaaa",
    startedFrom: "template",
    noCode: true,
    noCodeReason: "Folder is 1.2 GB after ignores (cap 250 MB) · add a .gitignore or move big files",
    providerLabel: "E2B",
    serviceName: "default",
    size: "large",
  },
  steps: [
    { id: "sandbox_request", label: "Request sandbox", status: "completed", durationMs: 110 },
    { id: "sandbox_start", label: "Start sandbox", status: "completed", detail: "E2B · default · Large", durationMs: 880 },
    { id: "snapshot", label: "Snapshot", status: "skipped", detail: "skipped: no git remote to key a snapshot on" },
    { id: "agent_bootstrap", label: "Bootstrap agent", status: "completed", durationMs: 380 },
    {
      id: "folder_sync",
      label: "Upload folder",
      status: "skipped",
      detail: "Folder is 1.2 GB after ignores (cap 250 MB) · add a .gitignore or move big files",
    },
    { id: "git_checkout", label: "Checkout branch", status: "skipped", detail: "skipped: no code to check out" },
    { id: "env_inject", label: "Write secrets", status: "skipped", detail: "skipped: no project variables or secrets" },
    { id: "harness_config", label: "Configure harness", status: "completed", detail: "claude · skills · instructions", durationMs: 280 },
    { id: "refresh", label: "Refresh", status: "skipped", detail: "skipped: no code" },
    { id: "startup", label: "Startup", status: "skipped", detail: "skipped: no startup entries" },
  ],
};

/** TON-213: device offline, sandbox restored from cached 7-day folder copy. */
export const fixtureCheckoutFolderOfflineCopy: ThreadCheckoutStatus = {
  ...fixtureCheckoutFolderUploaded,
  steps: fixtureCheckoutFolderUploaded.steps!.map((s) =>
    s.id === "folder_sync" ? { ...s, detail: "Folder copy from 2h ago (device offline)", durationMs: 2_100 } : s,
  ),
};

/** TON-213: Continue on device applied cloud changes with one .cloud conflict. */
export const fixtureCheckoutCloudChangesApplied: ThreadCheckoutStatus = {
  phase: "ready",
  targetId: "tgt-mac",
  targetName: "Studio Mac",
  startedAt: at(1),
  updatedAt: at(0),
  steps: [
    {
      id: "cloud_changes_applied",
      label: "Cloud changes applied",
      status: "completed",
      detail: "5 files · 1 conflict (README.md.cloud)",
    },
  ],
};

/** TON-213: downloadable cloud change set (works even while device is offline and sandbox ended). */
export const fixtureThreadCloudChanges: ThreadCloudChanges = {
  threadId: "th-cloud-folder",
  mode: "folder",
  hasChanges: true,
  downloadable: true,
  pendingApply: true,
  folderName: "ton618-notes",
  sourceDeviceName: "Studio Mac",
  baseUploadedAt: at(120),
  changesetAt: at(5),
  changesetBytes: 18_432,
  summary: { files: 5, bytes: 24_100, secrets: 0 },
  expiresAt: inMin(7 * 24 * 60),
};
