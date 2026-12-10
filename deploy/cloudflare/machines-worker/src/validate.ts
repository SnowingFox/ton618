import { ApiError } from "./http";
import { NAMED_INSTANCES, type CustomInstance, type InstanceSpec, type NamedInstance } from "./types";

/** Cloudflare `start()` label limits. Two of the ten are the worker's identity labels. */
export const MAX_LABELS = 10;
export const IDENTITY_LABELS = ["ton618.machine", "ton618.gen"] as const;
export const MAX_CALLER_LABELS = MAX_LABELS - IDENTITY_LABELS.length;
export const MAX_LABEL_NAME_BYTES = 16;
export const MAX_LABEL_VALUE_BYTES = 64;
/** Cloudflare `start()` env limits (name + value bytes, `=` not counted). */
export const MAX_ENV_VAR_BYTES = 16_000;
export const MAX_ENV_TOTAL_BYTES = 640_000;
/** Custom instance minimums for the durable_object scheduling policy. */
export const MIN_VCPU = 0.0625;
export const MIN_MEMORY_MIB = 256;
export const MIN_DISK_MB = 2000;
/** Upper bound for a keep-alive lease. ton618 leases are at most 6 h; this is a safety net. */
export const MAX_KEEPALIVE_MS = 24 * 60 * 60 * 1000;
export const DEFAULT_EXEC_TIMEOUT_MS = 30_000;
export const MAX_EXEC_TIMEOUT_MS = 10 * 60 * 1000;

const MACHINE_ID = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;
const SNAPSHOT_ID = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;
const CONTROL_CHARS = /[\u0000-\u001f\u007f]/;

const utf8 = new TextEncoder();
const bytes = (s: string) => utf8.encode(s).byteLength;

export function validateMachineId(id: string): string {
  if (!MACHINE_ID.test(id)) {
    throw new ApiError(400, "invalid_machine_id", "machine id must be 1-128 characters of letters, digits, '.', '_' or '-'");
  }
  return id;
}

export function validateSnapshotId(id: string): string {
  if (!SNAPSHOT_ID.test(id)) {
    throw new ApiError(400, "invalid_snapshot_id", "snapshot id must be 1-128 characters of letters, digits, '.', '_', ':' or '-'");
  }
  return id;
}

/**
 * Start request after validation. The filesystem comes from snapshotId, else image, else (with
 * resume) the stored snapshot or image, else the default image. `resume` also reuses the stored
 * env, labels, instance and entrypoint for fields the request leaves out.
 */
export interface StartRequest {
  generation: number;
  resume: boolean;
  image?: string;
  snapshotId?: string;
  instance?: InstanceSpec;
  env?: Record<string, string>;
  labels?: Record<string, string>;
  entrypoint?: string[];
  enableInternet?: boolean;
  keepAliveUntil?: number;
}

export function parseStart(body: Record<string, unknown>, now: number): StartRequest {
  const generation = parseGeneration(body.generation, true);
  const resume = optionalBool(body.resume, "resume") ?? false;
  const image = optionalString(body.image, "image");
  const snapshotId = body.snapshotId === undefined || body.snapshotId === "" ? undefined : validateSnapshotId(requireString(body.snapshotId, "snapshotId"));
  if (image && snapshotId) {
    throw new ApiError(400, "invalid_request", "image and snapshotId are mutually exclusive");
  }
  const req: StartRequest = { generation, resume };
  if (image) req.image = image;
  if (snapshotId) req.snapshotId = snapshotId;
  if (body.instance !== undefined) req.instance = parseInstance(body.instance);
  if (body.env !== undefined) req.env = parseEnv(body.env);
  if (body.labels !== undefined) req.labels = parseLabels(body.labels);
  if (body.entrypoint !== undefined) req.entrypoint = parseArgv(body.entrypoint, "entrypoint");
  const enableInternet = optionalBool(body.enableInternet, "enableInternet");
  if (enableInternet !== undefined) req.enableInternet = enableInternet;
  if (body.keepAliveUntil !== undefined) req.keepAliveUntil = parseUntil(body.keepAliveUntil, now, "keepAliveUntil");
  return req;
}

export interface KeepAliveRequest {
  generation?: number;
  until: number;
}

export function parseKeepAlive(body: Record<string, unknown>, now: number): KeepAliveRequest {
  if (body.until === undefined) throw new ApiError(400, "invalid_request", "until is required (RFC 3339 time or epoch milliseconds)");
  const req: KeepAliveRequest = { until: parseUntil(body.until, now, "until") };
  const generation = parseGeneration(body.generation, false);
  if (generation !== undefined) req.generation = generation;
  return req;
}

export interface SnapshotRequest {
  generation?: number;
  name?: string;
}

export function parseSnapshot(body: Record<string, unknown>): SnapshotRequest {
  const req: SnapshotRequest = {};
  const generation = parseGeneration(body.generation, false);
  if (generation !== undefined) req.generation = generation;
  const name = optionalString(body.name, "name");
  if (name) {
    if (name.length > 128 || CONTROL_CHARS.test(name)) {
      throw new ApiError(400, "invalid_request", "name must be at most 128 characters without control characters");
    }
    req.name = name;
  }
  return req;
}

