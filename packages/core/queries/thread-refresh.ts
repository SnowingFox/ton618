import type { QueryClient } from "@tanstack/react-query";
import type { ListThreadsParams } from "../api/client";
import type { AuthMe } from "../protocol/auth";
import type { Thread } from "../protocol/targets";
import { queryKeys } from "./query-key-factory";
import { createRefreshScheduler } from "./refresh-scheduler";

const isCore = (kind: unknown): boolean => kind === undefined || kind === "list" || kind === "detail" || kind === "side";

/** Someone flipping a setting sends a change every few hundred ms: read at most this often. */
const THREAD_REFRESH_GAP_MS = 2_000;

/** Lists and details: quick database reads. */
const coreQueries = createRefreshScheduler((q) => q.queryKey[0] === "threads" && isCore(q.queryKey[1]), { minGapMs: THREAD_REFRESH_GAP_MS });
/** Pull requests, git and context: they can wait on GitHub or a device, and must not hold up the lists. */
const slowQueries = createRefreshScheduler((q) => q.queryKey[0] === "threads" && !isCore(q.queryKey[1]), { minGapMs: THREAD_REFRESH_GAP_MS });

/**
 * Refetch the thread queries (lists, open details, context, PRs) after a thread changed, once per
 * burst (TON-360). A page mounts three or four thread lists, and one change used to refetch all of
 * them twice: from the mutation and from its `thread.updated` event. Seven quick changes made 91
 * list requests. Write what is already known into the caches first (`patchThreadInLists`), so the
 * short wait never shows. An id-only event can mean lost access: use `refreshThreadsNow` for it.
 */
export function scheduleThreadRefresh(client: QueryClient): void {
  coreQueries.schedule(client);
  slowQueries.schedule(client);
}

/** Refetch every thread query right now, in place of any queued refresh. */
export function refreshThreadsNow(client: QueryClient): void {
  coreQueries.cancel(client);
  slowQueries.cancel(client);
  void client.invalidateQueries({ queryKey: queryKeys.threads.all });
}

/**
 * Show a changed thread in every cached list at once. A thread that was just archived leaves the
 * lists that only hold unarchived ones. Lists that don't hold the thread keep their identity.
 */
export function patchThreadInLists(client: QueryClient, threadId: string, patch: Partial<Thread>): void {
  for (const [key, list] of client.getQueriesData<Thread[]>({ queryKey: ["threads", "list"] })) {
    if (!Array.isArray(list) || !list.some((item) => item.id === threadId)) continue;
    const params = key[2] as ListThreadsParams | undefined;
    const gone = patch.archived === true && params?.archived === false;
    client.setQueryData<Thread[]>(
      key,
      gone
        ? list.filter((item) => item.id !== threadId)
        : list.map((item) => (item.id === threadId ? { ...item, ...patch } : item)),
    );
  }
}

/**
 * Show a new thread at the top of the cached lists it surely belongs to: unfiltered lists, and "my
 * threads" when the signed-in person created it. Any other filter waits for the refetch, so a
 * thread never shows for a moment in a list it does not belong to.
 */
export function addThreadToLists(client: QueryClient, thread: Thread): void {
  const me = client.getQueryData<AuthMe>(queryKeys.auth.me())?.userId;
  for (const [key, list] of client.getQueriesData<Thread[]>({ queryKey: ["threads", "list"] })) {
    if (!Array.isArray(list) || list.some((item) => item.id === thread.id)) continue;
    const { limit: _limit, archived, participant, participantRole: _role, ...filters } = (key[2] ?? {}) as ListThreadsParams;
    if (archived === "only" || Object.values(filters).some((value) => value !== undefined)) continue;
    if (participant !== undefined && !(participant === "me" && me !== undefined && thread.createdByUserId === me)) continue;
    client.setQueryData<Thread[]>(key, [thread, ...list]);
  }
}

/** Drop a deleted thread from every cached list. */
export function removeThreadFromLists(client: QueryClient, threadId: string): void {
  client.setQueriesData<Thread[]>({ queryKey: ["threads", "list"] }, (prev) =>
    Array.isArray(prev) && prev.some((item) => item.id === threadId) ? prev.filter((item) => item.id !== threadId) : prev,
  );
}
