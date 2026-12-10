import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { handle, matchRoute } from "../src/router";
import { CHECK_INTERVAL_MS, DEFAULT_INSTANCE, EXPIRY_GRACE_MS, SNAPSHOT_TTL_MS } from "../src/machine";
import { FakeWorld, req } from "./fakes";

const T0 = Date.parse("2026-12-11T00:00:00Z");

/** Lets monitor() callbacks queued through exclusive() run. */
const settle = () => new Promise((r) => setTimeout(r, 0));

async function call(world: FakeWorld, method: string, path: string, body?: unknown, token?: string | null) {
  const res = await handle(req(method, path, body, token === undefined ? "secret-token" : token), world.env);
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : null, headers: res.headers };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(T0);
});

afterEach(() => {
  vi.useRealTimers();
});

describe("matchRoute", () => {
  it("maps every endpoint", () => {
    expect(matchRoute("GET", "/v1/health")).toEqual({ kind: "health" });
    expect(matchRoute("GET", "/v1/machines")).toEqual({ kind: "list" });
    expect(matchRoute("GET", "/v1/machines/m1")).toEqual({ kind: "get", machineId: "m1" });
    expect(matchRoute("HEAD", "/v1/machines/m1")).toEqual({ kind: "get", machineId: "m1" });
    expect(matchRoute("DELETE", "/v1/machines/m1")).toEqual({ kind: "delete", machineId: "m1" });
    for (const action of ["start", "keepalive", "snapshot", "stop", "exec"]) {
      expect(matchRoute("POST", `/v1/machines/m1/${action}`)).toEqual({ kind: "action", machineId: "m1", action });
    }
    expect(matchRoute("DELETE", "/v1/snapshots/s-1")).toEqual({ kind: "deleteSnapshot", snapshotId: "s-1" });
    expect(matchRoute("GET", "/v1/machines/m%2D1")).toEqual({ kind: "get", machineId: "m-1" });
    expect(matchRoute("GET", "/v1/machines/m1/")).toEqual({ kind: "get", machineId: "m1" });
  });

  it("separates unknown paths from wrong methods", () => {
    expect(matchRoute("GET", "/")).toBeNull();
    expect(matchRoute("GET", "/v2/health")).toBeNull();
    expect(matchRoute("POST", "/v1/machines/m1/reboot")).toBeNull();
    expect(matchRoute("GET", "/v1/machines/m1/start")).toEqual({ kind: "methodNotAllowed", allow: "POST" });
    expect(matchRoute("POST", "/v1/machines/m1")).toEqual({ kind: "methodNotAllowed", allow: "GET, DELETE" });
    expect(matchRoute("POST", "/v1/health")).toEqual({ kind: "methodNotAllowed", allow: "GET" });
  });
});

describe("auth", () => {
  it("rejects missing and wrong tokens", async () => {
    const world = new FakeWorld();
    expect((await call(world, "GET", "/v1/health", undefined, null)).status).toBe(401);
    const wrong = await call(world, "GET", "/v1/health", undefined, "nope");
    expect(wrong.status).toBe(401);
    expect(wrong.body).toEqual({ code: "unauthorized", error: "missing or invalid bearer token", message: "missing or invalid bearer token" });
    expect(wrong.headers.get("www-authenticate")).toContain("Bearer");
  });

  it("checks auth before revealing allowed methods", async () => {
    const world = new FakeWorld();
    expect((await call(world, "GET", "/v1/machines/m1/start", undefined, null)).status).toBe(401);
    const res = await call(world, "GET", "/v1/machines/m1/start");
    expect(res.status).toBe(405);
    expect(res.headers.get("allow")).toBe("POST");
  });

  it("fails closed when the worker has no token", async () => {
    const world = new FakeWorld({ TON618_CF_TOKEN: "" });
    const res = await call(world, "GET", "/v1/health", undefined, "");
    expect(res.status).toBe(500);
    expect(res.body.code).toBe("not_configured");
  });

  it("serves health with the snapshot-deletion capability", async () => {
    const world = new FakeWorld();
    const res = await call(world, "GET", "/v1/health");
    expect(res.status).toBe(200);
    expect(res.body).toMatchObject({ ok: true, version: "v1", snapshotDeletion: false });
  });
});

