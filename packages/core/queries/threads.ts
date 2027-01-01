import type { UndeliveredMessages } from "../protocol/undelivered-messages";
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
} from "@tanstack/react-query";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type {
  CreateSideThreadInput,
  CreateThreadInput,
  GetThreadOptions,
  ListThreadsParams,
  SetThreadWorktreeInput,
  UpdateThreadInput,
} from "../api/client";
import { noteOwnTurn } from "../ads/own-turns";
import { detailWithThread } from "./only-viewer-cache";
import { signedInUserId } from "./signed-in-user";
import {
  useApi,
} from "../platform/context";
import {
  createHoverIntent,
  type HoverIntent,
} from "./hover-intent";
import {
  useAuthMe,
} from "./github";
import {
  threadAccess,
  type ThreadAccess,
} from "./thread-access";
import type {
  CaptainCard,
  ThreadContextUsage,
} from "../protocol/fleet";
import type {
  Thread,
  ThreadDetail,
  ThreadGitInfo,
  ThreadPullRequestsResponse,
  ThreadWorktreeResult,
} from "../protocol/targets";
import type { DeletionChoice } from "../api/disks-in-use";
import { FIRST_MESSAGE_UNCONFIRMED, firstMessageStored } from "../protocol/first-message";
import {
  shouldHydrateFromServer,
} from "../stores/thread-snapshot";
import {
  threadReadGuard,
  useThreadStreamStore,
} from "../stores/thread-stream-store";
import {
  queryKeys,
} from "./keys";
import {
  discardThreadSnapshot,
  scheduleThreadSnapshot,
} from "./thread-snapshots";
import {
  type QueryOptionOverrides,
  combineEnabled,
} from "./query-options";
import {
  seedThreadDetailReactions,
  seedThreadHistoryReactions,
} from "./reactions";
import { readWithNewestQueue } from "./thread-queue-during-read";
import { refreshLocalWork } from "./project-local-work";
import { scheduleThreadRefresh } from "./thread-refresh";

export function useThreads(
  params?: ListThreadsParams,
  options?: QueryOptionOverrides<
    Thread[],
    ReturnType<typeof queryKeys.threads.list>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.threads.list(params),
    queryFn: ({ signal }) => api.listThreads(params, signal),
  });
}

/**
 * Turns fetched when a thread opens and per "load earlier turns" page. Kept small: one
 * big turn can carry megabytes of tool output and subagent steps.
 */
export const DEFAULT_THREAD_WINDOW_TURNS = 6;

export type UseThreadOptions = QueryOptionOverrides<ThreadDetail, QueryKey> &
  GetThreadOptions;

export function useThread(
  id: string | undefined,
  options?: UseThreadOptions,
) {
  const api = useApi();
  const queryClient = useQueryClient();
  const { limitTurns, compactAttachments, ...queryOptions } = options ?? {};
  const effectiveLimit =
    limitTurns !== undefined ? limitTurns : DEFAULT_THREAD_WINDOW_TURNS;
  const effectiveCompact = compactAttachments ?? true;
  // Use a distinct query key when a caller requests a custom window (e.g. hover preview
  // with limitTurns: 4) so it never overwrites the main thread detail cache.
  const isCustomWindow =
    limitTurns !== undefined && limitTurns !== DEFAULT_THREAD_WINDOW_TURNS;
  const queryKey: QueryKey = isCustomWindow
    ? ([...queryKeys.threads.detail(id ?? ""), "window", effectiveLimit] as const)
    : queryKeys.threads.detail(id ?? "");

  return useQuery({
    refetchOnWindowFocus: false,
    staleTime: 5_000,
    ...queryOptions,
    queryKey,
    queryFn: async ({ signal }) => {
      const fetchedAt = Date.now();
      const detail = await readWithNewestQueue(queryClient, id!, () =>
        api.getThread(id!, signal, {
          limitTurns: effectiveLimit,
          compactAttachments: effectiveCompact,
          shortOutput: true,
        }),
      );
      seedThreadDetailReactions(queryClient, id!, detail, fetchedAt);
      return detail;
    },
    enabled: combineEnabled(Boolean(id), queryOptions.enabled),
  });
}

