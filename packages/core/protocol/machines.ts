/**
 * Cloud machines (control plane) — mirrors server/internal/machines + api handlers_machines.go.
 * Persistent devboxes (SSH, paired devices, this computer) stay ExecutionTarget/NodeInfo.
 */

export type MachineState =
  | "provisioning"
  | "booting"
  | "ready"
  | "checkpointing"
  | "stopping"
  | "sleeping"
  | "hibernated"
  | "reclaimed"
  | "waking"
  | "error"
  | "deleting"
  | "deleted";

/** Derived display status: awake machines split into active/idle by leases. */
export type MachineDisplayStatus =
  | "starting"
  | "active"
  | "idle"
  | "saving"
  | "sleeping"
  | "hibernated"
  | "reclaimed"
  | "waking"
  | "error"
  | "deleting";

export type MachineProviderId = "docker" | "cloudflare" | "aws" | "agent37";

export interface MachineSize {
  id: string;
  label: string;
  vcpu: number;
  memoryGb: number;
  diskGb: number;
  machineMinutesPerMinute: number;
  hourlyMicros: number;
  minPlan: string;
  diskTier: string;
  /** Set by the server for the current workspace plan / providers. */
  locked?: boolean;
  lockedReason?: string;
}

export type LeaseKind =
  | "agent_run"
  | "manual"
  | "checkpoint"
  | "prebuild"
  | "boot"
  | "terminal"
  | "preview";

export interface MachineLease {
  id: string;
  machineId: string;
  kind: LeaseKind;
  holder?: string;
  generation: number;
  expiresAt: string;
  maxUntil?: string;
  releasedAt?: string;
  createdAt: string;
}

export interface MachineInstance {
  id: string;
  machineId: string;
  generation: number;
  provider: MachineProviderId;
  providerRef: string;
  volumeRef?: string;
  state: "creating" | "running" | "stopped" | "destroyed" | "failed" | "missing";
  startedAt?: string;
  stoppedAt?: string;
  error?: string;
  createdAt: string;
}

export interface MachineCheckpointRepoSummary {
  path: string;
  branch?: string;
  head?: string;
  unpushedCommits: number;
  changedFiles: number;
  untrackedFiles: number;
}

/** What a thread checkpoint carries (read-only checkpoint view). */
export interface MachineCheckpointSummary {
  repos?: MachineCheckpointRepoSummary[];
  workspaceFiles?: number;
  sessionBytes?: number;
  skippedFiles?: number;
}

export type MachineCheckpointStatus =
  | "pending"
  | "committed"
  | "failed"
  | "superseded"
  | "expired";

/**
 * A thread's portable checkpoint (L3): branch + unpushed commits, staged/unstaged/untracked
 * changes, small workspace files and the agent session. One is current per thread; older ones
 * are superseded, and a cloud thread's checkpoint expires 7 days after its last activity.
 */
export interface MachineCheckpoint {
  id: string;
  machineId: string;
  threadId?: string;
  kind: "portable" | "native";
  generation: number;
  reason: string;
  /** 1: blob manifest, 2: one tar.zst object. */
  format?: number;
  manifestKey?: string;
  objectKey?: string;
  nativeRef?: string;
  contentHash?: string;
  baseCommit?: string;
  envVersion?: number;
  sizeBytes: number;
  fileCount: number;
  summary?: MachineCheckpointSummary;
  status: MachineCheckpointStatus;
  error?: string;
  expiresAt?: string;
  supersededAt?: string;
  expiredAt?: string;
  createdAt: string;
}

export interface Machine {
  id: string;
  workspaceId: string;
  ownerUserId?: string;
  projectId?: string;
  /** The one thread this sandbox runs (per-thread sandboxes). */
  threadId?: string;
  environmentId?: string;
  targetId?: string;
  nodeId: string;
  name: string;
  provider: MachineProviderId;
  poolNodeId?: string;
  size: string;
  image?: string;
  state: MachineState;
  stateReason?: string;
  stateVersion: number;
  generation: number;
  desiredState: MachineState;
  keepAwakeUntil?: string;
  lastActiveAt: string;
  awakeSince?: string;
  sleptAt?: string;
  hibernatedAt?: string;
  reclaimedAt?: string;
  lastCheckpointId?: string;
  prebuildId?: string;
  error?: string;
  metadata?: Record<string, string>;
  createdAt: string;
  updatedAt: string;
}

/** GET /api/machines/{id} and list rows (list omits instances/checkpoints). */
export interface MachineDetail extends Machine {
  displayStatus: MachineDisplayStatus;
  activeLeases: MachineLease[];
  instance?: MachineInstance;
  instances?: MachineInstance[];
  checkpoints?: MachineCheckpoint[];
  /** Seconds until idle sleep when idle; null when a lease holds it awake. */
  sleepsInSeconds?: number | null;
  /** When sleeping: when it will hibernate / when its disk is deleted (7 days asleep). */
  hibernatesAt?: string;
  reclaimsAt?: string;
  threadIds?: string[];
  latestMetrics?: MachineMetricSample;
  /** Title of the thread this sandbox runs (per-thread sandboxes). */
  threadTitle?: string;
  /** When that thread was last active. */
  threadLastActivityAt?: string;
  /** The thread's current checkpoint (committed, not expired), if any. */
  checkpoint?: MachineCheckpoint;
  /** When the thread's checkpoint expires (7 days after the thread's last activity). */
  checkpointExpiresAt?: string;
}

