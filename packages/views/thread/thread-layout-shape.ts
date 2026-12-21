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
 * - Captain-only requests, the side panel's data and cached snapshot turns wait for `confirmed`
 *   (same-session evidence); the route-shaped chat skeleton does not.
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
   * list. A URL or a persisted snapshot alone draws the chat skeleton but never paints cached turns
   * or starts captain-only requests (a stale link would show the wrong layout and 404 them).
   */
  confirmed: boolean;
  /** Best record of the thread while its detail loads (session stream, list caches, snapshot). */
  known?: Thread;
}

/**
 * A record of the thread already in memory this session: the workstream, captain and fleet lists
 * and any loaded thread list. Captain cards are full threads, so they carry title, avatar and kind.
 * When several hold it, the most recently fetched wins (a fresh thread list that says "ordinary"
 * beats an older captain card after a demotion).
 */
export function peekCachedThread(
  queryClient: CoreQueryClient,
  threadId: string,
): Thread | undefined {
  const cache = queryClient.getQueryCache();
  const sources = [
    cache.find({ queryKey: queryKeys.workstreams.all, exact: true }),
    cache.find({ queryKey: queryKeys.captains.all, exact: true }),
    cache.find({ queryKey: queryKeys.fleet.summary(), exact: true }),
    ...cache.findAll({ queryKey: [...queryKeys.threads.all, "list"] }),
  ];
  let best: { thread: Thread; at: number } | undefined;
  for (const query of sources) {
    const data = query?.state.data as Thread[] | FleetSummary | undefined;
    const list = Array.isArray(data) ? data : data?.captains;
    const hit = Array.isArray(list) ? list.find((t) => t?.id === threadId) : undefined;
    const at = query?.state.dataUpdatedAt ?? 0;
    if (hit && (!best || at > best.at)) best = { thread: hit, at };
  }
  return best?.thread;
}

/**
 * `peekCachedThread`, subscribed to the query cache (TON-345 review v2): the first fresh list that
 * lands re-renders the page at once, instead of waiting for an unrelated render.
 */
function useCachedThreadRecord(
  queryClient: CoreQueryClient,
  threadId: string | undefined,
  active: boolean,
): Thread | undefined {
  const cache = queryClient.getQueryCache();
  const subscribe = React.useCallback(
    (onChange: () => void) => (active ? cache.subscribe(onChange) : () => {}),
    [cache, active],
  );
  const read = React.useCallback(
    () => (active && threadId ? peekCachedThread(queryClient, threadId) : undefined),
    [queryClient, threadId, active],
  );
  return React.useSyncExternalStore(subscribe, read, read);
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
  // Subscribed while nothing better is known: a list landing meanwhile flips the layout at once.
  const cached = useCachedThreadRecord(queryClient, threadId, Boolean(threadId && !thread && !sessionThread));
  return React.useMemo(
    () =>
      resolveThreadLayoutShape({ threadId, thread, sessionThread, cached, snapshotThread, routeKind }),
    [threadId, thread, sessionThread, cached, snapshotThread, routeKind],
  );
}

/** Captain mode for the panel and placeholders: the chat, or a chat route holding a contradiction. */
export function captainMode(shape: ThreadLayoutShape, routeKind: ChatRouteKind | null | undefined): boolean {
  return shape.chat || Boolean(routeKind && shape.pending);
}

/** What the conversation column shows: a placeholder (chat- or turn-shaped) or the turns in a layout. */
export type ConversationView = "chat-skeleton" | "turn-skeleton" | "chat-turns" | "plain-turns";

/**
 * Cached turns paint only in a layout this session confirmed: never while the kind is contradicted,
 * and a chat route holds its chat-shaped placeholder over snapshot turns until the first fresh list
 * or the detail answers (TON-345 review v2). The placeholder always keeps the route's shape.
 */
export function conversationView(
  shape: ThreadLayoutShape,
  routeKind: ChatRouteKind | null | undefined,
  hasTranscript: boolean,
): ConversationView {
  const unconfirmedChat = shape.chat && !shape.confirmed;
  if (!hasTranscript || shape.pending || unconfirmedChat) {
    return captainMode(shape, routeKind) ? "chat-skeleton" : "turn-skeleton";
  }
  return shape.chat ? "chat-turns" : "plain-turns";
}
