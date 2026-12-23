import { notifyManager, type Query, type QueryClient } from "@tanstack/react-query";
import { useComposerStore } from "../stores/composer-store";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { isWorkspaceScopedQuery } from "./session-isolation";
import { discardThreadSnapshot } from "./thread-snapshots";

/** The server refused this person the thread: it is gone, or no longer theirs to see. */
export function isThreadRefusal(error: unknown): boolean {
  const status = (error as { status?: unknown } | null | undefined)?.status;
  return status === 403 || status === 404;
}

/**
 * What this browser keeps of a thread outside the query cache: the conversation, its snapshot on
 * disk, and quotes of it in the composer and in queued messages. What the person wrote stays.
 */
function dropKeptText(threadId: string): void {
  useThreadStreamStore.getState().forgetThread(threadId);
  discardThreadSnapshot(threadId);
  useComposerStore.getState().clearReplyTo(threadId);
  const queues = useThreadInteractionStore.getState();
  if (queues.steerQueueByThread[threadId]?.some((item) => item.replyTo)) {
    queues.setSteerQueue(threadId, (items) => items.map((item) => ({ ...item, replyTo: undefined })));
  }
}

/** Whether a query can show something of `threadId`. Issues and crew replies have their own reset. */
function canShow(query: Query, threadId: string): boolean {
  const [root, kind, id] = query.queryKey;
  if (!isWorkspaceScopedQuery(query) || root === "issues" || root === "crew-replies" || root === "shared-refs") return false;
  // Another thread may name this one in its text; that text is its own.
  return root !== "threads" || kind === "list" || kind === "side" || id === threadId;
}

function names(value: unknown, threadId: string): boolean {
  if (value === threadId) return true;
  return typeof value === "object" && value !== null && Object.values(value).some((inner) => names(inner, threadId));
}

const otherRows = (rows: readonly unknown[], threadId: string) =>
  rows.filter((row) => {
    const { id, threadId: of } = (row ?? {}) as { id?: unknown; threadId?: unknown };
    return id !== threadId && of !== threadId;
  });

/** The rows of other threads in a thread, captain, workstream or fleet list; undefined for anything else. */
function withoutThread({ queryKey: [root, kind, id], state: { data } }: Query, threadId: string): unknown {
  if (kind === threadId || id === threadId) return undefined;
  if (Array.isArray(data)) return ["threads", "captains", "workstreams"].includes(String(root)) ? otherRows(data, threadId) : undefined;
  if (root !== "fleet" || !data) return undefined;
  return Object.fromEntries(Object.entries(data).map(([key, value]) => [key, Array.isArray(value) ? otherRows(value, threadId) : value]));
}

/**
 * The viewer may no longer see a thread (an id-only `thread.updated`), or it was deleted: nothing of
 * it stays on screen, in memory or on disk, and whatever showed it is read again (TON-360).
 *
 * A read that started before can still answer with the thread. Refetching is not enough, because the
 * query library reuses a first read that is still running: a reset cancels it and starts a new one.
 */
export function forgetThread(client: QueryClient, threadId: string, refused?: Query<unknown, unknown>): void {
  dropKeptText(threadId);
  notifyManager.batch(() => {
    for (const query of client.getQueryCache().getAll()) {
      if (query.queryHash === refused?.queryHash || !canShow(query, threadId)) continue;
      const { data, dataUpdatedAt, fetchStatus } = query.state;
      const shows = data !== undefined && (query.queryKey.includes(threadId) || names(data, threadId));
      if (!shows && fetchStatus === "idle") continue;
      const kept = shows ? withoutThread(query, threadId) : data;
      query.reset();
      if (kept !== undefined) client.setQueryData(query.queryKey, kept, { updatedAt: dataUpdatedAt });
      void client.invalidateQueries({ queryKey: query.queryKey, exact: true });
    }
  });
}

/**
 * A thread's detail was refused, for example because the notice was missed while the computer slept.
 * The query keeps its old answer beside the error, so it is dropped here, for every view at once.
 */
export function dropRefusedThread(client: QueryClient, error: unknown, query: Query<unknown, unknown>): void {
  const [root, kind, id] = query.queryKey;
  if (root !== "threads" || kind !== "detail" || typeof id !== "string" || !isThreadRefusal(error)) return;
  const shown = query.state.data !== undefined || id in useThreadStreamStore.getState().threads;
  query.setState({ data: undefined, dataUpdatedAt: 0 });
  if (shown) {
    forgetThread(client, id, query);
  } else {
    // Nothing on screen yet, but a copy on disk may be on its way there.
    dropKeptText(id);
  }
}
