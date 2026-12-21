import type { Query, QueryClient } from "@tanstack/react-query";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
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

/** The crew id is in the key (known from the record before any read) so a reset finds first reads. */
export function crewReplyKey(viewer: string, captainId: string, crewId: string, callId: string) {
  return [...CREW_REPLIES_ROOT, viewer, captainId, crewId, callId] as const;
}

/**
 * Access generation per QueryClient (review v4 H1): bumped synchronously whenever an access
 * change is observed. A read tags itself with the generation it started under; a response that
 * crossed a change is thrown away and read again, so no answer from before the change is kept.
 */
const accessGenerations = new WeakMap<QueryClient, number>();
function accessGeneration(client: QueryClient): number {
  return accessGenerations.get(client) ?? 0;
}
function bumpAccessGeneration(client: QueryClient): void {
  accessGenerations.set(client, accessGeneration(client) + 1);
}

/** Reads one reply, discarding any response that crossed an access change (at most 3 tries). */
async function readCrewReply(client: QueryClient, api: ReturnType<typeof useApi>, captainId: string, callId: string, signal: AbortSignal): Promise<CrewReplyView> {
  for (let attempt = 0; attempt < 3; attempt++) {
    const generation = accessGeneration(client);
    const view = await api.getCrewReply(captainId, callId, signal);
    if (accessGeneration(client) === generation) return view;
  }
  // Access keeps changing: say nothing rather than risk a stale answer.
  return { threadId: "", via: "", status: "private", private: true };
}

/** The reply's status: the server's, else derived from older payloads; "unknown" until read. */
export function crewReplyStatus(view: CrewReplyView | undefined): "delivered" | "pending" | "cancelled" | "private" | "unknown" {
  if (!view) return "unknown";
  if (view.status === "delivered" || view.status === "pending" || view.status === "cancelled" || view.status === "private") return view.status;
  if (view.private) return "private";
  if (view.pending) return "pending";
  return "unknown";
}

function crewReplyOptions(client: QueryClient, api: ReturnType<typeof useApi>, viewer: string, captainId: string, crewId: string, callId: string, enabled: boolean) {
  return {
    queryKey: crewReplyKey(viewer, captainId, crewId, callId),
    queryFn: ({ signal }: { signal: AbortSignal }) => readCrewReply(client, api, captainId, callId, signal),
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

export function useCrewReply(captainId: string | undefined, crewId: string | undefined, callId: string | undefined, enabled = true) {
  const client = useQueryClient();
  const api = useApi();
  const viewer = useViewerKey();
  return useQuery(crewReplyOptions(client, api, viewer, captainId ?? "", crewId ?? "", callId ?? "", enabled));
}

/**
 * The record call ids that count as answers (review v3 M8): only a successful read whose status
 * is `delivered`, or `private` (delivered, just not readable by this viewer). Loading, failed,
 * pending and cancelled reads never count.
 */
export function useDeliveredCrewReplyIds(
  captainId: string | undefined,
  records: ReadonlyArray<{ callId: string; crewId?: string }>,
): ReadonlySet<string> {
  const client = useQueryClient();
  const api = useApi();
  const viewer = useViewerKey();
  const results = useQueries({
    queries: records.map((r) => crewReplyOptions(client, api, viewer, captainId ?? "", r.crewId ?? "", r.callId, true)),
  });
  const delivered = new Set<string>();
  results.forEach((r, i) => {
    const status = crewReplyStatus(r.data);
    if (r.status === "success" && (status === "delivered" || status === "private")) delivered.add(records[i]!.callId);
  });
  return delivered;
}

function replyQueryMatches(q: Query, threadId: string | undefined): boolean {
  if (!threadId) return true;
  const key = q.queryKey as readonly unknown[];
  const data = q.state.data as CrewReplyView | undefined;
  // The captain (key[2]) or the crew the reply went to (key[3], known before the first read).
  return key[2] === threadId || key[3] === threadId || data?.threadId === threadId;
}

/**
 * Drops cached crew replies (text and attachments) and cancels reads in flight on an event that
 * can change who may read a crew thread. Scoped to replies of `threadId` (as captain or as crew)
 * when given; everything otherwise. Mounted readers refetch through the access-checked endpoint.
 */
export function resetCrewReplies(client: QueryClient, threadId?: string): void {
  // First, synchronously: any read in flight now is from before this change (H1).
  bumpAccessGeneration(client);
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
      predicate: (q) => crewReplyStatus(q.state.data as CrewReplyView | undefined) === "pending" && (q.queryKey as readonly unknown[])[3] === crewId,
    },
    { cancelRefetch: false },
  );
}

const ACCESS_FIELDS = ["visibility", "editorUserIds", "captainId", "createdByUserId", "workspaceId", "archived"] as const;
type AccessSnapshot = Partial<Record<(typeof ACCESS_FIELDS)[number], unknown>>;

/** The last access fields seen per thread, also for threads no detail/list cache holds (M11). */
const accessBaselines = new WeakMap<QueryClient, Map<string, AccessSnapshot>>();

function pickAccess(t: Partial<Thread>): AccessSnapshot {
  const out: AccessSnapshot = {};
  for (const f of ACCESS_FIELDS) if (f in t) out[f] = t[f];
  return out;
}

/**
 * True when a thread snapshot changes who may read the thread, compared with what this client
 * last saw: its own baseline, else the detail or list cache. Ordinary snapshots during activity
 * repeat the same sharing fields and never reset replies (review v3/v4 M11). With nothing known
 * yet, the snapshot becomes the baseline and resets nothing: a viewer who LOSES access gets the
 * server's id-only notice, which always resets.
 */
export function threadAccessChanged(client: QueryClient, threadId: string, patch: Partial<Thread>): boolean {
  if (!ACCESS_FIELDS.some((f) => f in patch)) return false;
  let baselines = accessBaselines.get(client);
  if (!baselines) {
    baselines = new Map();
    accessBaselines.set(client, baselines);
  }
  const cached =
    client.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId))?.thread ??
    client
      .getQueriesData<Thread[]>({ queryKey: ["threads", "list"] })
      .flatMap(([, list]) => (Array.isArray(list) ? list : []))
      .find((t) => t.id === threadId);
  const known: AccessSnapshot | undefined = baselines.get(threadId) ?? (cached ? pickAccess(cached) : undefined);
  baselines.set(threadId, { ...(known ?? {}), ...pickAccess(patch) });
  if (!known) return false;
  return ACCESS_FIELDS.some((f) => f in patch && JSON.stringify(patch[f] ?? null) !== JSON.stringify(known[f] ?? null));
}