export interface StopRequest {
  generation?: number;
  snapshot: boolean;
  snapshotName?: string;
  /** Reuse a snapshot this machine took of the running generation within this many ms. */
  reuseSnapshotWithinMs?: number;
}

/** Longest reuse window accepted: a snapshot older than this is not "just taken". */
export const MAX_SNAPSHOT_REUSE_MS = 10 * 60 * 1000;

export function parseStop(body: Record<string, unknown>): StopRequest {
  const req: StopRequest = { snapshot: optionalBool(body.snapshot, "snapshot") ?? false };
  const generation = parseGeneration(body.generation, false);
  if (generation !== undefined) req.generation = generation;
  const name = optionalString(body.snapshotName, "snapshotName");
  if (name) req.snapshotName = name;
  if (body.reuseSnapshotWithinMs !== undefined && body.reuseSnapshotWithinMs !== null) {
    const v = body.reuseSnapshotWithinMs;
    if (typeof v !== "number" || !Number.isInteger(v) || v < 0) {
      throw new ApiError(400, "invalid_request", "reuseSnapshotWithinMs must be a non-negative integer");
    }
    if (v > 0) req.reuseSnapshotWithinMs = Math.min(v, MAX_SNAPSHOT_REUSE_MS);
  }
  return req;
}

export interface ExecRequest {
  generation?: number;
  argv: string[];
  timeoutMs: number;
  cwd?: string;
}

export function parseExec(body: Record<string, unknown>): ExecRequest {
  const argv = parseArgv(body.argv, "argv");
  let timeoutMs = DEFAULT_EXEC_TIMEOUT_MS;
  if (body.timeoutMs !== undefined) {
    if (typeof body.timeoutMs !== "number" || !Number.isInteger(body.timeoutMs) || body.timeoutMs <= 0) {
      throw new ApiError(400, "invalid_request", "timeoutMs must be a positive integer");
    }
    timeoutMs = Math.min(body.timeoutMs, MAX_EXEC_TIMEOUT_MS);
  }
  const req: ExecRequest = { argv, timeoutMs };
  const generation = parseGeneration(body.generation, false);
  if (generation !== undefined) req.generation = generation;
  const cwd = optionalString(body.cwd, "cwd");
  if (cwd) req.cwd = cwd;
  return req;
}

export function parseInstance(value: unknown): InstanceSpec {
  if (typeof value === "string") {
    if (!(NAMED_INSTANCES as readonly string[]).includes(value)) {
      throw new ApiError(400, "invalid_instance", `instance must be one of ${NAMED_INSTANCES.join(", ")} or {vcpu, memoryMib, diskMb}`);
    }
    return value as NamedInstance;
  }
  if (value === null || typeof value !== "object" || Array.isArray(value)) {
    throw new ApiError(400, "invalid_instance", "instance must be a named type or {vcpu, memoryMib, diskMb}");
  }
  const v = value as Record<string, unknown>;
  const { vcpu, memoryMib, diskMb } = v;
  if (typeof vcpu !== "number" || !Number.isFinite(vcpu) || vcpu < MIN_VCPU) {
    throw new ApiError(400, "invalid_instance", `instance.vcpu must be a number >= ${MIN_VCPU}`);
  }
  if (typeof memoryMib !== "number" || !Number.isInteger(memoryMib) || memoryMib < MIN_MEMORY_MIB) {
    throw new ApiError(400, "invalid_instance", `instance.memoryMib must be an integer >= ${MIN_MEMORY_MIB}`);
  }
  if (typeof diskMb !== "number" || !Number.isInteger(diskMb) || diskMb < MIN_DISK_MB) {
    throw new ApiError(400, "invalid_instance", `instance.diskMb must be an integer >= ${MIN_DISK_MB}`);
  }
  const out: CustomInstance = { vcpu, memoryMib, diskMb };
  return out;
}

export function parseEnv(value: unknown): Record<string, string> {
  const obj = requireStringMap(value, "env");
  let total = 0;
  for (const [name, val] of Object.entries(obj)) {
    if (name === "" || name.includes("=") || name.includes("\0") || val.includes("\0")) {
      throw new ApiError(400, "invalid_env", `env ${JSON.stringify(name)}: names must be non-empty without '=' or NUL, values without NUL`);
    }
    const size = bytes(name) + bytes(val);
    if (size > MAX_ENV_VAR_BYTES) {
      throw new ApiError(400, "invalid_env", `env ${name} is ${size} bytes; Cloudflare allows ${MAX_ENV_VAR_BYTES} per variable`);
    }
    total += size;
  }
  if (total > MAX_ENV_TOTAL_BYTES) {
    throw new ApiError(400, "invalid_env", `env totals ${total} bytes; Cloudflare allows ${MAX_ENV_TOTAL_BYTES}`);
  }
  return obj;
}

