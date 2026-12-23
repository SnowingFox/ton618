import type { QueryClient } from "@tanstack/react-query";
import type { PlatformSnapshotCache } from "../platform/types";
import type { AuthMe } from "../protocol/auth";
import type { ThreadDetail } from "../protocol/targets";
import {
  createThreadSnapshotWriter,
  threadSnapshotScope,
  type ThreadSnapshotWriter,
} from "../stores/thread-snapshot";
import { threadReadGuard, useThreadStreamStore } from "../stores/thread-stream-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import { queryKeys } from "./keys";

/**
 * Glue between the persistent snapshot cache (platform), the stream store and the
 * query cache. `CoreProvider` binds one instance; everything here is a no-op while
 * none is bound (tests, platforms without a cache).
 */
interface SnapshotBinding {
  cache: PlatformSnapshotCache;
  writer: ThreadSnapshotWriter;
  apiBaseUrl: string;
  queryClient: QueryClient;
}

let binding: SnapshotBinding | null = null;

/** Scope of the signed-in identity, or null while unknown (nothing is cached then). */
export function currentThreadSnapshotScope(
  queryClient: QueryClient,
  apiBaseUrl: string,
): string | null {
  const me = queryClient.getQueryData<AuthMe>(queryKeys.auth.me());
  if (!me) return null;
  const workspaceId =
    useWorkspaceStore.getState().activeWorkspaceId ||
    me.activeWorkspaceId ||
    me.workspaceId ||
    null;
  return threadSnapshotScope(apiBaseUrl, me.userId, workspaceId);
}

export function bindThreadSnapshots(
  cache: PlatformSnapshotCache | undefined,
  queryClient: QueryClient,
  apiBaseUrl: string,
): () => void {
  if (!cache) return () => {};
  const writer = createThreadSnapshotWriter({
    cache,
    apiBaseUrl,
    getScope: () => currentThreadSnapshotScope(queryClient, apiBaseUrl),
    getState: (threadId) => useThreadStreamStore.getState().threads[threadId],
    getDetail: (threadId) =>
      queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId)),
  });
  const own: SnapshotBinding = { cache, writer, apiBaseUrl, queryClient };
  binding = own;
  return () => {
    writer.forgetAll();
    if (binding === own) binding = null;
  };
}

/** Persist the thread's current window soon (debounced, on idle). */
export function scheduleThreadSnapshot(threadId: string): void {
  binding?.writer.request(threadId);
}

/** The server changed history (rewind, edit) or the thread is gone: drop its snapshot. */
export function discardThreadSnapshot(threadId: string): void {
  binding?.writer.forget(threadId, true);
}

/** Sign-out / account switch: drop every snapshot. */
export function clearThreadSnapshots(): void {
  if (!binding) return;
  binding.writer.forgetAll();
  void binding.cache.clear();
}

/** After a reload the identity query may still be in flight; it is small and fast. */
const SCOPE_WAIT_MS = 1500;

function waitForScope(b: SnapshotBinding, timeoutMs: number): Promise<string | null> {
  const now = currentThreadSnapshotScope(b.queryClient, b.apiBaseUrl);
  if (now) return Promise.resolve(now);
  return new Promise((resolve) => {
    let settled = false;
    const finish = (scope: string | null) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      unsubscribe();
      resolve(scope);
    };
    const unsubscribe = b.queryClient.getQueryCache().subscribe(() => {
      const scope = currentThreadSnapshotScope(b.queryClient, b.apiBaseUrl);
      if (scope) finish(scope);
    });
    const timer = setTimeout(() => finish(null), timeoutMs);
  });
}

/**
 * Paint a thread with no in-memory state from its persisted snapshot. Resolves true
 * when a snapshot was applied. Never overwrites state that arrived meanwhile (a
 * network response or a prefetch), and never runs without a known identity.
 */
export async function hydrateThreadFromSnapshot(threadId: string): Promise<boolean> {
  const b = binding;
  if (!b || !threadId) return false;
  if (useThreadStreamStore.getState().threads[threadId]) return false;
  const stillTheirs = threadReadGuard(threadId);
  const scope = await waitForScope(b, SCOPE_WAIT_MS);
  if (!scope || binding !== b) return false;
  if (useThreadStreamStore.getState().threads[threadId]) return false;
  const record = await b.cache.get(scope, threadId);
  if (!record || binding !== b || !stillTheirs()) return false;
  // State landed while reading the disk (network detail, prefetch, WS): it wins.
  if (useThreadStreamStore.getState().threads[threadId]) return false;
  if (b.queryClient.getQueryData(queryKeys.threads.detail(threadId))) return false;
  if (currentThreadSnapshotScope(b.queryClient, b.apiBaseUrl) !== scope) return false;
  useThreadStreamStore.getState().hydrate(threadId, record.detail, { fromSnapshot: true });
  return true;
}