/** Prefetch a thread's detail and hydrate its stream store on hover so switching feels instant. */
export function usePrefetchThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useCallback(
    (threadId: string) => {
      if (!threadId) return;
      void queryClient
        .prefetchQuery({
          queryKey: queryKeys.threads.detail(threadId),
          queryFn: async ({ signal }) => {
            const fetchedAt = Date.now();
            const detail = await readWithNewestQueue(queryClient, threadId, () =>
              api.getThread(threadId, signal, {
                limitTurns: DEFAULT_THREAD_WINDOW_TURNS,
                compactAttachments: true,
                shortOutput: true,
              }),
            );
            seedThreadDetailReactions(queryClient, threadId, detail, fetchedAt);
            return detail;
          },
          staleTime: 10_000,
        })
        .then(() => {
          const detail = queryClient.getQueryData<ThreadDetail>(
            queryKeys.threads.detail(threadId),
          );
          if (!detail) return;
          const current = useThreadStreamStore.getState().threads[threadId];
          if (shouldHydrateFromServer(current, detail)) {
            useThreadStreamStore.getState().hydrate(threadId, detail);
            scheduleThreadSnapshot(threadId);
          }
        })
        .catch(() => {});
    },
    [api, queryClient],
  );
}

export interface PrefetchThreadOnHover {
  /** Pointer entered / focus reached a thread row. */
  start: (threadId: string) => void;
  /** Pointer left / focus left the row. */
  cancel: (threadId?: string) => void;
}

/**
 * Hover-intent prefetch: the thread detail is only fetched once the pointer rests on a
 * row for `PREFETCH_HOVER_INTENT_MS`, so sweeping over the sidebar fetches nothing.
 */
export function usePrefetchThreadOnHover(): PrefetchThreadOnHover {
  const prefetch = usePrefetchThread();
  const prefetchRef = useRef(prefetch);
  prefetchRef.current = prefetch;
  const intentRef = useRef<HoverIntent | null>(null);
  if (intentRef.current === null) {
    intentRef.current = createHoverIntent((threadId) => prefetchRef.current(threadId));
  }
  useEffect(() => () => intentRef.current?.cancel(), []);
  return useMemo(
    () => ({
      start: (threadId: string) => intentRef.current?.enter(threadId),
      cancel: (threadId?: string) => intentRef.current?.leave(threadId),
    }),
    [],
  );
}

/** The server's cap on turns per history request. */
export const MAX_HISTORY_PAGE_TURNS = 50;

/**
 * Turns to ask for in one history request. Paging up asks for one page; a jump to an older
 * turn asks for every page down to the one holding it in a single request (TON-152), capped
 * at the server's limit.
 */
export function historyPageLimit(
  beforeTurnIndex: number,
  pageSize: number,
  untilTurnIndex?: number,
): number {
  if (untilTurnIndex === undefined || untilTurnIndex >= beforeTurnIndex) return pageSize;
  const pages = Math.ceil((beforeTurnIndex - untilTurnIndex) / pageSize);
  return Math.min(MAX_HISTORY_PAGE_TURNS, Math.max(pageSize, pages * pageSize));
}

export interface LoadEarlierOptions {
  /** Load down to (and including) the page holding this turn index. */
  untilTurnIndex?: number;
}

export interface UseLoadEarlierTurnsResult {
  loadEarlier: (options?: LoadEarlierOptions) => Promise<boolean>;
  loadingEarlier: boolean;
  hasMoreTurns: boolean;
  totalTurns: number;
}

/**
 * Fetches older turns/blocks for a paginated thread (`beforeTurnIndex`) and prepends
 * them into `useThreadStreamStore`, guarding against duplicate in-flight fetches.
 */
export function useLoadEarlierTurns(
  threadId: string | undefined,
  pageSize = DEFAULT_THREAD_WINDOW_TURNS,
): UseLoadEarlierTurnsResult {
  const api = useApi();
  const queryClient = useQueryClient();
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  const inFlightIdsRef = useRef<Set<string>>(new Set());
  const activeThreadIdRef = useRef<string | undefined>(threadId);
  activeThreadIdRef.current = threadId;

  const hasMoreTurns = useThreadStreamStore((state) =>
    threadId ? Boolean(state.threads[threadId]?.hasMoreTurns) : false,
  );
  const totalTurns = useThreadStreamStore((state) =>
    threadId ? (state.threads[threadId]?.totalTurns ?? 0) : 0,
  );

  // Sync loading indicator to whether the newly active thread has an in-flight fetch.
  useEffect(() => {
    setLoadingEarlier(Boolean(threadId && inFlightIdsRef.current.has(threadId)));
  }, [threadId]);

  const loadEarlier = useCallback(async (options?: LoadEarlierOptions): Promise<boolean> => {
    if (!threadId) return false;
    if (inFlightIdsRef.current.has(threadId)) return false;
    const stream = useThreadStreamStore.getState().threads[threadId];
    // Snapshot state is replaced wholesale by the server detail; page onto that instead.
    if (!stream || !stream.hasMoreTurns || stream.hydratedFromSnapshot) return false;
    const beforeTurnIndex =
      stream.oldestTurnIndex ??
      stream.turnsById[stream.turnOrder[0] ?? ""]?.turnIndex ??
      null;
    if (beforeTurnIndex === null || beforeTurnIndex <= 1) {
      return false;
    }

    inFlightIdsRef.current.add(threadId);
    setLoadingEarlier(true);
    const stillTheirs = threadReadGuard(threadId);
    try {
      const fetchedAt = Date.now();
      const page = await api.getThreadHistory(threadId, {
        beforeTurnIndex,
        limit: historyPageLimit(beforeTurnIndex, pageSize, options?.untilTurnIndex),
        compactAttachments: true,
        shortOutput: true,
      });
      if (!stillTheirs()) return false;
      seedThreadHistoryReactions(queryClient, threadId, page, fetchedAt);
      useThreadStreamStore.getState().prependHistory(threadId, page);
      return page.turns.length > 0;
    } catch {
      return false;
    } finally {
      inFlightIdsRef.current.delete(threadId);
      if (activeThreadIdRef.current === threadId) {
        setLoadingEarlier(false);
      }
    }
  }, [api, queryClient, threadId, pageSize]);

  return {
    loadEarlier,
    loadingEarlier,
    hasMoreTurns,
    totalTurns,
  };
}

