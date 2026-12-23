import type { Query, QueryClient } from "@tanstack/react-query";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { CrewReplyView } from "../api/client-turns";
import type { Thread, ThreadDetail } from "../protocol/targets";
import { queryKeys } from "./query-key-factory";
import { useAuthMe } from "./github";
import { resetSharedRefs } from "./shared-refs";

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
 * Access generations per QueryClient (review v4 H1, scoped in v5 M13): bumped synchronously when
 * an access change is observed, per thread, or broadly when every reply is reset. A read tags
 * itself with its captain's and crew's generations; a response that crossed a change to either is
 * thrown away and read again. Changes to other threads never touch it. A reply whose crew isn't
 * known follows every change.
 */
interface AccessGenerations {
  total: number;
  broad: number;
  byThread: Map<string, number>;
}
const accessGenerations = new WeakMap<QueryClient, AccessGenerations>();
function generations(client: QueryClient): AccessGenerations {
  let g = accessGenerations.get(client);
  if (!g) {
    g = { total: 0, broad: 0, byThread: new Map() };
    accessGenerations.set(client, g);
  }
  return g;
}
function accessGeneration(client: QueryClient, captainId: string, crewId: string): string {
  const g = generations(client);
  if (!crewId) return `all:${g.total}`;
  return `${g.broad}:${g.byThread.get(captainId) ?? 0}:${g.byThread.get(crewId) ?? 0}`;
}
function bumpAccessGeneration(client: QueryClient, threadId?: string): void {
  const g = generations(client);
  g.total += 1;
  if (threadId) g.byThread.set(threadId, (g.byThread.get(threadId) ?? 0) + 1);
  else g.broad += 1;
}

/** Reads of one reply when responses keep crossing access changes: at most 4, backing off. */
const MAX_READS = 4;
const READ_BACKOFF_MS = 60;

function backoff(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) return reject(signal.reason);
    const onAbort = () => (clearTimeout(timer), reject(signal.reason));
    const timer = setTimeout(() => (signal.removeEventListener("abort", onAbort), resolve()), ms);
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

/**
 * Reads one reply. A response that crossed an access change to its captain or crew is thrown away
 * and read again. Nothing is ever made up (review v5 M13): if access keeps changing, the read fails
 * and the reply stays waiting (not answered, not private) until a later read.
 */
async function readCrewReply(client: QueryClient, api: ReturnType<typeof useApi>, captainId: string, crewId: string, callId: string, signal: AbortSignal): Promise<CrewReplyView> {
  for (let attempt = 0; attempt < MAX_READS; attempt++) {
    if (attempt > 0) await backoff(READ_BACKOFF_MS * 2 ** (attempt - 1), signal);
    const generation = accessGeneration(client, captainId, crewId);
    const view = await api.getCrewReply(captainId, callId, signal);
    if (accessGeneration(client, captainId, crewId) === generation) return view;
  }
  throw new Error("Access to the crew thread kept changing while reading the reply.");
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
    queryFn: ({ signal }: { signal: AbortSignal }) => readCrewReply(client, api, captainId, crewId, callId, signal),
    enabled: Boolean(enabled && captainId && callId && viewer),
    staleTime: 10_000,
    gcTime: 30_000,
    retry: false,
    // A pending delivery polls a bounded number of times; final states never poll (M10). A failed
    // read (a 503, or access that kept changing) retries on the same bounded schedule.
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
  // First, synchronously: any read of these replies in flight now is from before this change (H1).
  bumpAccessGeneration(client, threadId);
  resetSharedRefs(client, threadId);
  const filters = { queryKey: CREW_REPLIES_ROOT, predicate: (q: Query) => replyQueryMatches(q, threadId) };
  void client.cancelQueries(filters);
  void client.resetQueries(filters);
}

/**
 * Re-reads replies still waiting for delivery (M8) when the crew thread they went to changes
 * (it took the steer), and failed reads with no answer yet (v5 M13: still waiting, not answered).
 * Delivered, cancelled and private replies are left alone; a read already in flight is never
 * cancelled for it (M11).
 */
export function refreshPendingCrewReplies(client: QueryClient, crewId: string): void {
  void client.invalidateQueries(
    {
      queryKey: CREW_REPLIES_ROOT,
      predicate: (q) =>
        (q.queryKey as readonly unknown[])[3] === crewId &&
        (crewReplyStatus(q.state.data as CrewReplyView | undefined) === "pending" || (q.state.status === "error" && !q.state.data)),
    },
    { cancelRefetch: false },
  );
}

const ACCESS_FIELDS = ["visibility", "editorUserIds", "captainId", "createdByUserId", "workspaceId", "archived"] as const;
type AccessSnapshot = Partial<Record<(typeof ACCESS_FIELDS)[number], unknown>>;

/** The last access fields seen per thread, also for threads no detail/list cache holds (M11). */
const accessBaselines = new WeakMap<QueryClient, Map<string, AccessSnapshot>>();
function baselinesFor(client: QueryClient): Map<string, AccessSnapshot> {
  let baselines = accessBaselines.get(client);
  if (!baselines) {
    baselines = new Map();
    accessBaselines.set(client, baselines);
  }
  return baselines;
}

/** The baseline of a thread whose access an id-only notice left unknown (review v5 M14). */
const UNCERTAIN: AccessSnapshot = {};

/**
 * After an id-only notice (access lost, maybe given back later): the next snapshot of the thread
 * resets its replies even if it matches the last one seen, so a re-grant reads them again.
 */
export function markThreadAccessUncertain(client: QueryClient, threadId: string): void {
  baselinesFor(client).set(threadId, UNCERTAIN);
}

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
 * server's id-only notice, which always resets and makes the next snapshot reset too (M14).
 */
export function threadAccessChanged(client: QueryClient, threadId: string, patch: Partial<Thread>): boolean {
  if (!ACCESS_FIELDS.some((f) => f in patch)) return false;
  const baselines = baselinesFor(client);
  const cached =
    client.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId))?.thread ??
    client
      .getQueriesData<Thread[]>({ queryKey: ["threads", "list"] })
      .flatMap(([, list]) => (Array.isArray(list) ? list : []))
      .find((t) => t.id === threadId);
  const prior = baselines.get(threadId);
  const known: AccessSnapshot | undefined = prior ?? (cached ? pickAccess(cached) : undefined);
  baselines.set(threadId, { ...(known ?? {}), ...pickAccess(patch) });
  if (prior === UNCERTAIN) return true;
  if (!known) return false;
  return ACCESS_FIELDS.some((f) => f in patch && JSON.stringify(patch[f] ?? null) !== JSON.stringify(known[f] ?? null));
}
