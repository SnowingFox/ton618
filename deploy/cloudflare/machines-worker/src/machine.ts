import { DurableObject } from "cloudflare:workers";
import { ApiError, errorMessage, iso, reply } from "./http";
import { REGISTRY_NAME, registryEntry, type Registry } from "./registry";
import type { Env, ExecResult, InstanceSpec, MachineRecord, MachineState, MachineStatus, Reply, SnapshotResult } from "./types";
import {
  parseEntrypointVar,
  withIdentityLabels,
  withoutIdentityLabels,
  type ExecRequest,
  type KeepAliveRequest,
  type SnapshotRequest,
  type StartRequest,
  type StopRequest,
} from "./validate";

/** Alarm cadence: re-arms the inactivity timeout and checks the lease. */
export const CHECK_INTERVAL_MS = 60_000;
/** Default keep-alive window (inactivity timeout and initial lease after a start). */
export const DEFAULT_KEEPALIVE_WINDOW_MS = 10 * 60_000;
/** setInactivityTimeout() accepts at most 6 hours. */
export const MAX_INACTIVITY_TIMEOUT_MS = 6 * 60 * 60_000;
/** The window must outlast the alarm cadence or the instance could stop between checks. */
export const MIN_KEEPALIVE_WINDOW_MS = 2 * CHECK_INTERVAL_MS;
/** How long past keepAliveUntil the worker waits before saving and stopping on its own. */
export const EXPIRY_GRACE_MS = 2 * 60_000;
/** Container snapshots live 30 days from creation or the last restore. */
export const SNAPSHOT_TTL_MS = 30 * 24 * 60 * 60_000;
/** Exec output kept per stream (debug/health use only). */
export const EXEC_OUTPUT_CAP_BYTES = 1 << 20;
export const DEFAULT_IMAGE = "machine";
export const DEFAULT_ENTRYPOINT = ["/opt/ton618/bin/ton618-daemon", "machine"];
/** ton618 "small": 1 vCPU, 4 GiB, Cloudflare's 20 GB disk maximum. */
export const DEFAULT_INSTANCE: InstanceSpec = { vcpu: 1, memoryMib: 4096, diskMb: 20_000 };

const RECORD_KEY = "machine";

export interface StartReply {
  started: boolean;
  machine: MachineStatus;
}

export interface StopReply {
  alreadyStopped: boolean;
  machine: MachineStatus;
  snapshot?: SnapshotResult;
}

export interface DeleteReply {
  deleted: true;
  snapshotId?: string;
}

/**
 * MachineSandbox owns the Cloudflare container behind one ton618 machine. It is addressed by
 * name (the machine id) and keeps the generation, the latest snapshot and the lease in storage.
 *
 * The container runs ton618-daemon in machine mode, which dials the ton618 server on its own;
 * that traffic does not pass through this object, so Cloudflare would stop the container once
 * the object goes idle. The object therefore keeps the container alive with an alarm that
 * re-arms setInactivityTimeout() while the lease (keepAliveUntil) is in the future. ton618's
 * controller extends the lease through /keepalive and stops the machine through /stop.
 */
