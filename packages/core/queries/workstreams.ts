import * as React from "react";
import {
  notifyManager,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import { refreshLocalWork } from "./project-local-work";
import type { ThreadDetail } from "../protocol/targets";
import type {
  CreateWorkstreamInput,
  QueuedMessage,
  WorkstreamCard,
  WorkstreamDetail,
} from "../protocol/workstreams";
import { linkQueuedSend } from "../stores/local-send-registry";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { queryKeys } from "./keys";
import { resetThreadIssueAccess } from "./workstream-access";
import { resetSharedRefs } from "./shared-refs";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

// ==================== Workstreams (TON-228) ====================

export function useWorkstreams(
  options?: QueryOptionOverrides<WorkstreamCard[], typeof queryKeys.workstreams.all>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 15_000,
    ...options,
    queryKey: queryKeys.workstreams.all,
    queryFn: ({ signal }) => api.listWorkstreams(signal),
  });
}

export function useWorkstream(
  id: string | null | undefined,
  options?: QueryOptionOverrides<WorkstreamDetail, ReturnType<typeof queryKeys.workstreams.detail>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    ...options,
    queryKey: queryKeys.workstreams.detail(id ?? ""),
    queryFn: ({ signal }) => api.getWorkstream(id!, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

function invalidateWorkstreams(queryClient: QueryClient, id?: string): void {
  void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
  void queryClient.invalidateQueries({ queryKey: queryKeys.captains.all });
  void queryClient.invalidateQueries({ queryKey: ["threads", "list"] });
  if (id) void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(id) });
}

export function useCreateWorkstream() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<WorkstreamDetail, Error, CreateWorkstreamInput>({
    mutationFn: (input) => api.createWorkstream(input),
    onSuccess: (detail) => {
      queryClient.setQueryData(queryKeys.workstreams.detail(detail.id), detail);
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
      invalidateWorkstreams(queryClient, detail.id);
    },
    onError: (err) => refreshLocalWork(queryClient, err),
  });
}

export function useUpdateWorkstreamGoal() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<WorkstreamDetail, Error, { id: string; goal: string }>({
    mutationFn: ({ id, goal }) => api.updateWorkstream(id, { goal }),
    onSuccess: (detail) => {
      queryClient.setQueryData(queryKeys.workstreams.detail(detail.id), detail);
      invalidateWorkstreams(queryClient, detail.id);
    },
  });
}

export function useSetWorkstreamMembers() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<WorkstreamDetail, Error, { id: string; userIds: string[] }>({
    mutationFn: ({ id, userIds }) => api.setWorkstreamMembers(id, userIds),
    onSuccess: (detail) => {
      queryClient.setQueryData(queryKeys.workstreams.detail(detail.id), detail);
      invalidateWorkstreams(queryClient, detail.id);
      resetSharedRefs(queryClient);
    },
  });
}

export function useLeaveWorkstream() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { id: string }>({
    mutationFn: ({ id }) => api.leaveWorkstream(id),
    onSuccess: (_res, { id }) => {
      resetThreadIssueAccess(queryClient, id);
      invalidateWorkstreams(queryClient);
    },
  });
}

/** Withdraw a queued message; it disappears at once (the server's thread.queue confirms). */
export function useWithdrawQueuedMessage() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { threadId: string; queuedId: string }, { withdrawn?: QueuedMessage }>({
    mutationFn: ({ threadId, queuedId }) => api.withdrawQueuedMessage(threadId, queuedId),
    onMutate: ({ threadId, queuedId }) => {
      const key = queryKeys.threads.detail(threadId);
      const withdrawn = queryClient.getQueryData<ThreadDetail>(key)?.queuedMessages?.find((q) => q.id === queuedId);
      queryClient.setQueryData<ThreadDetail>(key, (d) =>
        d ? { ...d, queuedMessages: (d.queuedMessages ?? []).filter((q) => q.id !== queuedId) } : d,
      );
      return { withdrawn };
    },
    onError: (err, { threadId }, ctx) => {
      // 404: it was sent or withdrawn meanwhile, so it doesn't come back.
      const back = ctx?.withdrawn;
      if (!back || (err as { status?: number }).status === 404) return;
      const key = queryKeys.threads.detail(threadId);
      const detail = queryClient.getQueryData<ThreadDetail>(key);
      const list = detail?.queuedMessages ?? [];
      if (!detail || list.some((q) => q.id === back.id)) return;
      // Only this one goes back: others may have come or gone since. The server confirms it.
      const later = list.findIndex((q) => q.createdAt > back.createdAt);
      const at = later < 0 ? list.length : later;
      queryClient.setQueryData<ThreadDetail>(key, { ...detail, queuedMessages: [...list.slice(0, at), back, ...list.slice(at)] });
      void queryClient.invalidateQueries({ queryKey: key, exact: true });
    },
  });
}

/** Start the messages that wait behind a cut turn (the server's thread.queue then removes them). */
export function useSendAfterCut() {
  const api = useApi();
  return useMutation<void, Error, { threadId: string; turnId: string }>({
    mutationFn: ({ threadId, turnId }) => api.sendAfterCut(threadId, turnId),
  });
}

/** Add a queued message to the thread's cached queue (the sender sees it before the event). */
export function rememberQueuedMessage(queryClient: QueryClient, q: QueuedMessage): void {
  queryClient.setQueryData<ThreadDetail>(queryKeys.threads.detail(q.threadId), (d) => {
    if (!d) return d;
    const list = d.queuedMessages ?? [];
    if (list.some((x) => x.id === q.id)) return d;
    return { ...d, queuedMessages: [...list, q] };
  });
}

/**
 * `rememberQueuedMessage` bound to the app's query client (for views). `sentAs` is the optimistic turn
 * of a send that turned out to wait: it goes in the same render in which the waiting message comes.
 */
export function useRememberQueuedMessage(): (q: QueuedMessage, sentAs?: string | null) => void {
  const queryClient = useQueryClient();
  return React.useCallback(
    (q: QueuedMessage, sentAs?: string | null) =>
      notifyManager.batch(() => {
        rememberQueuedMessage(queryClient, q);
        if (!sentAs) return;
        linkQueuedSend(sentAs, q.id);
        notifyManager.schedule(() => useThreadStreamStore.getState().removeOptimisticTurn(q.threadId, sentAs));
      }),
    [queryClient],
  );
}
