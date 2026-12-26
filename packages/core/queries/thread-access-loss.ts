import { notifyManager, type Query, type QueryCache, type QueryClient } from "@tanstack/react-query";
import { useComposerStore } from "../stores/composer-store";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { isWorkspaceScopedQuery } from "./session-isolation";
import { isSharedFrom, SHARED_REFS_ROOT } from "./shared-refs-keys";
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

/** What is on screen takes the refusal without asking again; a read that is still running never arrives. */
function takeRefusal(cache: QueryCache, query: Query, error: unknown): void {
  if (query.getObserversCount() === 0) {
    cache.remove(query);
    return;
  }
  query.reset();
  query.setState({ status: "error", error: error as Error, errorUpdatedAt: Date.now(), errorUpdateCount: 1 });
}

/** `source` was refused as a whole: the cards that messages in other chats show of it close (TON-428). */
function closeSharedRefs(client: QueryClient, error: unknown, source: string): void {
  const cache = client.getQueryCache();
  for (const query of cache.findAll({ queryKey: SHARED_REFS_ROOT, predicate: (q) => isSharedFrom(q, source) })) takeRefusal(cache, query, error);
}

/** Whether a query can show something of `threadId`. Issues and shared cards have their own reset. */
function canShow(query: Query, threadId: string): boolean {
  const [root, kind, id] = query.queryKey;
  if (!isWorkspaceScopedQuery(query) || root === "issues" || root === "shared-refs") return false;
  // Another thread may name this one in its text; that text is its own.
  return root !== "threads" || kind === "list" || kind === "side" || id === threadId;
}

export function names(value: unknown, threadId: string): boolean {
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
export function forgetThread(client: QueryClient, threadId: string, refused?: Query<unknown, unknown>, where: (query: Query) => boolean = (query) => canShow(query, threadId)): void {
  dropKeptText(threadId);
  forgetAnswers(client, [threadId], refused, where, (query) => withoutThread(query, threadId));
  notifyManager.batch(() => {
    for (const query of client.getQueryCache().findAll({ predicate: isSum })) startAgain(client, query, () => true);
  });
}

/** Sums of turns, for the threads that the reader may open. They name people, models and costs but no threads, so nothing in them says that one is lost. */
const isSum = ({ queryKey: [root, kind] }: Query): boolean => root === "usage" || (root === "billing" && kind === "summary");

/** Drops an answer, also one that is on its way, and reads it again where it is on screen. `kept`: what stays of it until then. */
function startAgain(client: QueryClient, query: Query, hides: (before: unknown) => boolean, kept?: unknown): void {
  const { dataUpdatedAt } = query.state;
  query.reset();
  // While this one loads, a page can still show the answer of the range before: that copy is not in the cache.
  for (const page of query.observers) {
    const { isPlaceholderData, data: before } = page.getCurrentResult();
    if (isPlaceholderData && hides(before)) page.setOptions({ ...page.options, placeholderData: undefined });
  }
  if (kept !== undefined) client.setQueryData(query.queryKey, kept, { updatedAt: dataUpdatedAt });
  void client.invalidateQueries({ queryKey: query.queryKey, exact: true });
}

/**
 * The part of forgetThread in the query cache, for anything with an id. `source`, the read that said so, is left to the caller.
 * `keep`: what stays of an answer until it is read again.
 */
export function forgetAnswers(client: QueryClient, ids: readonly string[], source: Query<any, any, any, any> | undefined, where: (query: Query) => boolean, keep: (query: Query) => unknown = () => undefined): void {
  notifyManager.batch(() => {
    for (const query of client.getQueryCache().getAll()) {
      if (query.queryHash === source?.queryHash || !where(query)) continue;
      const { data, fetchStatus } = query.state;
      const shows = data !== undefined && ids.some((id) => query.queryKey.includes(id) || names(data, id));
      if (!shows && fetchStatus === "idle") continue;
      startAgain(client, query, (before) => ids.some((id) => names(before, id)), shows ? keep(query) : data);
    }
  });
}

/** The Cloud reads that name threads. */
export const CLOUD_NAMES: ReadonlySet<unknown> = new Set(["memory", "sandboxes", "sandbox", "events", "thread", "thread-usage", "sandbox-usage", "end-question", "shared-work", "admin-sandbox", "admin-sandboxes", "kept"]);

/**
 * A thread's detail was refused, for example because the notice was missed while the computer slept.
 * The query keeps its old answer beside the error, so it is dropped here, for every view at once.
 */
export function dropRefusedThread(client: QueryClient, error: unknown, query: Query<unknown, unknown>): void {
  const [root, kind, id] = query.queryKey;
  if (root !== "threads" || kind !== "detail" || typeof id !== "string" || !isThreadRefusal(error)) return;
  notifyManager.batch(() => closeSharedRefs(client, error, id));
  const shown = query.state.data !== undefined || id in useThreadStreamStore.getState().threads;
  query.setState({ data: undefined, dataUpdatedAt: 0 });
  if (shown) {
    forgetThread(client, id, query);
  } else {
    // Nothing of it on screen yet, but a copy on disk may be on its way there. A shared sandbox can name it beside the
    // thread it belongs to (TON-430), and that is where this read came from.
    forgetThread(client, id, query, ({ queryKey: [area, part] }) => area === "cloud" && CLOUD_NAMES.has(part));
  }
}

/** The server refused one file or message, not where it is from: it is gone, or can't be read as a file. */
function isAboutOneItem(error: unknown): boolean {
  const { message, code } = error as { message?: unknown; code?: unknown };
  return message === "drive entry not found" || message === "file not found" || message === "message not found" || code === "read_only_file" || code === "symlink_rejected";
}

/** The server refused this person a captain's Drive, memory or home files as a whole. */
export function isCaptainRefusal(error: unknown): boolean {
  return isThreadRefusal(error) && !isAboutOneItem(error);
}

/** What is read from a captain's home; its pull requests come from the Git host. */
const HOME_READS: ReadonlySet<unknown> = new Set(["files", "file", "soul", "memory"]);

/**
 * Whether `key` holds something out of the same store of the same captain: every list, search and file of
 * its Drive, its memory, or its home.
 */
function sameStore([root, captainId, kind]: readonly unknown[], key: readonly unknown[]): boolean {
  if (typeof captainId !== "string" || key[0] !== root || key[1] !== captainId) return false;
  if (root === "bots") return HOME_READS.has(kind) && HOME_READS.has(key[2]);
  return root === "drive" || root === "memory";
}

/**
 * One read of a captain's Drive, memory or home files was refused, so none of it is this person's to see any
 * more. Each list, search and file has an answer of its own, and the others would come back from memory as
 * soon as somebody clears the search or opens a file again. All of them go at once: what is on screen takes
 * the refusal, a read that is still running is cancelled, and nothing shows until the server gives it again.
 *
 * A card in another chat reads the same Drive, so a refusal of either closes both.
 */
export function dropRefusedCaptainStore(client: QueryClient, error: unknown, refusedKey: readonly unknown[]): void {
  if (!isCaptainRefusal(error)) return;
  const card = refusedKey[0] === SHARED_REFS_ROOT[0];
  const store = card ? ["drive", refusedKey[2]] : refusedKey;
  const cache = client.getQueryCache();
  notifyManager.batch(() => {
    for (const query of cache.findAll({ predicate: ({ queryKey }) => sameStore(store, queryKey) })) takeRefusal(cache, query, error);
    if (store[0] === "drive" && typeof store[1] === "string") closeSharedRefs(client, error, store[1]);
  });
}
