import type { QueryClient } from "@tanstack/react-query";
import type { Thread, ThreadDetail } from "../protocol/targets";
import { queryKeys } from "./query-key-factory";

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
 * counts as a change even if it matches the last one seen, so a re-grant reads its shared cards again.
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
 * repeat the same sharing fields and are no change (review v3/v4 M11). With nothing known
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
