import { useCallback, useContext, useMemo, useSyncExternalStore } from "react";
import {
  QueryClientContext,
  type QueryCacheNotifyEvent,
  type QueryClient,
  type QueryKey,
} from "@tanstack/react-query";
import type { CaptainCard, FleetSummary, FleetThreadStatus } from "../protocol/fleet";
import type { Thread, ThreadDetail, ThreadStatus } from "../protocol/targets";
import { queryKeys } from "./keys";

type ThreadLike = Pick<Thread, "id" | "status">;

function statusInQueryData(data: unknown, threadId: string): ThreadStatus | undefined {
  if (!data || typeof data !== "object") return undefined;
  if (Array.isArray(data)) {
    for (const item of data as ThreadLike[]) {
      if (item?.id === threadId && item.status) return item.status;
    }
    return undefined;
  }
  const detail = data as Partial<ThreadDetail>;
  if (detail.thread && typeof detail.thread === "object" && "status" in detail.thread) {
    if (detail.thread.id !== threadId) return undefined;
    // A live turn on a thread whose saved status says idle is still working (e.g. it runs on
    // an older server generation draining after a hot reload).
    if (detail.liveActive && detail.thread.status === "idle") return "running";
    return detail.thread.status;
  }
  const fleet = data as Partial<FleetSummary>;
  if (Array.isArray(fleet.threads) || Array.isArray(fleet.captains)) {
    const row = (fleet.threads as FleetThreadStatus[] | undefined)?.find((t) => t.threadId === threadId);
    if (row) return row.liveActive && row.status === "idle" ? "running" : row.status;
    const captain = (fleet.captains as CaptainCard[] | undefined)?.find((c) => c.id === threadId);
    if (captain) return captain.status;
  }
  return undefined;
}

const LIVE_STATUS_ROOTS: ReadonlyArray<readonly unknown[]> = [
  queryKeys.threads.all,
  queryKeys.fleet.summary(),
  queryKeys.captains.all,
];

type LiveStatusThreadScope = string | ReadonlySet<string> | undefined;

/**
 * True when `queryKey` belongs to one of the caches `readThreadLiveStatus` inspects:
 * thread lists (`["threads", "list", ...]`, `["threads", "side", ...]`, `["threads"]`),
 * a matching thread detail (`["threads", "detail", id]`), `["fleet", "summary"]`, or
 * captain/crew lists (`["captains"]`, `["captains", id, "crew"]`).
 */
export function isLiveStatusQueryKey(
  queryKey: QueryKey,
  targetThreads?: LiveStatusThreadScope,
): boolean {
  const [root, second, third] = queryKey;
  if (root === "threads") {
    if (queryKey.length === 1) return true;
    if (second === "list" || second === "side") return true;
    if (second === "detail") {
      if (typeof targetThreads === "string") return third === targetThreads;
      if (targetThreads instanceof Set) {
        return typeof third === "string" && targetThreads.has(third);
      }
      return true;
    }
    return false;
  }
  if (root === "fleet") {
    return second === "summary";
  }
  if (root === "captains") {
    return queryKey.length === 1 || (queryKey.length === 3 && third === "crew");
  }
  return false;
}

/**
 * Filters `QueryCache.subscribe` events to only data-changing events on thread live-status
 * queries. Ignores observer lifecycle events (`observerAdded`, `observerRemoved`,
 * `observerResultsUpdated`, `observerOptionsUpdated`) and empty `added` events that fire
 * synchronously during React render, as well as non-data actions (`fetch`, `invalidate`,
 * `error`, `failed`, `pause`, `continue`) and unrelated query keys.
 */
export function isLiveStatusCacheEvent(
  event: QueryCacheNotifyEvent,
  targetThreads?: LiveStatusThreadScope,
): boolean {
  if (event.type === "updated") {
    if (event.action.type !== "success" && event.action.type !== "setState") {
      return false;
    }
  } else if (event.type === "added") {
    if (event.query.state.data === undefined) return false;
  } else if (event.type !== "removed") {
    return false;
  }
  return isLiveStatusQueryKey(event.query.queryKey, targetThreads);
}

function subscribeLiveStatusCache(
  client: QueryClient,
  onChange: () => void,
  targetThreads?: LiveStatusThreadScope,
): () => void {
  return client.getQueryCache().subscribe((event) => {
    if (isLiveStatusCacheEvent(event, targetThreads)) {
      onChange();
    }
  });
}

/**
 * A thread's status as the app knows it right now (TON-138): a chip in an old message or an
 * activity row must show the thread's current state, not the one saved when it was written.
 *
 * Looks the thread up in every cache the workspace socket keeps fresh (`thread.updated` patches
 * the detail and has the thread lists read again; the fleet summary polls; captain lists) and returns the status
 * from the most recently updated one. Undefined when no cache knows the thread.
 */
export function readThreadLiveStatus(
  client: QueryClient,
  threadId: string,
): ThreadStatus | undefined {
  if (!threadId) return undefined;
  let best: ThreadStatus | undefined;
  let bestAt = -1;
  const cache = client.getQueryCache();
  for (const root of LIVE_STATUS_ROOTS) {
    for (const query of cache.findAll({ queryKey: root })) {
      if (!isLiveStatusQueryKey(query.queryKey, threadId)) continue;
      const { data, dataUpdatedAt } = query.state;
      if (data === undefined || dataUpdatedAt < bestAt) continue;
      const status = statusInQueryData(data, threadId);
      if (status) {
        best = status;
        bestAt = dataUpdatedAt;
      }
    }
  }
  return best;
}

