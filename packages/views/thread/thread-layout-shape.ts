import * as React from "react";
import {
  isWorkstream,
  queryKeys,
  useCore,
  type CaptainCard,
  type FleetSummary,
  type Thread,
  type ThreadStreamState,
  type WorkstreamCard,
} from "@ton618/core";

type CoreQueryClient = ReturnType<typeof useCore>["queryClient"];

/** The chat route a thread page is mounted at: `/captains/:id`, `/workstreams/:id`, legacy `/bots/:id`. */
export type ChatRouteKind = "captain" | "workstream" | "bot";

/**
 * How a thread page draws itself, decided from the first frame (TON-345): a captain is a chat
 * and a workstream is a team chat.
 * - The fresh thread detail (this session) always decides once it is here.
 * - `/threads/:id` draws the transcript look until the fresh detail says "captain" (a captain then
 *   redirects to its chat route). Stale captain data there only holds a neutral placeholder.
 * - A chat route draws the chat at once unless the best record we hold says the thread is
 *   ordinary; that contradiction also holds the neutral placeholder until the detail decides.
 * - Captain-only requests and the side panel's data wait for `confirmed` (same-session evidence);
 *   the chat skeleton and a matching snapshot's turns do not.
 */
export interface ThreadLayoutShape {
  threadId?: string;
  /** Captain chat presentation (and captain panel defaults and captain-only queries). */
  chat: boolean;
  /** A workstream (team captain). */
  workstream: boolean;
  /**
   * Stale or cached evidence contradicts the route: show a placeholder instead of painting cached
   * turns in a layout that may be wrong, and start no captain-only requests, until the detail lands.
   */
  pending: boolean;
  /**
   * This session confirmed the kind: the detail, a stream a server detail hydrated, or a loaded
   * list. A URL or a persisted snapshot alone draws the chat but never starts captain-only
   * requests (a stale link would only 404 them).
   */
  confirmed: boolean;
  /** Best record of the thread while its detail loads (session stream, list caches, snapshot). */
  known?: Thread;
}

/**
 * A record of the thread already in memory this session: the workstream, captain and fleet lists,
 * then any loaded thread list. Captain cards are full threads, so they carry title, avatar and kind.
 */
export function peekCachedThread(
  queryClient: CoreQueryClient,
  threadId: string,
): Thread | undefined {
  const workstreams = queryClient.getQueryData<WorkstreamCard[]>(queryKeys.workstreams.all);
  const ws = workstreams?.find((w) => w.id === threadId);
  if (ws) return ws;
  const captains = queryClient.getQueryData<CaptainCard[]>(queryKeys.captains.all);
  const captain = captains?.find((c) => c.id === threadId);
  if (captain) return captain;
  const fleet = queryClient.getQueryData<FleetSummary>(queryKeys.fleet.summary());
  const fleetCaptain = fleet?.captains.find((c) => c.id === threadId);
  if (fleetCaptain) return fleetCaptain;
  const lists = queryClient.getQueriesData<Thread[]>({
    queryKey: [...queryKeys.threads.all, "list"],
  });
  for (const [, list] of lists) {
    const hit = Array.isArray(list) ? list.find((t) => t?.id === threadId) : undefined;
    if (hit) return hit;
  }
  return undefined;
}

export function resolveThreadLayoutShape({
  threadId,
  thread,
  sessionThread,
  cached,
  snapshotThread,
  routeKind,
}: {
  threadId?: string;
  /** The fresh thread detail. */
  thread?: Thread;
  /** The thread record a server detail hydrated the stream with earlier this session. */
  sessionThread?: Thread;
  /** A record from this session's list caches. */
  cached?: Thread;
  /** The thread record of a persisted snapshot (an earlier session). */
  snapshotThread?: Thread;
  routeKind?: ChatRouteKind | null;
}): ThreadLayoutShape {
  if (thread) {
    const chat = Boolean(thread.isCaptain);
    return { threadId, chat, workstream: isWorkstream(thread), pending: false, confirmed: true, known: thread };
  }
  const fresh = sessionThread ?? cached;
  const known = fresh ?? snapshotThread;
  const confirmed = Boolean(fresh);
  if (!routeKind) {
    // `/threads/:id`: only the fresh detail draws a chat; a captain record here is unconfirmed.
    return { threadId, chat: false, workstream: false, pending: Boolean(known?.isCaptain), confirmed, known };
  }
  if (known && !known.isCaptain) {
    // A chat URL for a thread we know as ordinary (a stale link after a demotion): hold the
    // route's placeholder, paint no cached turns and start no captain requests, until the
    // detail redirects.
    const workstream = routeKind === "workstream";
    return { threadId, chat: false, workstream, pending: true, confirmed, known };
  }
  const workstream = known ? isWorkstream(known) : routeKind === "workstream";
  return { threadId, chat: true, workstream, pending: false, confirmed, known };
}

/** The layout shape of the thread on screen (see `ThreadLayoutShape`). */
export function useThreadLayoutShape(
  threadId: string | undefined,
  thread: Thread | undefined,
  stream: ThreadStreamState | undefined,
  routeKind: ChatRouteKind | null | undefined,
): ThreadLayoutShape {
  const { queryClient } = useCore();
  const own = stream && stream.threadId === threadId ? stream : undefined;
  const sessionThread = own && !own.hydratedFromSnapshot ? own.hydratedThread : undefined;
  const snapshotThread = own?.hydratedFromSnapshot ? own.hydratedThread : undefined;
  // Read on every render while nothing better is known: a list landing meanwhile is picked up.
  const cached =
    !thread && !sessionThread && threadId ? peekCachedThread(queryClient, threadId) : undefined;
  return React.useMemo(
    () =>
      resolveThreadLayoutShape({ threadId, thread, sessionThread, cached, snapshotThread, routeKind }),
    [threadId, thread, sessionThread, cached, snapshotThread, routeKind],
  );
}

