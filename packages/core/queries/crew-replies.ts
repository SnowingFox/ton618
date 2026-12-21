import type { Query, QueryClient } from "@tanstack/react-query";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { CrewReplyView } from "../api/client-turns";
import type { Thread, ThreadDetail } from "../protocol/targets";
import { queryKeys } from "./query-key-factory";
import { useAuthMe } from "./github";

/**
 * A captain's reply to one of its crew threads (TON-349), resolved by the server with the
 * caller's CURRENT access to that crew (the captain's own record holds ids only).
 *
 * Access-scoped data (review v2 H1): the key carries the viewer, the text is never kept once
 * access may have changed, and it is never written to disk (thread snapshots persist thread
 * detail only, never these queries).
 */
export const CREW_REPLIES_ROOT = ["crew-replies"] as const;

/** Polling for a pending delivery: every 3 s, at most this many reads, then events only (M10). */
const PENDING_POLL_MS = 3_000;
const MAX_PENDING_POLLS = 10;

export function crewReplyKey(viewer: string, captainId: string, callId: string) {
  return [...CREW_REPLIES_ROOT, viewer, captainId, callId] as const;
}

/** The reply's status: the server's, else derived from older payloads; "unknown" until read. */
export function crewReplyStatus(view: CrewReplyView | undefined): "delivered" | "pending" | "cancelled" | "private" | "unknown" {
  if (!view) return "unknown";
  if (view.status === "delivered" || view.status === "pending" || view.status === "cancelled" || view.status === "private") return view.status;
  if (view.private) return "private";
  if (view.pending) return "pending";
  return "unknown";
}

function crewReplyOptions(api: ReturnType<typeof useApi>, viewer: string, captainId: string, callId: string, enabled: boolean) {
  return {
    queryKey: crewReplyKey(viewer, captainId, callId),
    queryFn: ({ signal }: { signal: AbortSignal }) => api.getCrewReply(captainId, callId, signal),
    enabled: Boolean(enabled && captainId && callId && viewer),
    staleTime: 10_000,
    gcTime: 30_000,
    retry: false,
    // A pending delivery polls a bounded number of times; final states never poll (M10). An
    // error (e.g. 503) retries on the same bounded schedule.
    refetchInterval: (q: Query<CrewReplyView>) => {
      const status = crewReplyStatus(q.state.data);
      const waiting = status === "pending" || (q.state.status === "error" && !q.state.data);
      return waiting && q.state.dataUpdateCount + q.state.errorUpdateCount < MAX_PENDING_POLLS ? PENDING_POLL_MS : false;
    },
  };
}

function useViewerKey(): string {
  const me = useAuthMe({ staleTime: 60_000 });
  return me.data?.userId ?? me.data?.kind ?? "";
}

export function useCrewReply(captainId: string | undefined, callId: string | undefined, enabled = true) {
  const api = useApi();
  const viewer = useViewerKey();
  return useQuery(crewReplyOptions(api, viewer, captainId ?? "", callId ?? "", enabled));
}

/**
 * The record call ids that count as answers (review v3 M8): only a successful read whose status
 * is `delivered`, or `private` (delivered, just not readable by this viewer). Loading, failed,
 * pending and cancelled reads never count.
 */
export function useDeliveredCrewReplyIds(captainId: string | undefined, callIds: readonly string[]): ReadonlySet<string> {
  const api = useApi();
  const viewer = useViewerKey();
  const results = useQueries({
    queries: callIds.map((id) => crewReplyOptions(api, viewer, captainId ?? "", id, true)),
  });
  const delivered = new Set<string>();
  results.forEach((r, i) => {
    const status = crewReplyStatus(r.data);
    if (r.status === "success" && (status === "delivered" || status === "private")) delivered.add(callIds[i]!);
  });
  return delivered;
}

function replyQueryMatches(q: Query, threadId: string | undefined): boolean {
  if (!threadId) return true;
  const key = q.queryKey as readonly unknown[];
  const data = q.state.data as CrewReplyView | undefined;
  // The captain (key[2]) or the crew the reply went to.
  return key[2] === threadId || data?.threadId === threadId;
}

/**
 * Drops cached crew replies (text and attachments) and cancels reads in flight on an event that
 * can change who may read a crew thread. Scoped to replies of `threadId` (as captain or as crew)
 * when given; everything otherwise. Mounted readers refetch through the access-checked endpoint.
 */
export function resetCrewReplies(client: QueryClient, threadId?: string): void {
  const filters = { queryKey: CREW_REPLIES_ROOT, predicate: (q: Query) => replyQueryMatches(q, threadId) };
  void client.cancelQueries(filters);
  void client.resetQueries(filters);
}

/**
 * Re-reads replies still waiting for delivery (M8) when the crew thread they went to changes
 * (it took the steer). Delivered, cancelled and private replies are left alone; a read already
 * in flight is never cancelled for it (M11).
 */
export function refreshPendingCrewReplies(client: QueryClient, crewId: string): void {
  void client.invalidateQueries(
    {
      queryKey: CREW_REPLIES_ROOT,
      predicate: (q) => crewReplyStatus(q.state.data as CrewReplyView | undefined) === "pending" && (q.state.data as CrewReplyView).threadId === crewId,
    },
    { cancelRefetch: false },
  );
}

const ACCESS_FIELDS = ["visibility", "editorUserIds", "captainId", "createdByUserId", "workspaceId", "archived"] as const;

/**
 * True when a thread snapshot changes who may read the thread, compared with what this client
 * last saw (detail or list cache). Ordinary snapshots during activity repeat the same sharing
 * fields and never reset replies (review v3 M11). An unknown thread counts as a change.
 */
export function threadAccessChanged(client: QueryClient, threadId: string, patch: Partial<Thread>): boolean {
  const known =
    client.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId))?.thread ??
    client
      .getQueriesData<Thread[]>({ queryKey: ["threads", "list"] })
      .flatMap(([, list]) => (Array.isArray(list) ? list : []))
      .find((t) => t.id === threadId);
  const touches = ACCESS_FIELDS.some((f) => f in patch);
  if (!touches) return false;
  if (!known) return true;
  return ACCESS_FIELDS.some((f) => f in patch && JSON.stringify(patch[f] ?? null) !== JSON.stringify(known[f] ?? null));
}
