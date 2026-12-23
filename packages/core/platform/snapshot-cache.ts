import type { ThreadDetail } from "../protocol/targets";
import { isThreadCode } from "../protocol/thread-code";
import type { PlatformSnapshotCache, ThreadSnapshotRecord } from "./types";

/**
 * Persistent thread snapshots: the compact detail window `hydrate` consumes, so a
 * thread opened after a reload paints from disk before the network answers.
 *
 * The LRU bookkeeping lives here; storage is a small backend (IndexedDB in the
 * browser and in Electron, where it is a file under userData; memory in tests).
 */

export interface SnapshotMeta {
  key: string;
  scope: string;
  threadId: string;
  latestSeq: number;
  savedAt: number;
  usedAt: number;
  /** Serialized size in UTF-16 code units (an approximation of bytes on disk). */
  bytes: number;
}

export interface SnapshotBackend {
  listMeta(): Promise<SnapshotMeta[]>;
  read(key: string): Promise<{ meta: SnapshotMeta; payload: string } | null>;
  write(meta: SnapshotMeta, payload: string): Promise<void>;
  touch(meta: SnapshotMeta): Promise<void>;
  remove(keys: readonly string[]): Promise<void>;
  clear(): Promise<void>;
}

export interface SnapshotCacheLimits {
  /** Most snapshots kept (least recently used go first). */
  maxEntries: number;
  /** Total serialized size kept. */
  maxBytes: number;
  /** Larger snapshots are not stored at all, so one thread can't flush the rest. */
  maxEntryBytes: number;
}

export const DEFAULT_SNAPSHOT_CACHE_LIMITS: SnapshotCacheLimits = {
  maxEntries: 30,
  maxBytes: 50 * 1024 * 1024,
  maxEntryBytes: 12 * 1024 * 1024,
};

export function snapshotKey(scope: string, threadId: string): string {
  return `${scope}\u0000${threadId}`;
}

/** Keys to drop so the remaining snapshots fit `limits` (most recently used survive). */
export function selectSnapshotEvictions(
  metas: readonly SnapshotMeta[],
  limits: SnapshotCacheLimits,
): string[] {
  const byRecent = [...metas].sort((a, b) => b.usedAt - a.usedAt || b.savedAt - a.savedAt);
  const evict: string[] = [];
  let count = 0;
  let bytes = 0;
  for (const meta of byRecent) {
    if (count + 1 > limits.maxEntries || bytes + meta.bytes > limits.maxBytes) {
      evict.push(meta.key);
      continue;
    }
    count += 1;
    bytes += meta.bytes;
  }
  return evict;
}

export function createSnapshotCache(
  backend: SnapshotBackend,
  limits: SnapshotCacheLimits = DEFAULT_SNAPSHOT_CACHE_LIMITS,
  now: () => number = Date.now,
): PlatformSnapshotCache {
  // One operation at a time per tab keeps the LRU accounting consistent.
  let queue: Promise<unknown> = Promise.resolve();
  const run = <T>(op: () => Promise<T>): Promise<T> => {
    const next = queue.then(op, op);
    queue = next.catch(() => undefined);
    return next;
  };

  return {
    get(scope, threadId) {
      return run(async (): Promise<ThreadSnapshotRecord | null> => {
        const key = snapshotKey(scope, threadId);
        const hit = await backend.read(key);
        if (!hit) return null;
        let detail: ThreadDetail;
        try {
          detail = JSON.parse(hit.payload) as ThreadDetail;
        } catch {
          await backend.remove([key]);
          return null;
        }
        void backend.touch({ ...hit.meta, usedAt: now() }).catch(() => undefined);
        return {
          scope,
          threadId,
          latestSeq: hit.meta.latestSeq,
          savedAt: hit.meta.savedAt,
          detail,
        };
      });
    },

    put(scope, threadId, detail, latestSeq) {
      return run(async () => {
        const key = snapshotKey(scope, threadId);
        const payload = JSON.stringify(detail);
        if (payload.length > limits.maxEntryBytes) {
          await backend.remove([key]);
          return;
        }
        const at = now();
        // A copy that can't be read counts as changed: it is written again.
        const stored = await backend.read(key).catch(() => null);
        if (stored && stored.meta.latestSeq === latestSeq && stored.payload === payload) {
          // Opening a thread again saves it again. Only its place among the recent ones is new (TON-365).
          await backend.touch({ ...stored.meta, usedAt: at });
          return;
        }
        const meta: SnapshotMeta = {
          key,
          scope,
          threadId,
          latestSeq,
          savedAt: at,
          usedAt: at,
          bytes: payload.length,
        };
        await backend.write(meta, payload);
        const evict = selectSnapshotEvictions(await backend.listMeta(), limits);
        if (evict.length > 0) await backend.remove(evict);
      });
    },

    delete(threadId) {
      return run(async () => {
        const metas = await backend.listMeta();
        // Older versions also saved a thread under its short code. Nothing reads those any more, and
        // nothing says which thread they show, so they go with the first one that is dropped (TON-360).
        const keys = metas.filter((m) => m.threadId === threadId || isThreadCode(m.threadId)).map((m) => m.key);
        if (keys.length > 0) await backend.remove(keys);
      });
    },

    clear() {
      return run(() => backend.clear());
    },
  };
}