export function parseLabels(value: unknown): Record<string, string> {
  const obj = requireStringMap(value, "labels");
  for (const k of IDENTITY_LABELS) delete obj[k];
  const entries = Object.entries(obj);
  if (entries.length > MAX_CALLER_LABELS) {
    throw new ApiError(400, "invalid_labels", `at most ${MAX_CALLER_LABELS} labels are allowed (the worker adds ${IDENTITY_LABELS.join(", ")}), got ${entries.length}`);
  }
  for (const [name, val] of entries) {
    const n = bytes(name);
    if (n < 1 || n > MAX_LABEL_NAME_BYTES || bytes(val) > MAX_LABEL_VALUE_BYTES || CONTROL_CHARS.test(name) || CONTROL_CHARS.test(val)) {
      throw new ApiError(
        400,
        "invalid_labels",
        `label ${JSON.stringify(name)}: names need 1-${MAX_LABEL_NAME_BYTES} bytes, values at most ${MAX_LABEL_VALUE_BYTES} bytes, no control characters`,
      );
    }
  }
  return obj;
}

/** Caller labels plus the identity labels of this generation (which always win). */
export function withIdentityLabels(labels: Record<string, string>, machineId: string, generation: number): Record<string, string> {
  const out = withoutIdentityLabels(labels);
  out["ton618.machine"] = truncateUtf8(machineId, MAX_LABEL_VALUE_BYTES);
  out["ton618.gen"] = String(generation);
  return out;
}

export function withoutIdentityLabels(labels: Record<string, string>): Record<string, string> {
  const out = { ...labels };
  for (const k of IDENTITY_LABELS) delete out[k];
  return out;
}

function truncateUtf8(s: string, max: number): string {
  let out = s;
  while (bytes(out) > max) out = out.slice(0, -1);
  return out;
}

/** Parses an RFC 3339 time or epoch milliseconds and clamps it to [now, now + MAX_KEEPALIVE_MS]. */
export function parseUntil(value: unknown, now: number, field: string): number {
  let ms: number;
  if (typeof value === "number" && Number.isFinite(value)) {
    ms = value;
  } else if (typeof value === "string" && value.trim() !== "") {
    ms = Date.parse(value);
    if (Number.isNaN(ms)) throw new ApiError(400, "invalid_request", `${field} is not a valid RFC 3339 time`);
  } else {
    throw new ApiError(400, "invalid_request", `${field} must be an RFC 3339 time or epoch milliseconds`);
  }
  return Math.min(Math.max(ms, now), now + MAX_KEEPALIVE_MS);
}

/** Optional `?generation=` on DELETE: fences deletes issued for an older generation. */
export function parseGenerationParam(value: string | null): number | undefined {
  if (value === null || value === "") return undefined;
  const n = Number(value);
  return parseGeneration(n, false);
}

export function parseEntrypointVar(value: string | undefined, fallback: string[]): string[] {
  if (!value || value.trim() === "") return fallback;
  let parsed: unknown;
  try {
    parsed = JSON.parse(value);
  } catch {
    throw new ApiError(500, "not_configured", "DEFAULT_ENTRYPOINT must be a JSON array of strings");
  }
  try {
    return parseArgv(parsed, "DEFAULT_ENTRYPOINT");
  } catch {
    throw new ApiError(500, "not_configured", "DEFAULT_ENTRYPOINT must be a non-empty JSON array of strings");
  }
}

function parseGeneration(value: unknown, required: true): number;
function parseGeneration(value: unknown, required: false): number | undefined;
function parseGeneration(value: unknown, required: boolean): number | undefined {
  if (value === undefined || value === null) {
    if (required) throw new ApiError(400, "invalid_request", "generation is required");
    return undefined;
  }
  if (typeof value !== "number" || !Number.isSafeInteger(value) || value < 1) {
    throw new ApiError(400, "invalid_request", "generation must be a positive integer");
  }
  return value;
}

function parseArgv(value: unknown, field: string): string[] {
  if (!Array.isArray(value) || value.length === 0 || !value.every((s) => typeof s === "string")) {
    throw new ApiError(400, "invalid_request", `${field} must be a non-empty array of strings`);
  }
  if ((value[0] as string) === "") throw new ApiError(400, "invalid_request", `${field}[0] must not be empty`);
  return value as string[];
}

function requireStringMap(value: unknown, field: string): Record<string, string> {
  if (value === null || typeof value !== "object" || Array.isArray(value)) {
    throw new ApiError(400, "invalid_request", `${field} must be an object of strings`);
  }
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (typeof v !== "string") throw new ApiError(400, "invalid_request", `${field}.${k} must be a string`);
    out[k] = v;
  }
  return out;
}

function requireString(value: unknown, field: string): string {
  if (typeof value !== "string") throw new ApiError(400, "invalid_request", `${field} must be a string`);
  return value;
}

function optionalString(value: unknown, field: string): string | undefined {
  if (value === undefined || value === null) return undefined;
  return requireString(value, field).trim() || undefined;
}

function optionalBool(value: unknown, field: string): boolean | undefined {
  if (value === undefined || value === null) return undefined;
  if (typeof value !== "boolean") throw new ApiError(400, "invalid_request", `${field} must be a boolean`);
  return value;
}