describe("start", () => {
  it("starts from the configured image with daemon entrypoint, internet and keepalive", async () => {
    const world = new FakeWorld();
    const res = await call(world, "POST", "/v1/machines/m1/start", {
      generation: 1,
      env: { TON618_NODE_ID: "machine-m1", TON618_NODE_TOKEN: "ton_nt_x" },
      labels: { "ton618.ws": "w1" },
      instance: { vcpu: 1, memoryMib: 4096, diskMb: 20000 },
    });
    expect(res.status).toBe(200);
    expect(res.body.started).toBe(true);
    expect(res.body.machine).toMatchObject({ machineId: "m1", running: true, state: "running", generation: 1, image: "machine" });
    expect(res.body.machine.labels).toEqual({ "ton618.ws": "w1", "ton618.machine": "m1", "ton618.gen": "1" });
    expect(res.body.machine.keepAliveUntil).toBe(new Date(T0 + 600_000).toISOString());
    // The node token never leaves the worker.
    expect(JSON.stringify(res.body)).not.toContain("ton_nt_x");

    const { ctx } = world.sandbox("m1");
    const container = ctx.container!;
    expect(container.startCalls).toHaveLength(1);
    expect(container.startCalls[0]).toEqual({
      entrypoint: ["/opt/ton618/bin/ton618-daemon", "machine"],
      enableInternet: true,
      env: { TON618_NODE_ID: "machine-m1", TON618_NODE_TOKEN: "ton_nt_x" },
      labels: { "ton618.ws": "w1", "ton618.machine": "m1", "ton618.gen": "1" },
      instance: { vcpu: 1, memoryMib: 4096, diskMb: 20000 },
      image: "registry.cloudflare.com/acct/machine@sha256:abc",
    });
    expect(container.inactivityTimeouts).toEqual([600_000]);
    expect(ctx.storage.alarm).toBe(T0 + CHECK_INTERVAL_MS);
  });

  it("uses DEFAULT_ENTRYPOINT, DEFAULT_IMAGE and the default instance", async () => {
    const world = new FakeWorld({ DEFAULT_ENTRYPOINT: '["sleep","infinity"]', DEFAULT_IMAGE: "dev" });
    world.sandbox("m1").ctx.container!.images = { dev: "local/dev:1" };
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    expect(res.status).toBe(200);
    const start = world.sandbox("m1").ctx.container!.startCalls[0]!;
    expect(start.entrypoint).toEqual(["sleep", "infinity"]);
    expect((start as { image?: string }).image).toBe("local/dev:1");
    expect(start.instance).toEqual(DEFAULT_INSTANCE);
  });

  it("is idempotent for the same generation", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 2 });
    const again = await call(world, "POST", "/v1/machines/m1/start", { generation: 2 });
    expect(again.status).toBe(200);
    expect(again.body.started).toBe(false);
    expect(world.sandbox("m1").ctx.container!.startCalls).toHaveLength(1);
  });

  it("refuses an older generation and replaces a running one for a newer generation", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 2 });
    const stale = await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    expect(stale.status).toBe(409);
    expect(stale.body.code).toBe("stale_generation");

    const newer = await call(world, "POST", "/v1/machines/m1/start", { generation: 3 });
    expect(newer.status).toBe(200);
    expect(newer.body.machine.generation).toBe(3);
    const container = world.sandbox("m1").ctx.container!;
    expect(container.destroyCalls).toEqual(["superseded by generation 3"]);
    expect(container.startCalls).toHaveLength(2);
    await settle();
    // The superseded generation's monitor result must not mark generation 3 stopped.
    const got = await call(world, "GET", "/v1/machines/m1");
    expect(got.body).toMatchObject({ running: true, state: "running", generation: 3 });
  });

  it("restores from an explicit snapshot and refreshes its TTL", async () => {
    const world = new FakeWorld();
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 1, snapshotId: "snap-xyz" });
    expect(res.status).toBe(200);
    const start = world.sandbox("m1").ctx.container!.startCalls[0]!;
    expect(start).toMatchObject({ containerSnapshot: { id: "snap-xyz" } });
    expect("image" in start).toBe(false);
    expect(res.body.machine).toMatchObject({
      snapshotId: "snap-xyz",
      snapshotOwned: false,
      restoredFrom: "snap-xyz",
      snapshotExpiresAt: new Date(T0 + SNAPSHOT_TTL_MS).toISOString(),
    });
    // A shared (prebuild) snapshot is never handed back for deletion or listed for GC.
    expect((await call(world, "GET", "/v1/machines")).body.machines[0].snapshotId).toBeUndefined();
    expect((await call(world, "DELETE", "/v1/machines/m1")).body).toEqual({ deleted: true });
  });

  it("resume restarts from the stored snapshot with the stored env", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1, env: { A: "1" }, instance: "standard-3" });
    await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true });
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 2, resume: true });
    expect(res.status).toBe(200);
    const start = world.sandbox("m1").ctx.container!.startCalls[1]!;
    expect(start).toMatchObject({ containerSnapshot: { id: "snap-1" }, env: { A: "1" }, instance: "standard-3" });
    expect(start.labels).toEqual({ "ton618.machine": "m1", "ton618.gen": "2" });
    // Restoring its own snapshot keeps ownership.
    expect(res.body.machine).toMatchObject({ snapshotId: "snap-1", snapshotOwned: true, restoredFrom: "snap-1" });
  });

  it("drops the old snapshot when a new generation starts from an image", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true });
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 2 });
    expect(res.body.machine.snapshotId).toBeUndefined();
    expect(world.sandbox("m1").ctx.container!.startCalls[1]).toMatchObject({ image: "registry.cloudflare.com/acct/machine@sha256:abc" });
    // An explicit image wins over resume's stored snapshot.
    await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true });
    await call(world, "POST", "/v1/machines/m1/start", { generation: 3, resume: true, image: "machine" });
    expect("containerSnapshot" in world.sandbox("m1").ctx.container!.startCalls[2]!).toBe(false);
  });

  it("refuses resume when nothing is stored", async () => {
    const world = new FakeWorld();
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 1, resume: true });
    expect(res.status).toBe(404);
    expect(res.body.code).toBe("not_found");
    expect(world.sandbox("m1").ctx.container!.startCalls).toHaveLength(0);
  });

  it("rejects an unknown image name with the configured names", async () => {
    const world = new FakeWorld();
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 1, image: "nope" });
    expect(res.status).toBe(400);
    expect(res.body.code).toBe("unknown_image");
    expect(res.body.message).toContain("machine");
  });

  it("passes registry references through", async () => {
    const world = new FakeWorld();
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 1, image: "cloudflare/debian-trixie" });
    expect(res.status).toBe(200);
    expect(world.sandbox("m1").ctx.container!.startCalls[0]).toMatchObject({ image: "cloudflare/debian-trixie" });
  });

  it("maps start() validation errors to 400", async () => {
    const world = new FakeWorld();
    world.sandbox("m1").ctx.container!.startError = new RangeError("invalid instance");
    const res = await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    expect(res.status).toBe(400);
    expect(res.body.code).toBe("invalid_start");
  });

  it("rejects bad JSON and invalid machine ids", async () => {
    const world = new FakeWorld();
    expect((await call(world, "POST", "/v1/machines/m1/start", "{")).body.code).toBe("invalid_json");
    expect((await call(world, "POST", "/v1/machines/m1/start", "[1]")).body.code).toBe("invalid_json");
    expect((await call(world, "POST", "/v1/machines/bad%20id/start", { generation: 1 })).body.code).toBe("invalid_machine_id");
  });
});