export interface MachineMetricSample {
  time: string;
  machineId: string;
  nodeId: string;
  cpuPercent: number;
  memUsedBytes: number;
  memLimitBytes: number;
  diskUsedBytes: number;
  diskTotalBytes: number;
  processes: number;
  oomKills: number;
  netRxBytes: number;
  netTxBytes: number;
}

export interface MachineProviderInfo {
  id: MachineProviderId;
  available: boolean;
  error?: string;
  capabilities: {
    persistentDisk: boolean;
    stopStart: boolean;
    nativeSnapshot: boolean;
    snapshotTtl: string;
    memorySnapshot: boolean;
    portForward: boolean;
    maxVcpu: number;
    maxMemoryGb: number;
    maxDiskGb: number;
    sizes?: string[];
    managedLifecycle: boolean;
    local: boolean;
  };
  isDefault: boolean;
}

export interface MachinePolicy {
  idleSleepAfterSeconds: number;
  windDownSeconds: number;
  hibernateAfterSeconds: number;
  reclaimAfterSeconds: number;
  manualKeepAwakeSeconds: number;
  runLeaseMaxSeconds: number;
  /** A cloud thread's checkpoint is kept this long after the thread's last activity. */
  checkpointTtlSeconds: number;
}

/** GET /api/machines/config */
export interface MachinesConfig {
  enabled: boolean;
  sizes: MachineSize[];
  providers: MachineProviderInfo[];
  policy: MachinePolicy;
  defaultProvider: MachineProviderId;
}

/** Persistent devboxes: SSH targets, paired devices/pool nodes, this computer. Always on. */
export interface PairedDevice {
  nodeId: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  kind: "device" | "pool";
  access: "personal" | "shared";
  ownerUserId?: string;
  online: boolean;
  lastSeenAt?: string;
  createdAt: string;
  revokedAt?: string;
}

export interface DevicePairing {
  id: string;
  code: string;
  hostname: string;
  os: string;
  arch: string;
  requestedName: string;
  kind: "device" | "pool";
  status: "pending" | "approved" | "rejected" | "expired" | "claimed";
  nodeId?: string;
  expiresAt: string;
  createdAt: string;
}

// ── Environments & prebuilds ──────────────────────────────────────────────

export interface SetupScripts {
  initialize?: string;
  refresh?: string;
}

export interface EnvironmentRepo {
  url: string;
  branch?: string;
  path?: string;
  scripts?: SetupScripts;
  timeouts?: { initialize?: number; refresh?: number };
  lazy?: boolean;
  prebuild?: boolean;
  /** "repo" when scripts/timeouts come from the repo's .ton618/setup.json (read-only in the app). */
  source?: "app" | "repo";
  /** Commit the setup file was read at. */
  sourceRef?: string;
}

export interface StartupTask {
  name: string;
  command: string;
  cwd?: string;
  port?: number;
  timeout?: number;
  /** Set when the entry comes from that repository's .ton618/setup.json (read-only). */
  repo?: string;
}

export interface NamedCommand {
  name: string;
  command: string;
  cwd?: string;
  port?: number;
  /** Set when the entry comes from that repository's .ton618/setup.json (read-only). */
  repo?: string;
}

export interface EnvironmentSpec {
  format_version: number;
  size?: string;
  image?: string;
  repositories: EnvironmentRepo[];
  startup?: StartupTask[];
  commands?: NamedCommand[];
  env?: Record<string, string>;
  prebuild: { enabled: boolean; smallerSizes?: boolean };
}

export interface EnvironmentVersion {
  environmentId: string;
  version: number;
  spec: EnvironmentSpec;
  author: string;
  note?: string;
  createdAt: string;
}

export type PrebuildStatus =
  | "queued"
  | "building"
  | "ready"
  | "failed"
  | "superseded"
  | "test";

export interface Prebuild {
  id: string;
  environmentId: string;
  envVersion: number;
  buildKey: string;
  provider: MachineProviderId;
  sizeTier: string;
  status: PrebuildStatus;
  isCurrent: boolean;
  nativeRef?: string;
  inputs?: Record<string, unknown>;
  log?: string;
  error?: string;
  trigger: "manual" | "hourly" | "config" | "enable";
  durationMs: number;
  startedAt?: string;
  completedAt?: string;
  createdAt: string;
}

export interface Environment {
  id: string;
  workspaceId: string;
  projectId?: string;
  name: string;
  currentVersion: number;
  prebuildEnabled: boolean;
  source: "app" | "repo";
  spec: EnvironmentSpec;
  currentPrebuild?: Prebuild;
  createdAt: string;
  updatedAt: string;
}

export interface UpdateEnvironmentInput {
  spec: EnvironmentSpec;
  note?: string;
}

/** Transcript notice while a turn waits for its machine (StreamEvent "machine_status"). */
export type MachineStatusStage =
  | "admission"
  | "scheduling"
  | "provisioning"
  | "waking"
  | "restoring"
  | "booting"
  | "setup"
  | "ready"
  | "failed"
  /** The sandbox died mid-turn; it is being recovered and the turn will continue. */
  | "recovering";
