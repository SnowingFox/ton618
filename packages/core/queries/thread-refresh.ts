import type { Query, QueryClient } from "@tanstack/react-query";
import type { ThreadDetail } from "../protocol/targets";

/** Changes this close together share one read. */
const REFRESH_DELAY_MS = 150;
/** Shortest time between two reads of the same query while changes keep coming. */
const REFRESH_GAP_MS = 1_000;

interface QueryRefresh {
  /** When this module last started a read of the query. */
  readAt: number;
  timer?: ReturnType<typeof setTimeout>;
  /** Stops waiting for a read that was already running. */
  stopWaiting?: () => void;
}

/** One person's refreshes in one workspace, dropped as a whole on sign-out or a workspace switch. */
interface RefreshSession {
  /** Weak: a query the cache dropped must not be kept alive from here. */
  byQuery: WeakMap<Query, QueryRefresh>;
  /** The refreshes with a timer or a wait to stop. */
  queued: Set<QueryRefresh>;
}

const sessions = new WeakMap<QueryClient, RefreshSession>();

function isAffected(query: Query, threadId: string | undefined): boolean {
  const [root, kind, id] = query.queryKey;
  if (root !== "threads") return false;
  // A pull request list covers the whole repository, so any thread can change it.
  if (kind === "list" || kind === "side" || kind === "prs") return true;
  if (threadId === undefined) return false;
  if (kind === "output") return false; // What a finished step printed doesn't change.
  // An open thread's sharing follows its parent, and its crew label its captain. Anybody else's
  // changes don't touch it: a captain's page would re-read its whole chat for every crew update.
  const thread = kind === "detail" ? (query.state.data as ThreadDetail | undefined)?.thread : undefined;
  return id === threadId || thread?.parentThreadId === threadId || thread?.captainId === threadId;
}

/**
 * A thread changed: read the thread lists, PR lists and that thread's own queries (detail, context) again,
 * once per burst (TON-360). List rows are never written by hand: which list a thread belongs to, and
 * which of its fields were cleared, only the server knows.
 *
 * Every query is on its own, so a slow or hanging read holds up no other. A running read is not
 * trusted to include the change: the query is read once more when it settles. Only the changed
 * thread's own detail stops it, because the change is drawn there already and an answer from before
 * it (its sharing, its title) would undo that.
 */
export function scheduleThreadRefresh(client: QueryClient, threadId?: string): void {
  let session = sessions.get(client);
  if (!session) sessions.set(client, (session = { byQuery: new WeakMap(), queued: new Set() }));
  for (const query of client.getQueryCache().getAll()) {
    if (!isAffected(query, threadId)) continue;
    const [, kind, id] = query.queryKey;
    if (kind === "detail" && id === threadId && query.state.data !== undefined) void query.cancel({ revert: true });
    query.invalidate();
    let refresh = session.byQuery.get(query);
    if (!refresh) session.byQuery.set(query, (refresh = { readAt: 0 }));
    // Already queued: that read starts later than this change.
    if (!session.queued.has(refresh)) queueRead(client, session, query, refresh, REFRESH_DELAY_MS);
  }
}

function queueRead(client: QueryClient, session: RefreshSession, query: Query, refresh: QueryRefresh, delayMs: number): void {
  const wait = Math.max(delayMs, refresh.readAt + REFRESH_GAP_MS - Date.now());
  session.queued.add(refresh);
  refresh.timer = setTimeout(() => {
    refresh.timer = undefined;
    const cache = client.getQueryCache();
    if (cache.get(query.queryHash) !== query) {
      session.queued.delete(refresh);
      return;
    }
    if (query.state.fetchStatus !== "idle") {
      const unsubscribe = cache.subscribe((event) => {
        if (event.query !== query || (event.type !== "removed" && query.state.fetchStatus !== "idle")) return;
        refresh.stopWaiting?.();
        if (event.type === "removed") session.queued.delete(refresh);
        else queueRead(client, session, query, refresh, 0);
      });
      refresh.stopWaiting = () => {
        refresh.stopWaiting = undefined;
        unsubscribe();
      };
      return;
    }
    session.queued.delete(refresh);
    refresh.readAt = Date.now();
    // Not on screen: it stays marked stale and is read when it is shown again.
    void client.invalidateQueries({ queryKey: query.queryKey, exact: true }, { cancelRefetch: false });
  }, wait);
}

/** Sign-out, another person signing in, or a workspace switch: nothing queued may run afterwards. */
export function dropThreadRefreshes(client: QueryClient): void {
  for (const refresh of sessions.get(client)?.queued ?? []) {
    clearTimeout(refresh.timer);
    refresh.stopWaiting?.();
  }
  sessions.delete(client);
}