export class MachineSandbox extends DurableObject<Env> {
  private queue: Promise<unknown> = Promise.resolve();
  private busy = 0;

  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    const container = ctx.container;
    // A restarted object (deploy, eviction between alarms) has lost both the inactivity timeout
    // and the monitor() call, while the container may still be running.
    if (container?.running) {
      void ctx.blockConcurrencyWhile(async () => {
        await container.setInactivityTimeout(this.windowMs());
        const record = await this.load();
        if (record?.state === "running") this.watch(record.generation);
      });
    }
  }

  start(req: StartRequest): Promise<Reply> {
    return this.exclusive(() =>
      reply(async () => {
        const container = this.requireContainer();
        await this.reconcile();
        const now = Date.now();
        const prev = await this.load();
        const machineId = prev?.machineId ?? this.machineId();
        if (req.resume && !prev) {
          // Nothing stored to resume (env with the node token, instance, snapshot): ton618 must
          // create the machine with a full start request instead.
          throw new ApiError(404, "not_found", `machine ${machineId} has nothing to resume; start it with image or snapshotId and its env`);
        }
        if (prev && req.generation < prev.generation) {
          throw new ApiError(409, "stale_generation", `machine ${machineId} is at generation ${prev.generation}; start for generation ${req.generation} refused`);
        }
        if (container.running && prev?.state === "running") {
          if (prev.generation === req.generation) {
            // Idempotent retry: same generation already running. Refresh the lease only.
            const record: MachineRecord = { ...prev, keepAliveUntil: Math.max(prev.keepAliveUntil, req.keepAliveUntil ?? now + this.windowMs()), lastActivity: now, updatedAt: now };
            await this.save(record);
            await this.armKeepAlive(container);
            return { started: false, machine: await this.status(record) } satisfies StartReply;
          }
        }
        if (container.running) {
          // A newer generation replaces whatever still runs (the controller decided it is gone).
          await this.destroyContainer(container, `superseded by generation ${req.generation}`);
        }

        const source = this.resolveSource(container, req, prev);
        const instance = req.instance ?? (req.resume ? prev?.instance : undefined) ?? DEFAULT_INSTANCE;
        const env = req.env ?? (req.resume ? prev?.env : undefined) ?? {};
        const callerLabels = withoutIdentityLabels(req.labels ?? (req.resume ? prev?.labels : undefined) ?? {});
        const labels = withIdentityLabels(callerLabels, machineId, req.generation);
        const entrypoint = req.entrypoint ?? (req.resume ? prev?.entrypoint : undefined) ?? parseEntrypointVar(this.env.DEFAULT_ENTRYPOINT, DEFAULT_ENTRYPOINT);
        const enableInternet = req.enableInternet ?? (req.resume ? prev?.enableInternet : undefined) ?? true;

        const base = { entrypoint, enableInternet, env, labels, instance } satisfies Partial<ContainerStartupOptions>;
        try {
          container.start(source.snapshotId ? { ...base, containerSnapshot: { id: source.snapshotId } } : { ...base, image: source.imageRef ?? "" });
        } catch (err) {
          if (err instanceof TypeError || err instanceof RangeError) {
            throw new ApiError(400, "invalid_start", `Cloudflare rejected the start options: ${err.message}`);
          }
          throw new ApiError(502, "start_failed", `container start failed: ${errorMessage(err)}`);
        }

        const record: MachineRecord = {
          machineId,
          generation: req.generation,
          state: "running",
          instance,
          env,
          labels: callerLabels,
          entrypoint,
          enableInternet,
          keepAliveUntil: req.keepAliveUntil ?? now + this.windowMs(),
          lastActivity: now,
          startedAt: now,
          createdAt: prev?.createdAt ?? now,
          updatedAt: now,
        };
        if (source.imageName) record.image = source.imageName;
        else if (prev?.image) record.image = prev.image;
        // A start from an image begins a new filesystem lineage: the previous snapshot no longer
        // describes this machine (ton618 keeps its id on the old instance for cleanup).
        if (source.snapshotId) {
          record.snapshotId = source.snapshotId;
          record.restoredFrom = source.snapshotId;
          record.snapshotOwned = false;
          if (source.snapshotId === prev?.snapshotId) {
            if (prev.snapshotOwned !== undefined) record.snapshotOwned = prev.snapshotOwned;
            if (prev.snapshotGeneration !== undefined) record.snapshotGeneration = prev.snapshotGeneration;
            if (prev.snapshotName) record.snapshotName = prev.snapshotName;
            if (prev.snapshotSizeBytes !== undefined) record.snapshotSizeBytes = prev.snapshotSizeBytes;
            if (prev.snapshotAt !== undefined) record.snapshotAt = prev.snapshotAt;
          }
          // Restoring refreshes the snapshot's 30-day time-to-live.
          record.snapshotExpiresAt = now + SNAPSHOT_TTL_MS;
        }
        await this.save(record);
        await this.armKeepAlive(container);
        this.watch(record.generation);
        return { started: true, machine: await this.status(record) } satisfies StartReply;
      }),
    );
  }

  keepAlive(req: KeepAliveRequest): Promise<Reply> {
    return this.exclusive(() =>
      reply(async () => {
        const container = this.requireContainer();
        await this.reconcile();
        const record = await this.requireRunning(req.generation);
        const now = Date.now();
        const next: MachineRecord = { ...record, keepAliveUntil: req.until, lastActivity: now, updatedAt: now };
        await this.save(next);
        await this.armKeepAlive(container);
        return this.status(next);
      }),
    );
  }

  snapshot(req: SnapshotRequest): Promise<Reply> {
    return this.exclusive(() =>
      reply(async () => {
        const container = this.requireContainer();
        await this.reconcile();
        const record = await this.requireRunning(req.generation);
        const { result } = await this.takeSnapshot(container, record, req.name);
        return result;
      }),
    );
  }

  stop(req: StopRequest): Promise<Reply> {
    return this.exclusive(() =>
      reply(async () => {
        const container = this.requireContainer();
        await this.reconcile();
        const record = await this.load();
        if (!record) throw new ApiError(404, "not_found", `machine ${this.machineId()} is unknown to this worker`);
        if (req.generation !== undefined && req.generation < record.generation) {
          throw new ApiError(409, "stale_generation", `machine ${record.machineId} is at generation ${record.generation}; stop for generation ${req.generation} refused`);
        }
        if (!container.running || record.state !== "running") {
          const out: StopReply = { alreadyStopped: true, machine: await this.status(record) };
          const latest = snapshotResult(record);
          if (latest) out.snapshot = latest;
          return out;
        }
        let current = record;
        let snap: SnapshotResult | undefined;
        if (req.snapshot) {
          const recent = recentSnapshot(record, req.reuseSnapshotWithinMs, Date.now());
          if (recent) {
            snap = recent;
          } else {
            // A failed snapshot leaves the container running so no work is lost.
            const taken = await this.takeSnapshot(container, record, req.snapshotName);
            current = taken.record;
            snap = taken.result;
          }
        }
        await this.destroyContainer(container, "stop requested");
        const now = Date.now();
        const stopped: MachineRecord = { ...current, state: "stopped", stopReason: "stop_requested", exitCode: null, stoppedAt: now, keepAliveUntil: now, updatedAt: now };
        await this.save(stopped);
        await this.ctx.storage.deleteAlarm();
        const out: StopReply = { alreadyStopped: false, machine: await this.status(stopped) };
        if (snap) out.snapshot = snap;
        return out;
      }),
    );
  }

  /**
   * Destroys the container and forgets the machine. A snapshot the machine took is returned (not
   * deleted) so the caller can remove it with DELETE /v1/snapshots/:id when nothing else needs it.
   */
  destroy(generation?: number): Promise<Reply> {
    return this.exclusive(() =>
      reply(async () => {
        const container = this.ctx.container;
        const record = await this.load();
        if (record && generation !== undefined && generation < record.generation) {
          throw new ApiError(409, "stale_generation", `machine ${record.machineId} is at generation ${record.generation}; delete for generation ${generation} refused`);
        }
        if (container?.running) await this.destroyContainer(container, "machine deleted");
        await this.ctx.storage.deleteAlarm();
        await this.ctx.storage.deleteAll();
        await this.registry(record?.machineId ?? this.machineId(), (r, id) => r.remove(id));
        const out: DeleteReply = { deleted: true };
        if (record?.snapshotId && record.snapshotOwned) out.snapshotId = record.snapshotId;
        return out;
      }),
    );
  }

  /** Read-only: a stop nobody observed is reported, and persisted by the next mutating call. */
  inspect(): Promise<Reply> {
    return reply(async () => {
      const record = await this.load();
      if (!record) throw new ApiError(404, "not_found", `machine ${this.machineId()} is unknown to this worker`);
      if (record.state === "running" && !this.ctx.container?.running) {
        return this.status({ ...record, state: "stopped", stopReason: "stopped_unobserved", exitCode: null });
      }
      return this.status(record);
    });
  }

  exec(req: ExecRequest): Promise<Reply> {
    return reply(async () => {
      const container = this.requireContainer();
      const record = await this.requireRunning(req.generation);
      this.busy++;
      const abort = new AbortController();
      let timedOut = false;
      const timer = setTimeout(() => {
        timedOut = true;
        abort.abort(new Error("exec timed out"));
      }, req.timeoutMs);
      try {
        const opts: ContainerExecOptions = { signal: abort.signal, stdout: "pipe", stderr: "pipe" };
        if (req.cwd) opts.cwd = req.cwd;
        const proc = await container.exec(req.argv, opts);
        const [stdout, stderr, exitCode] = await Promise.all([readCapped(proc.stdout), readCapped(proc.stderr), proc.exitCode]);
        const out: ExecResult = { exitCode, stdout: stdout.text, stderr: stderr.text, timedOut, truncated: stdout.truncated || stderr.truncated };
        return out;
      } catch (err) {
        throw new ApiError(502, "exec_failed", `exec failed: ${errorMessage(err)}`);
      } finally {
        clearTimeout(timer);
        this.busy--;
        const latest = await this.load();
        if (latest?.state === "running" && latest.generation === record.generation) {
          await this.save({ ...latest, lastActivity: Date.now(), updatedAt: Date.now() });
        }
      }
    });
  }

  async alarm(): Promise<void> {
    await this.exclusive(async () => {
      await this.reconcile();
      const record = await this.load();
      const container = this.ctx.container;
      if (!record || record.state !== "running" || !container?.running) return;
      const now = Date.now();
      if (record.keepAliveUntil > now) {
        await this.armKeepAlive(container);
        return;
      }
      if (this.busy > 0 || now < record.keepAliveUntil + EXPIRY_GRACE_MS) {
        // Keep the instance up through the grace period (or a running exec) and check again.
        await container.setInactivityTimeout(this.windowMs());
        await this.ctx.storage.setAlarm(now + CHECK_INTERVAL_MS);
        return;
      }
      // Nobody renewed the lease: save the filesystem and stop, instead of letting Cloudflare's
      // inactivity timeout kill the instance with its files.
      let current = record;
      let reason = "keepalive_expired";
      try {
        current = (await this.takeSnapshot(container, record, `ton618-${record.machineId}-g${record.generation}-expired`)).record;
      } catch (err) {
        reason = `keepalive_expired (snapshot failed: ${errorMessage(err)})`;
      }
      await this.destroyContainer(container, "keepalive expired");
      const stoppedAt = Date.now();
      await this.save({ ...current, state: "stopped", stopReason: reason, exitCode: null, stoppedAt, updatedAt: stoppedAt });
    });
  }

  // --- internals ---------------------------------------------------------------------------

  private exclusive<T>(op: () => Promise<T>): Promise<T> {
    const result = this.queue.then(op);
    this.queue = result.catch(() => {});
    return result;
  }

  private requireContainer(): Container {
    const container = this.ctx.container;
    if (!container) throw new ApiError(500, "not_configured", "this Durable Object has no container; check the containers entry in wrangler.jsonc");
    return container;
  }

  private async requireRunning(generation: number | undefined): Promise<MachineRecord> {
    const record = await this.load();
    if (!record) throw new ApiError(404, "not_found", `machine ${this.machineId()} is unknown to this worker`);
    if (generation !== undefined && generation !== record.generation) {
      throw new ApiError(409, "stale_generation", `machine ${record.machineId} is at generation ${record.generation}, not ${generation}`);
    }
    if (record.state !== "running" || !this.ctx.container?.running) {
      throw new ApiError(409, "not_running", `machine ${record.machineId} is not running (${record.state}${record.stopReason ? `: ${record.stopReason}` : ""})`);
    }
    return record;
  }

  private resolveSource(container: Container, req: StartRequest, prev: MachineRecord | undefined): { imageName?: string; imageRef?: string; snapshotId?: string } {
    if (req.snapshotId) return { snapshotId: req.snapshotId };
    if (!req.image && req.resume && prev?.snapshotId) return { snapshotId: prev.snapshotId };
    const name = req.image ?? (req.resume ? prev?.image : undefined) ?? (this.env.DEFAULT_IMAGE || DEFAULT_IMAGE);
    const images = safeImages(container);
    const ref = images[name];
    if (ref) return { imageName: name, imageRef: ref };
    // Registry references (cloudflare/debian-trixie, registry.cloudflare.com/...) pass through.
    if (name.includes("/")) return { imageName: name, imageRef: name };
    const known = Object.keys(images);
    throw new ApiError(
      400,
      "unknown_image",
      `image ${JSON.stringify(name)} is not configured in this worker${known.length ? ` (configured: ${known.join(", ")})` : " (no images configured)"}`,
    );
  }

  private async takeSnapshot(container: Container, record: MachineRecord, name: string | undefined): Promise<{ record: MachineRecord; result: SnapshotResult }> {
    let snap: ContainerSnapshot;
    try {
      snap = await container.snapshotContainer(name ? { name } : {});
    } catch (err) {
      throw new ApiError(502, "snapshot_failed", `snapshotContainer failed: ${errorMessage(err)}`);
    }
    const now = Date.now();
    const next: MachineRecord = {
      ...record,
      snapshotId: snap.id,
      snapshotOwned: true,
      snapshotGeneration: record.generation,
      snapshotSizeBytes: snap.size,
      snapshotAt: now,
      snapshotExpiresAt: now + SNAPSHOT_TTL_MS,
      lastActivity: now,
      updatedAt: now,
    };
    const snapName = snap.name ?? name;
    if (snapName) next.snapshotName = snapName;
    else delete next.snapshotName;
    await this.save(next);
    const result: SnapshotResult = { snapshotId: snap.id, sizeBytes: snap.size, expiresAt: new Date(now + SNAPSHOT_TTL_MS).toISOString() };
    if (snapName) result.name = snapName;
    return { record: next, result };
  }

  private async destroyContainer(container: Container, reason: string): Promise<void> {
    try {
      await container.destroy(reason);
    } catch (err) {
      if (container.running) throw new ApiError(502, "destroy_failed", `container destroy failed: ${errorMessage(err)}`);
    }
  }

  private async armKeepAlive(container: Container): Promise<void> {
    await container.setInactivityTimeout(this.windowMs());
    const alarm = await this.ctx.storage.getAlarm();
    const next = Date.now() + CHECK_INTERVAL_MS;
    if (alarm === null || alarm > next) await this.ctx.storage.setAlarm(next);
  }

  /** Records a stop that monitor() missed (the object was not in memory). Call inside exclusive(). */
  private async reconcile(): Promise<void> {
    const record = await this.load();
    if (record?.state === "running" && !this.ctx.container?.running) {
      await this.onStop(record.generation, "stopped_unobserved", null);
    }
  }

  private watch(generation: number): void {
    let pending: Promise<void>;
    try {
      pending = this.requireContainer().monitor();
    } catch (err) {
      console.error("machines-worker: monitor() unavailable", err);
      return;
    }
    // Through the queue, so a stop that this object causes (stop, delete, a newer start) records
    // its own reason first and the monitor result then finds nothing left to record.
    const record = (reason: string, exitCode: number | null) => this.exclusive(() => this.onStop(generation, reason, exitCode));
    this.ctx.waitUntil(
      pending.then(
        () => record("exited", 0),
        (err: unknown) => {
          const exitCode = (err as { exitCode?: unknown } | null)?.exitCode;
          if (typeof exitCode === "number") return record("exited", exitCode);
          return record(errorMessage(err), null);
        },
      ),
    );
  }

  /** Call inside exclusive(). */
  private async onStop(generation: number, reason: string, exitCode: number | null): Promise<void> {
    const record = await this.load();
    // Record each stop once, and only for the generation that was being watched.
    if (!record || record.state !== "running" || record.generation !== generation) return;
    if (this.ctx.container?.running) return;
    const now = Date.now();
    const state: MachineState = exitCode === 0 || reason === "stopped_unobserved" ? "stopped" : "failed";
    await this.save({ ...record, state, stopReason: reason, exitCode, stoppedAt: now, updatedAt: now });
    await this.ctx.storage.deleteAlarm();
  }

  private async status(record: MachineRecord): Promise<MachineStatus> {
    const container = this.ctx.container;
    const running = record.state === "running" && Boolean(container?.running);
    let labels: Record<string, string> = {};
    if (running && container) {
      try {
        labels = (await container.inspect())?.labels ?? {};
      } catch (err) {
        console.error("machines-worker: inspect() failed", err);
      }
    }
    const out: MachineStatus = {
      machineId: record.machineId,
      running,
      state: record.state,
      generation: record.generation,
      instance: record.instance,
      labels,
      keepAliveUntil: new Date(record.keepAliveUntil).toISOString(),
      lastActivity: new Date(record.lastActivity).toISOString(),
      createdAt: new Date(record.createdAt).toISOString(),
      updatedAt: new Date(record.updatedAt).toISOString(),
    };
    if (record.image) out.image = record.image;
    if (record.snapshotId) out.snapshotId = record.snapshotId;
    if (record.snapshotOwned !== undefined) out.snapshotOwned = record.snapshotOwned;
    if (record.snapshotName) out.snapshotName = record.snapshotName;
    if (record.snapshotSizeBytes !== undefined) out.snapshotSizeBytes = record.snapshotSizeBytes;
    const optionalTimes = { snapshotAt: record.snapshotAt, snapshotExpiresAt: record.snapshotExpiresAt, startedAt: record.startedAt, stoppedAt: record.stoppedAt };
    for (const [k, v] of Object.entries(optionalTimes)) {
      const t = iso(v);
      if (t) (out as unknown as Record<string, string>)[k] = t;
    }
    if (record.restoredFrom) out.restoredFrom = record.restoredFrom;
    if (record.stopReason) out.stopReason = record.stopReason;
    if (record.exitCode !== undefined) out.exitCode = record.exitCode;
    return out;
  }

  private load(): Promise<MachineRecord | undefined> {
    return this.ctx.storage.get<MachineRecord>(RECORD_KEY);
  }

  private async save(record: MachineRecord): Promise<void> {
    await this.ctx.storage.put(RECORD_KEY, record);
    await this.registry(record.machineId, (r, id) => r.upsert(registryEntry(id, record.generation, record.state, record.updatedAt, record.snapshotOwned ? record.snapshotId : undefined)));
  }

  /** Index updates are best-effort: the machine record is the source of truth. */
  private async registry(machineId: string, op: (r: DurableObjectStub<Registry>, id: string) => Promise<void>): Promise<void> {
    try {
      await op(this.env.REGISTRY.getByName(REGISTRY_NAME), machineId);
    } catch (err) {
      console.error("machines-worker: registry update failed", err);
    }
  }

  private machineId(): string {
    return this.ctx.id.name ?? this.ctx.id.toString();
  }

  private windowMs(): number {
    const raw = Number(this.env.KEEPALIVE_WINDOW_MS);
    if (!Number.isFinite(raw) || raw <= 0) return DEFAULT_KEEPALIVE_WINDOW_MS;
    return Math.min(Math.max(Math.trunc(raw), MIN_KEEPALIVE_WINDOW_MS), MAX_INACTIVITY_TIMEOUT_MS);
  }
}

