import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { ThreadDetail } from "../protocol/targets";
import {
  createMemorySnapshotBackend,
  createMemorySnapshotCache,
  createSnapshotCache,
  selectSnapshotEvictions,
  snapshotKey,
  type SnapshotMeta,
} from "./snapshot-cache";

function detail(threadId: string, payloadChars = 0): ThreadDetail {
  return {
    thread: {
      id: threadId,
      targetId: "tgt",
      cwd: "/tmp",
      title: "x".repeat(payloadChars),
      harness: "claude-code",
      modelKey: "m",
      routeId: "r",
      status: "idle",
      lastActivityAt: "2026-12-01T00:00:00Z",
      createdAt: "2026-12-01T00:00:00Z",
      updatedAt: "2026-12-01T00:00:00Z",
    },
    turns: [],
    blocks: [],
    latestSeq: 1,
  } as unknown as ThreadDetail;
}

function clock(start = 1000) {
  let t = start;
  return { now: () => t, tick: (ms = 1) => (t += ms) };
}

describe("snapshot cache", () => {
  it("round-trips a snapshot within its scope only", async () => {
    const cache = createMemorySnapshotCache();
    await cache.put("scope-a", "t1", detail("t1"), 42);
    const hit = await cache.get("scope-a", "t1");
    assert.equal(hit?.latestSeq, 42);
    assert.equal(hit?.detail.thread.id, "t1");
    assert.equal(await cache.get("scope-b", "t1"), null);
    assert.equal(await cache.get("scope-a", "t2"), null);
  });

  it("evicts the least recently used snapshot beyond the entry cap", async () => {
    const c = clock();
    const cache = createMemorySnapshotCache(
      { maxEntries: 3, maxBytes: 1e9, maxEntryBytes: 1e9 },
      c.now,
    );
    for (const id of ["t1", "t2", "t3"]) {
      await cache.put("s", id, detail(id), 1);
      c.tick();
    }
    // Reading t1 makes it recent, so t2 is the one to go
    assert.ok(await cache.get("s", "t1"));
    c.tick();
    await cache.put("s", "t4", detail("t4"), 1);
    assert.ok(await cache.get("s", "t1"));
    assert.equal(await cache.get("s", "t2"), null);
    assert.ok(await cache.get("s", "t3"));
    assert.ok(await cache.get("s", "t4"));
  });

  it("evicts by total size and skips snapshots over the per-entry cap", async () => {
    const c = clock();
    const backend = createMemorySnapshotBackend();
    const cache = createSnapshotCache(
      backend,
      { maxEntries: 100, maxBytes: 2500, maxEntryBytes: 2000 },
      c.now,
    );
    await cache.put("s", "a", detail("a", 900), 1);
    c.tick();
    await cache.put("s", "b", detail("b", 900), 1);
    c.tick();
    await cache.put("s", "c", detail("c", 900), 1);
    const kept = (await backend.listMeta()).map((m) => m.threadId).sort();
    assert.deepEqual(kept, ["b", "c"]);
    const total = (await backend.listMeta()).reduce((sum, m) => sum + m.bytes, 0);
    assert.ok(total <= 2500);

    // Too large for one entry: not stored, and an older copy is dropped
    await cache.put("s", "c", detail("c", 5000), 2);
    assert.equal(await cache.get("s", "c"), null);
  });

  it("delete drops a thread in every scope; clear drops everything", async () => {
    const cache = createMemorySnapshotCache();
    await cache.put("s1", "t1", detail("t1"), 1);
    await cache.put("s2", "t1", detail("t1"), 1);
    await cache.put("s1", "t2", detail("t2"), 1);
    await cache.delete("t1");
    assert.equal(await cache.get("s1", "t1"), null);
    assert.equal(await cache.get("s2", "t1"), null);
    assert.ok(await cache.get("s1", "t2"));
    await cache.clear();
    assert.equal(await cache.get("s1", "t2"), null);
  });

  it("dropping a thread also drops what older versions saved under a short code (TON-360)", async () => {
    const backend = createMemorySnapshotBackend();
    const cache = createSnapshotCache(backend);
    for (const id of ["t1", "TH-12", "th-7", "t2"]) await cache.put("s", id, detail(id), 1);
    await cache.delete("t1");
    assert.deepEqual((await backend.listMeta()).map((m) => m.threadId), ["t2"]);
  });

  it("writes an unchanged snapshot once, and still counts it as used (TON-365)", async () => {
    const c = clock();
    const backend = createMemorySnapshotBackend();
    const written: string[] = [];
    const counting = { ...backend, write: (meta: SnapshotMeta, payload: string) => (written.push(meta.threadId), backend.write(meta, payload)) };
    const limits = { maxEntries: 2, maxBytes: 1e9, maxEntryBytes: 1e9 };
    await createSnapshotCache(counting, limits, c.now).put("s", "t1", detail("t1", 10), 1);
    c.tick();
    // After a reload: a new cache over the same disk.
    const cache = createSnapshotCache(counting, limits, c.now);
    await cache.put("s", "t2", detail("t2", 10), 1);
    c.tick();
    await cache.put("s", "t1", detail("t1", 10), 1);
    assert.deepEqual(written, ["t1", "t2"]);
    c.tick();
    // t1 was used last, so t2 is the one to go.
    await cache.put("s", "t3", detail("t3", 10), 1);
    assert.deepEqual((await backend.listMeta()).map((m) => m.threadId).sort(), ["t1", "t3"]);
  });

  it("writes a snapshot of the same length again when its text or its seq changed (TON-365)", async () => {
    const cache = createMemorySnapshotCache();
    const titled = (title: string) => ({ ...detail("t1"), thread: { ...detail("t1").thread, title } });
    await cache.put("s", "t1", titled("one"), 1);
    await cache.put("s", "t1", titled("two"), 1);
    assert.equal((await cache.get("s", "t1"))?.detail.thread.title, "two");
    await cache.put("s", "t1", titled("two"), 2);
    assert.equal((await cache.get("s", "t1"))?.latestSeq, 2);
  });

  it("a snapshot is still written when the stored one can't be read for the comparison (TON-365)", async () => {
    const backend = createMemorySnapshotBackend();
    let failing = false;
    const cache = createSnapshotCache({ ...backend, read: (key) => (failing ? Promise.reject(new Error("read aborted")) : backend.read(key)) });
    await cache.put("s", "t1", detail("t1", 10), 1);
    failing = true;
    await cache.put("s", "t1", detail("t1", 20), 2);
    failing = false;
    assert.equal((await cache.get("s", "t1"))?.latestSeq, 2);
  });

  it("a corrupt payload reads as a miss and is removed", async () => {
    const backend = createMemorySnapshotBackend();
    const cache = createSnapshotCache(backend);
    const meta: SnapshotMeta = {
      key: snapshotKey("s", "t1"),
      scope: "s",
      threadId: "t1",
      latestSeq: 1,
      savedAt: 1,
      usedAt: 1,
      bytes: 5,
    };
    await backend.write(meta, "{not json");
    assert.equal(await cache.get("s", "t1"), null);
    assert.equal((await backend.listMeta()).length, 0);
  });

  it("selectSnapshotEvictions keeps the most recent entries that fit", () => {
    const metas = [
      { key: "old", usedAt: 1, savedAt: 1, bytes: 10 },
      { key: "mid", usedAt: 2, savedAt: 2, bytes: 10 },
      { key: "new", usedAt: 3, savedAt: 3, bytes: 10 },
    ].map((m) => ({ ...m, scope: "s", threadId: m.key, latestSeq: 1 }));
    assert.deepEqual(
      selectSnapshotEvictions(metas, { maxEntries: 2, maxBytes: 1e9, maxEntryBytes: 1e9 }),
      ["old"],
    );
    assert.deepEqual(
      selectSnapshotEvictions(metas, { maxEntries: 10, maxBytes: 15, maxEntryBytes: 1e9 }),
      ["mid", "old"],
    );
  });
});
