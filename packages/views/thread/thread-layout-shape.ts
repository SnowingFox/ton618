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
 * and a workstream is a team chat. The thread detail decides once it is here; until then the
 * route says it (the chat routes redirect when it disagrees), else the best record in memory.
 */
export interface ThreadLayoutShape {
  threadId?: string;
  /** Captain chat presentation (and captain panel defaults). */
  chat: boolean;
  /** A workstream (team captain). */
  workstream: boolean;
  /** Best record of the thread while its detail loads: detail, then hydrated stream, then list caches. */
  known?: Thread;
}

/**
 * A record of the thread already in memory: the workstream, captain and fleet lists, then any
 * loaded thread list. Captain cards are full threads, so they carry title, avatar and kind.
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
  hydrated,
  cached,
  routeKind,
}: {
  threadId?: string;
  thread?: Thread;
  hydrated?: Thread;
  cached?: Thread;
  routeKind?: ChatRouteKind | null;
}): ThreadLayoutShape {
  if (thread) {
    return { threadId, chat: Boolean(thread.isCaptain), workstream: isWorkstream(thread), known: thread };
  }
  const known = hydrated ?? cached;
  if (routeKind === "workstream") return { threadId, chat: true, workstream: true, known };
  if (routeKind === "captain") return { threadId, chat: true, workstream: false, known };
  if (routeKind === "bot") return { threadId, chat: true, workstream: isWorkstream(known), known };
  return { threadId, chat: Boolean(known?.isCaptain), workstream: isWorkstream(known), known };
}

/** The layout shape of the thread on screen (see `ThreadLayoutShape`). */
export function useThreadLayoutShape(
  threadId: string | undefined,
  thread: Thread | undefined,
  stream: ThreadStreamState | undefined,
  routeKind: ChatRouteKind | null | undefined,
): ThreadLayoutShape {
  const { queryClient } = useCore();
  const hydrated = stream && stream.threadId === threadId ? stream.hydratedThread : undefined;
  // Read on every render while nothing better is known: a list landing meanwhile is picked up.
  const cached =
    !thread && !hydrated && threadId ? peekCachedThread(queryClient, threadId) : undefined;
  return React.useMemo(
    () => resolveThreadLayoutShape({ threadId, thread, hydrated, cached, routeKind }),
    [threadId, thread, hydrated, cached, routeKind],
  );
}