describe("keepalive and the alarm", () => {
  it("extends the lease and re-arms the inactivity timeout", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    const until = new Date(T0 + 3_600_000).toISOString();
    const res = await call(world, "POST", "/v1/machines/m1/keepalive", { until, generation: 1 });
    expect(res.status).toBe(200);
    expect(res.body.keepAliveUntil).toBe(until);
    expect(world.sandbox("m1").ctx.container!.inactivityTimeouts).toEqual([600_000, 600_000]);
  });

  it("refuses keepalive for a stopped machine or another generation", async () => {
    const world = new FakeWorld();
    expect((await call(world, "POST", "/v1/machines/m1/keepalive", { until: T0 + 1000 })).status).toBe(404);
    await call(world, "POST", "/v1/machines/m1/start", { generation: 2 });
    expect((await call(world, "POST", "/v1/machines/m1/keepalive", { until: T0 + 1000, generation: 1 })).body.code).toBe("stale_generation");
    await call(world, "POST", "/v1/machines/m1/stop", {});
    expect((await call(world, "POST", "/v1/machines/m1/keepalive", { until: T0 + 1000 })).body.code).toBe("not_running");
  });

  it("re-arms every minute while the lease is live", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    const { ctx, obj } = world.sandbox("m1");
    ctx.storage.alarm = null;
    vi.setSystemTime(T0 + 5 * 60_000);
    await obj.alarm();
    expect(ctx.storage.alarm).toBe(T0 + 5 * 60_000 + CHECK_INTERVAL_MS);
    expect(ctx.container!.inactivityTimeouts.length).toBe(2);
    expect(ctx.container!.running).toBe(true);
  });

  it("keeps the instance through the grace period, then snapshots and stops", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1, keepAliveUntil: T0 + 60_000 });
    const { ctx, obj } = world.sandbox("m1");

    vi.setSystemTime(T0 + 60_000 + EXPIRY_GRACE_MS - 1);
    await obj.alarm();
    expect(ctx.container!.running).toBe(true);

    vi.setSystemTime(T0 + 60_000 + EXPIRY_GRACE_MS + 1);
    await obj.alarm();
    expect(ctx.container!.running).toBe(false);
    expect(ctx.container!.snapshotCalls).toEqual([{ name: "ton618-m1-g1-expired" }]);
    const got = await call(world, "GET", "/v1/machines/m1");
    expect(got.body).toMatchObject({ running: false, state: "stopped", stopReason: "keepalive_expired", snapshotId: "snap-1" });
  });

  it("still stops on expiry when the snapshot fails, and says so", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1, keepAliveUntil: T0 });
    const { ctx, obj } = world.sandbox("m1");
    ctx.container!.snapshotError = new Error("not supported locally");
    vi.setSystemTime(T0 + EXPIRY_GRACE_MS + 1);
    await obj.alarm();
    expect(ctx.container!.running).toBe(false);
    const got = await call(world, "GET", "/v1/machines/m1");
    expect(got.body.stopReason).toBe("keepalive_expired (snapshot failed: snapshotContainer failed: not supported locally)");
  });

  it("re-arms the inactivity timeout in the constructor after a restart", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    const { ctx } = world.restart("m1");
    await settle();
    expect(ctx.container!.inactivityTimeouts).toEqual([600_000, 600_000]);
  });

  it("clamps KEEPALIVE_WINDOW_MS to [2 checks, 6h]", async () => {
    const world = new FakeWorld({ KEEPALIVE_WINDOW_MS: String(48 * 3600_000) });
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    expect(world.sandbox("m1").ctx.container!.inactivityTimeouts).toEqual([6 * 3600_000]);
    const small = new FakeWorld({ KEEPALIVE_WINDOW_MS: "1000" });
    await call(small, "POST", "/v1/machines/m1/start", { generation: 1 });
    expect(small.sandbox("m1").ctx.container!.inactivityTimeouts).toEqual([2 * CHECK_INTERVAL_MS]);
  });
});

