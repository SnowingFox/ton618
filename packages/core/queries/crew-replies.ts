import type { QueryClient } from "@tanstack/react-query";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import { useAuthMe } from "./github";

/**
 * A captain's reply to one of its crew threads (TON-349), resolved by the server with the
 * caller's CURRENT access to that crew (the captain's own record holds ids only).
 *
 * Access-scoped data (review v2 H1): the key carries the viewer, the text is never kept once
 * access may have changed, and it is never written to disk (thread snapshots persist thread
 * detail only, never these queries). `resetCrewReplies` drops every reply read when any
 * sharing, membership or deletion signal arrives, cancelling reads still in flight.
 */
export const CREW_REPLIES_ROOT = ["crew-replies"] as const;

export function crewReplyKey(viewer: string, captainId: string, callId: string) {
  return [...CREW_REPLIES_ROOT, viewer, captainId, callId] as const;
}

function crewReplyOptions(api: ReturnType<typeof useApi>, viewer: string, captainId: string, callId: string, enabled: boolean) {
  return {
    queryKey: crewReplyKey(viewer, captainId, callId),
    queryFn: ({ signal }: { signal: AbortSignal }) => api.getCrewReply(captainId, callId, signal),
    enabled: Boolean(enabled && captainId && callId && viewer),
    staleTime: 10_000,
    gcTime: 30_000,
    retry: false,
    // Pending delivery (the crew hasn't taken the steer yet): poll briefly until it lands (M8).
    refetchInterval: (q: { state: { data?: { pending?: boolean } } }) => (q.state.data?.pending ? 3_000 : false),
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
 * The record call ids whose reply is still pending delivery (M8): a reply only counts as an
 * answer once the crew took it. Unknown (loading, failed) is treated as delivered so the label
 * never flickers; private replies were delivered (the viewer just can't read them).
 */
export function usePendingCrewReplies(captainId: string | undefined, callIds: readonly string[]): ReadonlySet<string> {
  const api = useApi();
  const viewer = useViewerKey();
  const results = useQueries({
    queries: callIds.map((id) => crewReplyOptions(api, viewer, captainId ?? "", id, true)),
  });
  const pending = new Set<string>();
  results.forEach((r, i) => {
    if (r.data?.pending) pending.add(callIds[i]!);
  });
  return pending;
}

/**
 * Drops every cached crew reply (text and attachments) and cancels reads in flight: called on any
 * event that can change who may read a crew thread (sharing, membership, deletion, workstream
 * access). Mounted readers refetch through the access-checked endpoint.
 */
export function resetCrewReplies(client: QueryClient): void {
  void client.cancelQueries({ queryKey: CREW_REPLIES_ROOT });
  // Back to "no data" at once (never the old text), then mounted readers fetch again.
  void client.resetQueries({ queryKey: CREW_REPLIES_ROOT });
}

/**
 * Re-reads replies still waiting for delivery (M8) when any thread changes: a crew taking the
 * captain's steer updates the crew thread (thread.updated), which every captain page hears.
 * Delivered or private replies are left alone.
 */
export function refreshPendingCrewReplies(client: QueryClient): void {
  void client.invalidateQueries({
    queryKey: CREW_REPLIES_ROOT,
    predicate: (q) => Boolean((q.state.data as { pending?: boolean } | undefined)?.pending),
  });
}