const noopSubscribe = () => () => undefined;

/**
 * Live status of a thread for glyphs and chips: the cached current status when any query knows
 * the thread, else `fallback` (the status carried on the reference). Re-renders only when that
 * one string changes, so long lists of chips stay cheap. Without a QueryClient (static renders)
 * it returns `fallback`.
 */
export function useThreadLiveStatus(
  threadId: string | undefined,
  fallback?: ThreadStatus,
): ThreadStatus | undefined {
  const client = useContext(QueryClientContext);
  const subscribe = useCallback(
    (onChange: () => void) =>
      client && threadId ? subscribeLiveStatusCache(client, onChange, threadId) : () => undefined,
    [client, threadId],
  );
  const read = useCallback(
    () => (client && threadId ? readThreadLiveStatus(client, threadId) : undefined),
    [client, threadId],
  );
  const live = useSyncExternalStore(client && threadId ? subscribe : noopSubscribe, read, read);
  return live ?? fallback;
}

/**
 * Live statuses of several threads, keyed by id (non-hook form of `useThreadLiveStatuses`).
 * Threads that no cache knows are left out.
 */
export function readThreadLiveStatuses(
  client: QueryClient | undefined,
  threadIds: readonly string[],
): Map<string, ThreadStatus> {
  const out = new Map<string, ThreadStatus>();
  if (!client) return out;
  for (const id of threadIds) {
    if (!id || out.has(id)) continue;
    const status = readThreadLiveStatus(client, id);
    if (status) out.set(id, status);
  }
  return out;
}

/**
 * Live statuses of several threads with one cache subscription (TON-151: the crew threads on a
 * flow's steps, so a whole run row reads them at once). Threads that no cache knows are left out,
 * so callers fall back to the status they carry. Re-renders only when one of the statuses changes.
 */
export function useThreadLiveStatuses(
  threadIds: readonly string[],
): ReadonlyMap<string, ThreadStatus> {
  const client = useContext(QueryClientContext);
  const key = threadIds.filter(Boolean).join("\n");
  const subscribe = useCallback(
    (onChange: () => void) => {
      if (!client || !key) return () => undefined;
      const scope = new Set(key.split("\n"));
      return subscribeLiveStatusCache(client, onChange, scope);
    },
    [client, key],
  );
  // A string snapshot compares by value, so unrelated cache traffic never re-renders the caller.
  const read = useCallback(() => {
    if (!client || !key) return "";
    let snapshot = "";
    for (const [id, status] of readThreadLiveStatuses(client, key.split("\n"))) {
      snapshot += `${id}\t${status}\n`;
    }
    return snapshot;
  }, [client, key]);
  const snapshot = useSyncExternalStore(client && key ? subscribe : noopSubscribe, read, read);
  return useMemo(() => {
    const statuses = new Map<string, ThreadStatus>();
    for (const line of snapshot.split("\n")) {
      const tab = line.indexOf("\t");
      if (tab > 0) statuses.set(line.slice(0, tab), line.slice(tab + 1) as ThreadStatus);
    }
    return statuses;
  }, [snapshot]);
}

/**
 * How many of `threads` are working right now by their live status (the saved status when no
 * cache knows one), skipping archived threads. Re-renders only when the count changes.
 */
export function useWorkingThreadCount(
  threads: readonly Pick<Thread, "id" | "status" | "archived">[] | undefined,
): number {
  const client = useContext(QueryClientContext);
  const activeIdKey = threads
    ? threads
        .filter((t) => !t.archived && Boolean(t.id))
        .map((t) => t.id)
        .join("\n")
    : "";
  const subscribe = useCallback(
    (onChange: () => void) => {
      if (!client || !activeIdKey) return () => undefined;
      const scope = new Set(activeIdKey.split("\n"));
      return subscribeLiveStatusCache(client, onChange, scope);
    },
    [client, activeIdKey],
  );
  const read = useCallback(
    () => countWorkingThreads(client, threads ?? []),
    [client, threads],
  );
  return useSyncExternalStore(client && activeIdKey ? subscribe : noopSubscribe, read, read);
}

/** Non-hook form of `useWorkingThreadCount`. */
export function countWorkingThreads(
  client: QueryClient | undefined,
  threads: readonly Pick<Thread, "id" | "status" | "archived">[],
): number {
  let n = 0;
  for (const t of threads) {
    if (t.archived) continue;
    const live = client ? readThreadLiveStatus(client, t.id) : undefined;
    if (isThreadStatusWorking(live ?? t.status)) n += 1;
  }
  return n;
}

/** A thread with this status is doing work: its glyph animates. */
export function isThreadStatusWorking(status: ThreadStatus | string | undefined): boolean {
  return status === "running";
}

/**
 * The socket's `hello` names the turn live on the thread right now (or none). True when the
 * cached detail disagrees: it shows no live turn while one runs (turn_started was missed, e.g.
 * across a hot reload, so nothing said "running"), shows one after it ended, or shows another
 * turn. The detail is then refetched (TON-138).
 */
export function helloDisagreesWithDetail(
  detail: Pick<ThreadDetail, "liveActive" | "activeTurnId"> | undefined,
  helloActiveTurnId: string | undefined,
): boolean {
  if (!detail) return false;
  const live = helloActiveTurnId?.trim() || "";
  if (Boolean(detail.liveActive) !== Boolean(live)) return true;
  return Boolean(live && detail.activeTurnId && detail.activeTurnId !== live);
}