describe("snapshot and stop", () => {
  it("snapshots a running machine and reports a 30-day expiry", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    const res = await call(world, "POST", "/v1/machines/m1/snapshot", { name: "before-sleep" });
    expect(res.status).toBe(200);
    expect(res.body).toEqual({ snapshotId: "snap-1", name: "before-sleep", sizeBytes: 1000, expiresAt: new Date(T0 + SNAPSHOT_TTL_MS).toISOString() });
    const got = await call(world, "GET", "/v1/machines/m1");
    expect(got.body).toMatchObject({ running: true, snapshotId: "snap-1", snapshotName: "before-sleep", snapshotSizeBytes: 1000 });
  });

  it("maps snapshot failures to 502 and leaves the machine running", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    world.sandbox("m1").ctx.container!.snapshotError = new Error("boom");
    const res = await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true });
    expect(res.status).toBe(502);
    expect(res.body.code).toBe("snapshot_failed");
    expect(world.sandbox("m1").ctx.container!.running).toBe(true);
  });

  it("stops with a snapshot, records the reason and clears the alarm", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    const res = await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true, generation: 1 });
    expect(res.status).toBe(200);
    expect(res.body.alreadyStopped).toBe(false);
    expect(res.body.snapshot).toMatchObject({ snapshotId: "snap-1", sizeBytes: 1000 });
    expect(res.body.machine).toMatchObject({ running: false, state: "stopped", stopReason: "stop_requested", snapshotId: "snap-1", snapshotOwned: true });
    const { ctx } = world.sandbox("m1");
    expect(ctx.container!.destroyCalls).toEqual(["stop requested"]);
    expect(ctx.storage.alarm).toBeNull();
    await settle();
    // The monitor() rejection with the destroy reason must not overwrite stop_requested.
    expect((await call(world, "GET", "/v1/machines/m1")).body.stopReason).toBe("stop_requested");
  });

  it("reuses a snapshot of the same generation taken within reuseSnapshotWithinMs", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    await call(world, "POST", "/v1/machines/m1/snapshot", { name: "checkpoint" });
    vi.setSystemTime(T0 + 30_000);
    const res = await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true, reuseSnapshotWithinMs: 60_000 });
    expect(res.status).toBe(200);
    expect(res.body.snapshot).toMatchObject({ snapshotId: "snap-1", name: "checkpoint" });
    expect(world.sandbox("m1").ctx.container!.snapshotCalls).toHaveLength(1);
    expect(world.sandbox("m1").ctx.container!.running).toBe(false);
  });

  it("takes a fresh snapshot when the last one is too old or from another generation", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    await call(world, "POST", "/v1/machines/m1/snapshot", {});
    vi.setSystemTime(T0 + 61_000);
    const res = await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true, reuseSnapshotWithinMs: 60_000 });
    expect(res.body.snapshot.snapshotId).toBe("snap-2");

    // Generation 2 restored from snap-2: the restored snapshot is not "taken" by generation 2.
    await call(world, "POST", "/v1/machines/m1/start", { generation: 2, resume: true });
    const again = await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true, reuseSnapshotWithinMs: 600_000 });
    expect(again.body.snapshot.snapshotId).toBe("snap-3");
  });

  it("is idempotent once stopped and returns the latest snapshot", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true });
    const again = await call(world, "POST", "/v1/machines/m1/stop", { snapshot: true });
    expect(again.status).toBe(200);
    expect(again.body.alreadyStopped).toBe(true);
    expect(again.body.snapshot.snapshotId).toBe("snap-1");
    expect(world.sandbox("m1").ctx.container!.snapshotCalls).toHaveLength(1);
  });

  it("refuses a stop for an older generation", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 3 });
    const res = await call(world, "POST", "/v1/machines/m1/stop", { generation: 2 });
    expect(res.status).toBe(409);
    expect(world.sandbox("m1").ctx.container!.running).toBe(true);
  });

  it("404s for unknown machines", async () => {
    const world = new FakeWorld();
    expect((await call(world, "POST", "/v1/machines/m9/stop", {})).status).toBe(404);
    expect((await call(world, "GET", "/v1/machines/m9")).status).toBe(404);
    expect((await call(world, "POST", "/v1/machines/m9/snapshot", {})).status).toBe(404);
  });
});

