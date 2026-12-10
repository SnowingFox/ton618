import type { MachineSandbox } from "./machine";
import type { Registry } from "./registry";

/** Worker bindings. Secrets are optional in the type so a missing secret fails closed at runtime. */
export interface Env {
  MACHINES: DurableObjectNamespace<MachineSandbox>;
  REGISTRY: DurableObjectNamespace<Registry>;
  /** Secret: bearer token ton618-server sends (TON618_CF_TOKEN on the server). */
  TON618_CF_TOKEN?: string;
  /** Secret: Cloudflare API token with Containers Write, used only to delete snapshots. */
  CF_API_TOKEN?: string;
  /** Account that owns the snapshots (required with CF_API_TOKEN). */
  CF_ACCOUNT_ID?: string;
  /** Snapshot registry jurisdiction (eu | fedramp | us) when the image lives in a regional registry. */
  CF_SNAPSHOT_JURISDICTION?: string;
  /** Image name in `ctx.container.images` used when a start request names none (default "machine"). */
  DEFAULT_IMAGE?: string;
  /** JSON array: container entrypoint (default the ton618 daemon in machine mode). */
  DEFAULT_ENTRYPOINT?: string;
  /** Keep-alive window in ms: inactivity timeout and default lease after start (default 10 min). */
  KEEPALIVE_WINDOW_MS?: string;
}

/** Named Cloudflare instance types accepted by `ctx.container.start({ instance })`. */
export const NAMED_INSTANCES = ["lite", "basic", "standard-1", "standard-2", "standard-3", "standard-4"] as const;
export type NamedInstance = (typeof NAMED_INSTANCES)[number];

/** Custom instance size (durable_object scheduling policy). */
export interface CustomInstance {
  vcpu: number;
  memoryMib: number;
  diskMb: number;
}

export type InstanceSpec = NamedInstance | CustomInstance;

/** Lifecycle of the container behind one machine, as the worker sees it. */
export type MachineState = "running" | "stopped" | "failed";

/** Durable Object storage record for one machine (key "machine"). */
export interface MachineRecord {
  machineId: string;
  generation: number;
  state: MachineState;
  /** Image name (key of ctx.container.images) or registry reference of the current generation. */
  image?: string;
  /** Snapshot the next start restores from (latest one taken or restored). */
  snapshotId?: string;
  /** True when this machine took snapshotId; false for a shared snapshot it was started from (a prebuild). */
  snapshotOwned?: boolean;
  snapshotName?: string;
  snapshotSizeBytes?: number;
  snapshotAt?: number;
  /** Generation that was running when snapshotId was taken (owned snapshots only). */
  snapshotGeneration?: number;
  /** 30 days after the snapshot was taken or last restored. */
  snapshotExpiresAt?: number;
  /** Whether the current generation was restored from `restoredFrom`. */
  restoredFrom?: string;
  instance: InstanceSpec;
  /** Daemon environment (contains the node token; never returned by the API). */
  env: Record<string, string>;
  /** Caller labels; the identity labels are added per generation at start. */
  labels: Record<string, string>;
  entrypoint: string[];
  enableInternet: boolean;
  keepAliveUntil: number;
  lastActivity: number;
  startedAt?: number;
  stoppedAt?: number;
  stopReason?: string;
  exitCode?: number | null;
  createdAt: number;
  updatedAt: number;
}

/** What `GET /v1/machines/:id` returns. Times are RFC 3339. */
export interface MachineStatus {
  machineId: string;
  running: boolean;
  state: MachineState;
  generation: number;
  image?: string;
  snapshotId?: string;
  snapshotOwned?: boolean;
  snapshotName?: string;
  snapshotSizeBytes?: number;
  snapshotAt?: string;
  snapshotExpiresAt?: string;
  restoredFrom?: string;
  instance: InstanceSpec;
  /** Labels reported by `ctx.container.inspect()` (empty when not running). */
  labels: Record<string, string>;
  keepAliveUntil: string;
  lastActivity: string;
  startedAt?: string;
  stoppedAt?: string;
  stopReason?: string;
  exitCode?: number | null;
  createdAt: string;
  updatedAt: string;
}

export interface SnapshotResult {
  snapshotId: string;
  name?: string;
  sizeBytes: number;
  expiresAt: string;
}

export interface ExecResult {
  exitCode: number;
  stdout: string;
  stderr: string;
  timedOut: boolean;
  truncated: boolean;
}

/** Index entry kept by the Registry Durable Object. */
export interface RegistryEntry {
  machineId: string;
  generation: number;
  state: MachineState;
  /** Latest snapshot this machine took, so the ton618 reconciler can garbage-collect it. */
  snapshotId?: string;
  updatedAt: number;
}

/** A Durable Object RPC result: HTTP status plus JSON body, so errors keep their status across RPC. */
export interface Reply<T = unknown> {
  status: number;
  body: T;
}

/** Error envelope shared with ton618-server (`{code, error, message}`). */
export interface ErrorBody {
  code: string;
  error: string;
  message: string;
}