export function useThreadGit(
  threadId: string | undefined,
  options?: QueryOptionOverrides<
    ThreadGitInfo,
    ReturnType<typeof queryKeys.threads.git>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    ...options,
    queryKey: queryKeys.threads.git(threadId ?? ""),
    queryFn: ({ signal }) => api.getThreadGit(threadId!, signal),
    enabled: combineEnabled(Boolean(threadId), options?.enabled),
  });
}

export function useThreadPRs(
  threadId: string | undefined,
  options?: QueryOptionOverrides<
    ThreadPullRequestsResponse,
    ReturnType<typeof queryKeys.threads.prs>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    ...options,
    queryKey: queryKeys.threads.prs(threadId ?? ""),
    queryFn: ({ signal }) => api.getThreadPRs(threadId!, false, signal),
    enabled: combineEnabled(Boolean(threadId), options?.enabled),
  });
}

/** Context window usage for a thread (refreshes after each turn via invalidation). */
export function useThreadContext(
  threadId: string | null | undefined,
  options?: QueryOptionOverrides<
    ThreadContextUsage,
    ReturnType<typeof queryKeys.threads.context>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 15_000,
    retry: false,
    ...options,
    queryKey: queryKeys.threads.context(threadId ?? ""),
    queryFn: ({ signal }) => api.getThreadContext(threadId ?? "", signal),
    enabled: combineEnabled(Boolean(threadId), options?.enabled),
  });
}

/** Side threads of `threadId` (TON-163), kept fresh by `thread.created` / `thread.updated`. */
export function useSideThreads(
  threadId: string | undefined,
  options?: QueryOptionOverrides<Thread[], ReturnType<typeof queryKeys.threads.sideThreads>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.threads.sideThreads(threadId ?? ""),
    queryFn: ({ signal }) => api.listSideThreads(threadId ?? "", signal),
    enabled: Boolean(threadId) && (options?.enabled ?? true),
  });
}

/** Open a side thread of a thread (TON-163). */
export function useCreateSideThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Thread, Error, { threadId: string; input?: CreateSideThreadInput }>({
    mutationFn: ({ threadId, input }) => api.createSideThread(threadId, input),
    onSuccess: (created, { threadId }) => {
      queryClient.setQueryData<Thread[]>(queryKeys.threads.sideThreads(threadId), (prev) =>
        Array.isArray(prev) && !prev.some((t) => t.id === created.id) ? [created, ...prev] : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.sideThreads(threadId) });
    },
  });
}

export function useCreateThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Thread, Error, CreateThreadInput, { senderId: string | undefined }>({
    onMutate: () => ({ senderId: signedInUserId(queryClient) }),
    // Whoever starts a thread lets go of the text on success, so success means that the server has it (TON-543).
    mutationFn: async (input) => {
      const created = await api.createThread(input);
      if ((input.initialMessage || input.attachments?.length) && !firstMessageStored(created)) {
        scheduleThreadRefresh(queryClient);
        throw new Error(FIRST_MESSAGE_UNCONFIRMED);
      }
      return created;
    },
    onSuccess: (created, input, { senderId }) => {
      if (input.initialMessage) noteOwnTurn(created.lastTurnId, senderId);
      scheduleThreadRefresh(queryClient);
    },
    onError: (err) => refreshLocalWork(queryClient, err),
  });
}