describe("stop reasons", () => {
  it("records a clean exit and a crash from monitor()", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    world.sandbox("m1").ctx.container!.processExit(0);
    await settle();
    expect((await call(world, "GET", "/v1/machines/m1")).body).toMatchObject({ state: "stopped", stopReason: "exited", exitCode: 0 });

    await call(world, "POST", "/v1/machines/m2/start", { generation: 1 });
    world.sandbox("m2").ctx.container!.processExit(137);
    await settle();
    expect((await call(world, "GET", "/v1/machines/m2")).body).toMatchObject({ state: "failed", stopReason: "exited", exitCode: 137 });
  });

  it("reports a stop nobody observed, and persists it on the next write", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    world.sandbox("m1").ctx.container!.vanish();
    const got = await call(world, "GET", "/v1/machines/m1");
    expect(got.body).toMatchObject({ running: false, state: "stopped", stopReason: "stopped_unobserved", exitCode: null });
    const ka = await call(world, "POST", "/v1/machines/m1/keepalive", { until: T0 + 1000 });
    expect(ka.body.code).toBe("not_running");
    const list = await call(world, "GET", "/v1/machines");
    expect(list.body.machines[0]).toMatchObject({ machineId: "m1", state: "stopped" });
  });
});

describe("exec", () => {
  it("runs a command and returns its output", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    world.sandbox("m1").ctx.container!.execScript = { stdout: "Linux test 6.1\n", stderr: "warn\n", exitCode: 0 };
    const res = await call(world, "POST", "/v1/machines/m1/exec", { argv: ["uname", "-a"], cwd: "/workspace" });
    expect(res.status).toBe(200);
    expect(res.body).toEqual({ exitCode: 0, stdout: "Linux test 6.1\n", stderr: "warn\n", timedOut: false, truncated: false });
    expect(world.sandbox("m1").ctx.container!.execCalls[0]).toMatchObject({ cmd: ["uname", "-a"], options: { cwd: "/workspace" } });
  });

  it("kills a command that runs past timeoutMs", async () => {
    vi.useRealTimers();
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    world.sandbox("m1").ctx.container!.execScript = { hang: true };
    const res = await call(world, "POST", "/v1/machines/m1/exec", { argv: ["sleep", "100"], timeoutMs: 20 });
    expect(res.status).toBe(200);
    expect(res.body).toMatchObject({ exitCode: 137, timedOut: true });
  });

  it("refuses exec on a machine that is not running", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    await call(world, "POST", "/v1/machines/m1/stop", {});
    const res = await call(world, "POST", "/v1/machines/m1/exec", { argv: ["true"] });
    expect(res.status).toBe(409);
    expect(res.body.code).toBe("not_running");
  });
});