/** The snapshot this machine took of its running generation within `withinMs`, if any. */
export function recentSnapshot(record: MachineRecord, withinMs: number | undefined, now: number): SnapshotResult | undefined {
  if (!withinMs || !record.snapshotOwned || record.snapshotGeneration !== record.generation || record.snapshotAt === undefined) return undefined;
  if (now - record.snapshotAt > withinMs) return undefined;
  return snapshotResult(record);
}

export function snapshotResult(record: MachineRecord): SnapshotResult | undefined {
  if (!record.snapshotId) return undefined;
  const out: SnapshotResult = {
    snapshotId: record.snapshotId,
    sizeBytes: record.snapshotSizeBytes ?? 0,
    expiresAt: new Date(record.snapshotExpiresAt ?? (record.snapshotAt ?? record.updatedAt) + SNAPSHOT_TTL_MS).toISOString(),
  };
  if (record.snapshotName) out.name = record.snapshotName;
  return out;
}

function safeImages(container: Container): Record<string, string> {
  try {
    return container.images ?? {};
  } catch {
    // `images` exists only under the durable_object scheduling policy.
    return {};
  }
}

async function readCapped(stream: ReadableStream | null): Promise<{ text: string; truncated: boolean }> {
  if (!stream) return { text: "", truncated: false };
  const reader = stream.getReader();
  const chunks: Uint8Array[] = [];
  let kept = 0;
  let truncated = false;
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    const chunk = value instanceof Uint8Array ? value : new Uint8Array(value as ArrayBuffer);
    if (kept < EXEC_OUTPUT_CAP_BYTES) {
      const take = chunk.subarray(0, EXEC_OUTPUT_CAP_BYTES - kept);
      chunks.push(take);
      kept += take.byteLength;
      if (take.byteLength < chunk.byteLength) truncated = true;
    } else {
      truncated = true; // keep draining so the process is not blocked on a full pipe
    }
  }
  const all = new Uint8Array(kept);
  let off = 0;
  for (const c of chunks) {
    all.set(c, off);
    off += c.byteLength;
  }
  return { text: new TextDecoder().decode(all), truncated };
}