export function useUpdateThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Thread & UndeliveredMessages, Error, { id: string; patch: UpdateThreadInput }>({
    mutationFn: ({ id, patch }) => api.updateThread(id, patch),
    onSuccess: (updated, vars) => {
      if (vars.patch.archived) discardThreadSnapshot(updated.id);
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(updated.id),
        // The PATCH reply has no per-person fields (unread, TON-170): keep the cached ones.
        (prev) => (prev ? detailWithThread(prev, { ...updated, unread: prev.thread.unread }) : prev),
      );
      scheduleThreadRefresh(queryClient, updated.id);
      if (updated.isCaptain) {
        // Pinned moves and archived leaves in the sidebar now, not with the next read.
        queryClient.setQueryData<CaptainCard[]>(queryKeys.captains.all, (rows) =>
          rows?.map((c) => (c.id === updated.id ? { ...c, ...updated, unread: c.unread } : c)),
        );
        void queryClient.invalidateQueries({ queryKey: queryKeys.captains.all, exact: true });
      }
      if (vars.patch.targetId !== undefined || vars.patch.machineId !== undefined) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.machines.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      }
      if (vars.patch.runOn !== undefined || vars.patch.targetId !== undefined) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.thread(updated.id) });
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadChanges(updated.id) });
      }
    },
  });
}

/**
 * Mark a thread read or unread for the signed-in person (TON-170). Optimistic: every cached
 * list and the detail flip at once, and roll back if the server refuses.
 */
export function useSetThreadUnread() {
  const api = useApi();
  const queryClient = useQueryClient();
  const patch = (id: string, unread: boolean) => {
    queryClient.setQueryData<ThreadDetail>(queryKeys.threads.detail(id), (prev) =>
      prev && Boolean(prev.thread.unread) !== unread ? { ...prev, thread: { ...prev.thread, unread } } : prev,
    );
    const mark = <T extends Thread>(prev: T[] | undefined) =>
      Array.isArray(prev) && prev.some((t) => t.id === id && Boolean(t.unread) !== unread)
        ? prev.map((t) => (t.id === id ? { ...t, unread } : t))
        : prev;
    queryClient.setQueriesData<Thread[]>({ queryKey: ["threads", "list"] }, mark);
    queryClient.setQueryData<CaptainCard[]>(queryKeys.captains.all, mark);
  };
  return useMutation<{ id: string; unread: boolean }, Error, { id: string; unread: boolean }, { previous: boolean }>({
    mutationFn: ({ id, unread }) => api.setThreadUnread(id, unread),
    onMutate: ({ id, unread }) => {
      patch(id, unread);
      return { previous: !unread };
    },
    onError: (_err, { id }, ctx) => {
      if (ctx) patch(id, ctx.previous);
    },
    // A list read that was already running may answer without the mark: read once more after it.
    onSuccess: (_res, { id }) => scheduleThreadRefresh(queryClient, id),
  });
}

/**
 * What the signed-in caller may do on `thread` (TON-116): edit, share, delete, archive. While the
 * caller is loading everything is allowed (the server enforces the rules), so nothing flashes.
 */
export function useThreadAccess(thread: Thread | undefined): ThreadAccess {
  const me = useAuthMe();
  const loaded = Boolean(me.data);
  const { kind, userId, role } = me.data ?? {};
  const creator = thread?.createdByUserId;
  const editorsKey = (thread?.editorUserIds ?? []).join(",");
  return useMemo(
    () =>
      threadAccess(
        thread ? { createdByUserId: creator, editorUserIds: editorsKey ? editorsKey.split(",") : [] } : undefined,
        loaded && kind ? { kind, userId, role } : undefined,
      ),
    // `thread` itself changes identity on every stream event; only these fields matter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [Boolean(thread), creator, editorsKey, loaded, kind, userId, role],
  );
}

/** Point a thread at a branch: in place (`checkout`) or in an isolated worktree. */
export function useSetThreadWorktree() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    ThreadWorktreeResult,
    Error,
    { id: string; input: SetThreadWorktreeInput }
  >({
    mutationFn: ({ id, input }) => api.setThreadWorktree(id, input),
    onSuccess: (result) => {
      const updated = result.thread;
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(updated.id),
        (prev) => (prev ? detailWithThread(prev, updated) : prev),
      );
      scheduleThreadRefresh(queryClient, updated.id);
      void queryClient.invalidateQueries({
        queryKey: ["targets", updated.targetId],
      });
    },
  });
}

/** A thread or a captain to delete, and what the person decided about its cloud sandboxes. */
export interface DeleteTarget extends DeletionChoice {
  id: string;
}

export function useDeleteThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<UndeliveredMessages | undefined, Error, DeleteTarget>({
    mutationFn: ({ id, ...choice }) => api.deleteThread(id, choice),
    onSuccess: (_data, { id }) => {
      discardThreadSnapshot(id);
      useThreadStreamStore.getState().clearThread(id);
      queryClient.removeQueries({ queryKey: queryKeys.threads.detail(id) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.captains.all });
      scheduleThreadRefresh(queryClient);
    },
  });
}
