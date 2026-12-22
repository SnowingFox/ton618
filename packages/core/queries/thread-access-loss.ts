import { notifyManager, type QueryClient } from "@tanstack/react-query";
import type { Thread } from "../protocol/targets";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { queryKeys } from "./query-key-factory";
import { discardThreadSnapshot } from "./thread-snapshots";

/** The server refused this person the thread: it is gone, or no longer theirs to see. */
export function isThreadRefusal(error: unknown): boolean {
  const status = (error as { status?: unknown } | null | undefined)?.status;
  return status === 403 || status === 404;
}

/**
 * The viewer may no longer see a thread (an id-only `thread.updated`), or it was deleted: nothing
 * of it stays on screen, and every thread query is read again (TON-360).
 *
 * A read that started before the notice can still answer with the thread. Refetching is not
 * enough: the query library reuses a first read that is still running. So each query is reset,
 * which cancels its read, and a new one starts. Lists keep their other rows meanwhile.
 */
export function forgetThread(client: QueryClient, threadId: string): void {
  useThreadStreamStore.getState().clearThread(threadId);
  discardThreadSnapshot(threadId);
  notifyManager.batch(() => {
    for (const query of client.getQueryCache().findAll({ queryKey: queryKeys.threads.all })) {
      const [, kind, id] = query.queryKey;
      if (id === threadId) {
        query.reset();
      } else if (kind === "list" || kind === "side") {
        const { data, dataUpdatedAt } = query.state;
        query.reset();
        if (!Array.isArray(data)) continue;
        const others = (data as Thread[]).filter((item) => item.id !== threadId);
        client.setQueryData(query.queryKey, others, { updatedAt: dataUpdatedAt });
      }
    }
    void client.invalidateQueries({ queryKey: queryKeys.threads.all });
    void client.invalidateQueries({ queryKey: queryKeys.captains.all });
    void client.invalidateQueries({ queryKey: queryKeys.fleet.summary() });
  });
}