describe("delete and list", () => {
  it("lists every machine the worker started", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    await call(world, "POST", "/v1/machines/m2/start", { generation: 4 });
    await call(world, "POST", "/v1/machines/m2/stop", {});
    const res = await call(world, "GET", "/v1/machines");
    expect(res.status).toBe(200);
    expect(res.body.machines.map((m: { machineId: string; generation: number; state: string }) => [m.machineId, m.generation, m.state])).toEqual([
      ["m1", 1, "running"],
      ["m2", 4, "stopped"],
    ]);
    await call(world, "POST", "/v1/machines/m1/snapshot", {});
    const after = await call(world, "GET", "/v1/machines");
    expect(after.body.machines[0]).toMatchObject({ machineId: "m1", snapshotId: "snap-1" });
    expect(after.body.machines[1].snapshotId).toBeUndefined();
  });

  it("destroys the container, clears storage and leaves the snapshot id for cleanup", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 1 });
    await call(world, "POST", "/v1/machines/m1/snapshot", {});
    const res = await call(world, "DELETE", "/v1/machines/m1");
    expect(res.status).toBe(200);
    expect(res.body).toEqual({ deleted: true, snapshotId: "snap-1" });
    const { ctx } = world.sandbox("m1");
    expect(ctx.container!.running).toBe(false);
    expect(ctx.storage.data.size).toBe(0);
    expect(ctx.storage.alarm).toBeNull();
    expect((await call(world, "GET", "/v1/machines")).body.machines).toEqual([]);
    expect((await call(world, "GET", "/v1/machines/m1")).status).toBe(404);
    // Deleting again is fine.
    expect((await call(world, "DELETE", "/v1/machines/m1")).status).toBe(200);
  });

  it("fences delete by generation", async () => {
    const world = new FakeWorld();
    await call(world, "POST", "/v1/machines/m1/start", { generation: 5 });
    expect((await call(world, "DELETE", "/v1/machines/m1?generation=4")).status).toBe(409);
    expect((await call(world, "DELETE", "/v1/machines/m1?generation=5")).status).toBe(200);
  });
});