export function createMemorySnapshotBackend(): SnapshotBackend {
  const metas = new Map<string, SnapshotMeta>();
  const payloads = new Map<string, string>();
  return {
    async listMeta() {
      return [...metas.values()].map((m) => ({ ...m }));
    },
    async read(key) {
      const meta = metas.get(key);
      const payload = payloads.get(key);
      return meta && payload !== undefined ? { meta: { ...meta }, payload } : null;
    },
    async write(meta, payload) {
      metas.set(meta.key, { ...meta });
      payloads.set(meta.key, payload);
    },
    async touch(meta) {
      if (metas.has(meta.key)) metas.set(meta.key, { ...meta });
    },
    async remove(keys) {
      for (const key of keys) {
        metas.delete(key);
        payloads.delete(key);
      }
    },
    async clear() {
      metas.clear();
      payloads.clear();
    },
  };
}

export function createMemorySnapshotCache(
  limits?: SnapshotCacheLimits,
  now?: () => number,
): PlatformSnapshotCache {
  return createSnapshotCache(createMemorySnapshotBackend(), limits, now);
}

// ---------------------------------------------------------------------------
// IndexedDB backend (a tiny hand-written wrapper; no dependency)
// ---------------------------------------------------------------------------

const IDB_NAME = "ton618-thread-snapshots";
const IDB_VERSION = 1;
const META_STORE = "meta";
const PAYLOAD_STORE = "payload";

function promisify<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error("IndexedDB request failed"));
  });
}

function done(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error ?? new Error("IndexedDB transaction failed"));
    tx.onabort = () => reject(tx.error ?? new Error("IndexedDB transaction aborted"));
  });
}

export function createIndexedDbSnapshotBackend(
  factory: IDBFactory,
  name: string = IDB_NAME,
): SnapshotBackend {
  let dbPromise: Promise<IDBDatabase> | null = null;
  const open = (): Promise<IDBDatabase> => {
    if (dbPromise) return dbPromise;
    dbPromise = new Promise<IDBDatabase>((resolve, reject) => {
      const request = factory.open(name, IDB_VERSION);
      request.onupgradeneeded = () => {
        const db = request.result;
        if (!db.objectStoreNames.contains(META_STORE)) {
          db.createObjectStore(META_STORE, { keyPath: "key" });
        }
        if (!db.objectStoreNames.contains(PAYLOAD_STORE)) {
          db.createObjectStore(PAYLOAD_STORE);
        }
      };
      request.onsuccess = () => {
        const db = request.result;
        // Another tab upgrading the schema: let it, and reopen on next use.
        db.onversionchange = () => {
          db.close();
          dbPromise = null;
        };
        db.onclose = () => {
          dbPromise = null;
        };
        resolve(db);
      };
      request.onerror = () => reject(request.error ?? new Error("IndexedDB open failed"));
      request.onblocked = () => reject(new Error("IndexedDB open blocked"));
    });
    dbPromise.catch(() => {
      dbPromise = null;
    });
    return dbPromise;
  };

  return {
    async listMeta() {
      const db = await open();
      const tx = db.transaction(META_STORE, "readonly");
      return (await promisify(tx.objectStore(META_STORE).getAll())) as SnapshotMeta[];
    },
    async read(key) {
      const db = await open();
      const tx = db.transaction([META_STORE, PAYLOAD_STORE], "readonly");
      const [meta, payload] = await Promise.all([
        promisify(tx.objectStore(META_STORE).get(key)) as Promise<SnapshotMeta | undefined>,
        promisify(tx.objectStore(PAYLOAD_STORE).get(key)) as Promise<string | undefined>,
      ]);
      return meta && typeof payload === "string" ? { meta, payload } : null;
    },
    async write(meta, payload) {
      const db = await open();
      const tx = db.transaction([META_STORE, PAYLOAD_STORE], "readwrite");
      tx.objectStore(PAYLOAD_STORE).put(payload, meta.key);
      tx.objectStore(META_STORE).put(meta);
      await done(tx);
    },
    async touch(meta) {
      const db = await open();
      const tx = db.transaction(META_STORE, "readwrite");
      const store = tx.objectStore(META_STORE);
      const current = (await promisify(store.get(meta.key))) as SnapshotMeta | undefined;
      // Never resurrect a snapshot deleted while it was being read.
      if (current) store.put({ ...current, usedAt: meta.usedAt });
      await done(tx);
    },
    async remove(keys) {
      if (keys.length === 0) return;
      const db = await open();
      const tx = db.transaction([META_STORE, PAYLOAD_STORE], "readwrite");
      for (const key of keys) {
        tx.objectStore(META_STORE).delete(key);
        tx.objectStore(PAYLOAD_STORE).delete(key);
      }
      await done(tx);
    },
    async clear() {
      const db = await open();
      const tx = db.transaction([META_STORE, PAYLOAD_STORE], "readwrite");
      tx.objectStore(META_STORE).clear();
      tx.objectStore(PAYLOAD_STORE).clear();
      await done(tx);
    },
  };
}

/**
 * IndexedDB-backed snapshot cache for the web app and Electron renderer, or
 * undefined where IndexedDB is unavailable (SSR, tests, locked-down profiles).
 * Every failure degrades to "no snapshot"; the network path is unaffected.
 */
export function createIndexedDbSnapshotCache(
  limits?: SnapshotCacheLimits,
): PlatformSnapshotCache | undefined {
  let factory: IDBFactory | undefined;
  try {
    factory = typeof indexedDB !== "undefined" ? indexedDB : undefined;
  } catch {
    factory = undefined;
  }
  if (!factory) return undefined;
  const cache = createSnapshotCache(createIndexedDbSnapshotBackend(factory), limits);
  return {
    get: (scope, threadId) => cache.get(scope, threadId).catch(() => null),
    put: (scope, threadId, detail, latestSeq) =>
      cache.put(scope, threadId, detail, latestSeq).catch(() => undefined),
    delete: (threadId) => cache.delete(threadId).catch(() => undefined),
    clear: () => cache.clear().catch(() => undefined),
  };
}
