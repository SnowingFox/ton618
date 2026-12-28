import type { HarnessId } from "./blocks";
import type { QuotaAuthState } from "./models";
import type { ExecutionTarget } from "./targets";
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

export type MachineProviderId = "docker" | "cloudflare" | "aws";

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

export interface MachineCheckpoint {
  id: string;
  machineId: string;
  kind: "portable" | "native";
  generation: number;
  reason: string;
  manifestKey?: string;
  nativeRef?: string;
  contentHash?: string;
  sizeBytes: number;
  fileCount: number;
  status: "pending" | "committed" | "failed";
  error?: string;
  expiresAt?: string;
  createdAt: string;
}

export interface Machine {
  id: string;
  workspaceId: string;
  ownerUserId?: string;
  projectId?: string;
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
  /** When sleeping: when it will hibernate / be reclaimed (reclaimed after 14 days asleep). */
  hibernatesAt?: string;
  reclaimsAt?: string;
  threadIds?: string[];
  latestMetrics?: MachineMetricSample;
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

export interface CreateMachineInput {
  name?: string;
  projectId?: string;
  environmentId?: string;
  size?: string;
  provider?: MachineProviderId;
  /** Start immediately (default true). */
  start?: boolean;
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
}

/** GET /api/machines/config */
export interface MachinesConfig {
  enabled: boolean;
  sizes: MachineSize[];
  providers: MachineProviderInfo[];
  /** Lifecycle policy; null when cloud machines are off on this server. */
  policy: MachinePolicy | null;
  defaultProvider: MachineProviderId;
}

/** Persistent devboxes: SSH targets, paired devices/pool nodes, this computer. Always on. */
export interface PairedDevice {
  nodeId: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  /** `ssh`: an SSH host the server connects to with its stored key (TON-160). */
  kind: "device" | "pool" | "ssh";
  access: "personal" | "shared" | "selected";
  memberUserIds?: string[];
  memberCount?: number;
  sharingVersion?: number;
  ownerUserId?: string;
  ownerName?: string;
  ownerAvatarUrl?: string;
  online: boolean;
  lastSeenAt?: string;
  createdAt: string;
  revokedAt?: string;
  /**
   * How the device is kept online (TON-143): `service` (launchd/systemd unit installed by
   * `ton618-daemon pair`), `desktop` (the desktop app runs it), `terminal` (a foreground run
   * that stops with its terminal). Absent for older daemons. `ssh` for an SSH host.
   */
  runsAs?: "service" | "desktop" | "terminal" | "ssh";
  /** Set for an SSH host. */
  ssh?: PairedDeviceSSH;
  /** Its ton618-daemon version (live while connected, else the last one it connected with). */
  version?: string;
  /** Self-update state and the latest version (TON-198). Absent for SSH hosts. */
  update?: PairedDeviceUpdate;
  /**
   * This computer had an earlier entry it couldn't keep when it paired again (TON-367). Owner only.
   * `updateTo`: the daemon version to update to, while it still runs an older one.
   */
  addedAgain?: { nodeId: string; name: string; reason: "old_daemon" | "no_proof"; updateTo?: string };
  /** How often its connection dropped in the last 24 hours and why (TON-374). Absent for none. */
  drops?: { last24h: number; lastAt?: string; lastReason?: string };
}

/**
 * A device daemon's self-update (TON-198). The daemon checks every 6 hours, installs a new
 * release once verified and restarts on it when no agent is running.
 */
export interface PairedDeviceUpdate {
  /**
   * How it gets new versions: `auto` (updates itself), `desktop` (the desktop app does),
   * `off` (TON618_DAEMON_AUTO_UPDATE=0), `managed` (a package manager), `dev` (a development
   * build), `terminal` (a foreground run). Absent for daemons from before self-update.
   */
  mode?: "auto" | "desktop" | "off" | "managed" | "dev" | "terminal";
  /** The daemon's last report, or `available` when the server knows a newer version. */
  state?:
    | "checking"
    | "downloading"
    | "up_to_date"
    | "available"
    | "installed"
    | "updated"
    | "failed"
    | "rolled_back"
    | "disabled";
  latest?: string;
  /** The version being installed, installed, updated to, or rolled back from. */
  version?: string;
  message?: string;
  at?: string;
  /** Online and updating itself, so "Update now" works. */
  canUpdate?: boolean;
}

/**
 * What the Add a device "connected" state shows about one device (TON-196,
 * `GET /api/devices/{nodeId}/facts`): its agent CLIs from the last probe and whether Magpie
 * answers there. A personal device's facts are its owner's only.
 */
export interface DeviceFacts {
  nodeId: string;
  online: boolean;
  /** The CLIs were checked at least once (false right after pairing, while that probe runs). */
  probed: boolean;
  agents: DeviceAgentFacts[];
  /** A Magpie gateway answers on the device (never for SSH hosts or offline devices). */
  magpie: boolean;
  /** The Magpie check ran (the device is online and not an SSH host). */
  magpieChecked: boolean;
  /** This server can check Magpie on this device at all (false for SSH hosts): never wait. */
  magpieCheckable?: boolean;
}

export interface DeviceAgentFacts {
  harness: HarnessId;
  installed: boolean;
  version?: string;
  authState?: QuotaAuthState;
}

/** What an SSH host's row shows. The private key itself is write-only. */
export interface PairedDeviceSSH {
  targetId?: string;
  host: string;
  port?: number;
  user?: string;
  hostKeyFingerprint?: string;
  keyFingerprint?: string;
  /** No key stored (a host from ~/.ssh/config before TON-160): it doesn't connect until one is added. */
  needsKey?: boolean;
  /** Last connection error ("Can't reach host", "Key not accepted", "Host key changed"). */
  error?: string;
}

/** Add an SSH host, or test one (`hostKey` omitted). */
export interface SSHHostInput {
  name?: string;
  host: string;
  port?: number;
  user: string;
  privateKey: string;
  passphrase?: string;
  access?: PairedDevice["access"];
  memberUserIds?: string[];
  defaultCwd?: string;
  /** The host key the person confirmed after a test. */
  hostKey?: string;
}

/** Result of an SSH connection test. `ok: false` carries a short `error`. */
export interface SSHHostTest {
  ok: boolean;
  hostKey?: string;
  hostKeyFingerprint?: string;
  keyFingerprint?: string;
  error?: string;
  latencyMs?: number;
}

export interface SSHHostCreated {
  device: PairedDevice;
  target: ExecutionTarget;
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

/**
 * What a refused approval (409 `confirm_earlier_device`) says: the computer proved it is one of the
 * caller's devices. `hostname` is the computer pairing now, `earlierDevice.hostname` the one then.
 */
export interface EarlierDevicePrompt {
  earlierDevice: { nodeId: string; name: string; hostname: string };
  hostname: string;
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
  | "failed";
