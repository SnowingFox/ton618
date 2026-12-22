import type { Query, QueryClient, QueryFunctionContext } from "@tanstack/react-query";
import type { Thread } from "../protocol/targets";
import { queryKeys } from "./query-key-factory";

/** The folder the server names for a thread. It is another question once the thread's own folder changes. */
export function threadFolderKey(
  thread: Pick<Thread, "id" | "targetId" | "projectId" | "cwd" | "worktreePath"> | undefined,
) {
  return [
    ...queryKeys.threads.git(thread?.id ?? ""),
    "folder",
    thread?.targetId,
    thread?.projectId,
    thread?.cwd,
    thread?.worktreePath,
  ] as const;
}

/** How often each folder was asked for again. A read during which this moves began before the change. */
const refreshes = new WeakMap<Query, number>();

/**
 * Ask again where threads work (TON-367): after "the device is offline" or "not on this device" the
 * open views show no folder, so the event that changes the answer has to bring it. Only mounted
 * queries run, and a running read is never cancelled: readThreadFolder reads once more after it.
 */
export function refreshThreadFolders(
  client: QueryClient,
  only: { threadId?: string; targetId?: string } = {},
): void {
  const filters = {
    predicate: ({ queryKey: key }: Query) =>
      key[0] === "threads" &&
      key[1] === "git" &&
      key[3] === "folder" &&
      (!only.threadId || key[2] === only.threadId) &&
      (!only.targetId || key[4] === only.targetId),
  };
  for (const query of client.getQueryCache().findAll(filters)) {
    refreshes.set(query, (refreshes.get(query) ?? 0) + 1);
  }
  void client.invalidateQueries(filters, { cancelRefetch: false });
}

/**
 * One read of a thread's folder. The query library drops an invalidation that arrives during the first
 * read, so the answer to a question asked before the change would stay. Such an answer, or error, is
 * discarded here and the folder is read again, once for all the changes during that read.
 */
export async function readThreadFolder<T>(
  { client, queryKey, signal }: Pick<QueryFunctionContext, "client" | "queryKey" | "signal">,
  read: (signal: AbortSignal) => Promise<T>,
): Promise<T> {
  const query = client.getQueryCache().find({ queryKey, exact: true });
  const asked = () => (query && refreshes.get(query)) ?? 0;
  for (;;) {
    const before = asked();
    try {
      const answer = await read(signal);
      if (asked() === before) return answer;
    } catch (error) {
      if (asked() === before || signal.aborted) throw error;
    }
  }
}
