import {
  useMutation,
  useQueryClient,
  type MutationOptions,
  type QueryClient,
} from "@tanstack/react-query";
import {
  useRef,
} from "react";
import {
  isQueuedSendResponse,
  isSteeredTurnResponse,
  type AnswerQuestionInput,
  type DecidePlanInput,
  type EditTurnInput,
  type RetryTurnInput,
  type SendTurnInput,
  type SendTurnResult,
  type Ton618ApiClient,
} from "../api/client";
import { noteOwnTurn } from "../ads/own-turns";
import type { ThreadCloudChanges } from "../protocol/cloud";
import { signedInUserId } from "./signed-in-user";
import {
  confirmLocalSteer,
  convertLocalSendToSteer,
  releaseLocalSteer,
  settleParkedSend,
  settleUnconvertedSend,
} from "../stores/local-send-registry";
import {
  useApi,
} from "../platform/context";
import type {
  ApprovalDecision,
} from "../protocol/blocks";
import type {
  RewindTurnResult,
  SteerReceipt,
} from "../protocol/fleet";
import type {
  QueuedSendResponse,
} from "../protocol/workstreams";
import type {
  CheckoutWithout,
  ThreadDetail,
  TurnAttachment,
  TurnIntent,
  TurnRecord,
  TurnReplyRef,
} from "../protocol/targets";
import {
  useThreadStreamStore,
} from "../stores/thread-stream-store";
import {
  queryKeys,
} from "./keys";
import {
  discardThreadSnapshot,
  scheduleThreadSnapshot,
} from "./thread-snapshots";
import { takeBackAfterStop } from "./message-take-back";
import {
  applyRewindResult,
} from "./rewind";
import {
  useRememberQueuedMessage,
} from "./workstreams";
import {
  DEFAULT_THREAD_WINDOW_TURNS,
} from "./threads";
import {
  seedThreadDetailReactions,
} from "./reactions";
import { readWithNewestQueue } from "./thread-queue-during-read";
import { scheduleThreadRefresh } from "./thread-refresh";

export function useSendTurn() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    SendTurnResult,
    Error,
    {
      threadId: string;
      input: SendTurnInput;
      /**
       * Client only, never sent: the optimistic id of this tab's send (TON-355). The send's motion
       * bookkeeping settles here, in the hook-level callbacks, which run even after the view that
       * sent it unmounted (callbacks passed to `mutate` do not).
       */
      localSendId?: string;
    },
    { senderId: string | undefined }
  >({
    onMutate: () => ({ senderId: signedInUserId(queryClient) }),
    mutationFn: ({ threadId, input }) => api.sendTurn(threadId, input),
    onSuccess: (res, { threadId, input, localSendId }, { senderId }) => {
      // A steer reply converts the send, keeping its submission time (the view, if still mounted,
      // links the same steer again: idempotent); anything else ends it.
      if (localSendId && isSteeredTurnResponse(res)) {
        convertLocalSendToSteer(threadId, localSendId, input.message.trim(), res.steerId);
      } else if (localSendId) {
        settleParkedSend(localSendId);
      }
      if (!isSteeredTurnResponse(res) && !isQueuedSendResponse(res)) noteOwnTurn(res.id, senderId);
      scheduleThreadRefresh(queryClient, threadId);
    },
    onError: (err, { localSendId }) => {
      if (!localSendId) return;
      // A 409 is handed to /steer as the same send by the view (TON-355 L5). If the view is gone,
      // nothing converts it: release it shortly after, unless it was converted meanwhile.
      if ((err as { code?: string }).code === "turn_already_active") {
        setTimeout(() => settleUnconvertedSend(localSendId), 1_000);
        return;
      }
      settleParkedSend(localSendId);
    },
  });
}

/** The server has taken turns out of the thread: what the page holds of it is replaced as a whole. */
async function readRewrittenThread(api: Ton618ApiClient, queryClient: QueryClient, threadId: string): Promise<void> {
  discardThreadSnapshot(threadId);
  try {
    const fetchedAt = Date.now();
    const fresh = await readWithNewestQueue(queryClient, threadId, () =>
      api.getThread(threadId, undefined, {
        limitTurns: DEFAULT_THREAD_WINDOW_TURNS,
        compactAttachments: true,
        shortOutput: true,
      }),
    );
    seedThreadDetailReactions(queryClient, threadId, fresh, fetchedAt);
    queryClient.setQueryData<ThreadDetail>(queryKeys.threads.detail(threadId), fresh);
    useThreadStreamStore.getState().hydrate(threadId, fresh);
    scheduleThreadSnapshot(threadId);
  } catch {
    useThreadStreamStore.getState().clearThread(threadId);
    void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(threadId) });
  }
  scheduleThreadRefresh(queryClient);
}

export function useEditTurn() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    TurnRecord,
    Error,
    { threadId: string; turnId: string; input: EditTurnInput }
  >({
    mutationFn: ({ threadId, turnId, input }) =>
      api.editTurn(threadId, turnId, input),
    onSuccess: (_turn, { threadId }) => readRewrittenThread(api, queryClient, threadId),
  });
}

/** Runs a failed turn again unless something newer is in the thread. Then the page reads what that is. */
export function useRetryLastTurn() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TurnRecord, Error, { threadId: string; turnId: string; input?: RetryTurnInput }>({
    mutationFn: ({ threadId, turnId, input }) => api.retryLastTurn(threadId, turnId, input),
    onSuccess: (_turn, { threadId }) => readRewrittenThread(api, queryClient, threadId),
    onError: (_err, { threadId }) => void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(threadId) }),
  });
}

export function useCancelTurn() {
  const api = useApi();
  return useMutation<void, Error, string>({
    mutationFn: async (threadId) => {
      await api.cancelTurn(threadId);
      takeBackAfterStop(api, threadId);
    },
  });
}

/** Retry a thread's failed project checkout (re-runs its last message once the repo is ready). */
export function useRetryCheckout() {
  const api = useApi();
  return useMutation<TurnRecord | undefined, Error, string>({
    mutationFn: (threadId) => api.retryCheckout(threadId),
  });
}

/** Start a stopped cloud thread without what is missing (TON-372). */
export function useStartWithout() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TurnRecord | undefined, Error, { threadId: string; without: CheckoutWithout }>({
    mutationFn: ({ threadId, without }) => api.retryCheckout(threadId, without),
    onSuccess: async (_turn, { threadId, without }) => {
      const queryKey = queryKeys.cloud.threadChanges(threadId);
      if (without === "code") {
        // From now on it can't move to a device, so an answer from before must not say that it can.
        await queryClient.cancelQueries({ queryKey });
        queryClient.setQueryData<ThreadCloudChanges>(queryKey, (prev) => ({ threadId, hasChanges: false, downloadable: false, ...prev, mode: "empty" }));
      }
      void queryClient.invalidateQueries({ queryKey });
    },
    // The server may have stored the choice before the start failed. Only a new answer says whether it can still move.
    onError: (_error, { threadId }) => {
      void queryClient.resetQueries({ queryKey: queryKeys.cloud.threadChanges(threadId) });
    },
  });
}

export function useSteerTurn() {
  const api = useApi();
  const rememberQueued = useRememberQueuedMessage();
  return useMutation<
    SteerReceipt | QueuedSendResponse | undefined,
    Error,
    {
      threadId: string;
      text: string;
      attachments?: TurnAttachment[];
      intent?: TurnIntent;
      replyTo?: TurnReplyRef;
      /**
       * Client only, never sent: when this steer is the 409 fallback of a /turns send, its local
       * steer id and the send's optimistic id (TON-355). The receipt links or the failure releases
       * that identity here, in the hook-level callbacks, which run even after the view unmounted.
       */
      fallbackOf?: { localSteerId: string; tempId: string };
    }
  >({
    mutationFn: ({ threadId, text, attachments, intent, replyTo }) =>
      api.steerTurn(threadId, text, attachments, intent, replyTo),
    onSuccess: (receipt, { fallbackOf }) => {
      // The running turn takes no messages: this one waits on the server and runs next.
      const queued = isQueuedSendResponse(receipt);
      if (queued) rememberQueued(receipt.queued);
      if (!fallbackOf) return;
      if (!queued && receipt?.steerId) confirmLocalSteer(fallbackOf.localSteerId, receipt.steerId);
      else releaseLocalSteer(fallbackOf.localSteerId);
    },
    onError: (_err, { fallbackOf }) => {
      if (fallbackOf) releaseLocalSteer(fallbackOf.localSteerId);
    },
  });
}

export function useCancelSteer() {
  const api = useApi();
  return useMutation<void, Error, { threadId: string; steerId: string }>({
    mutationFn: ({ threadId, steerId }) => api.cancelSteer(threadId, steerId),
  });
}

export interface UseRewindTurnOptions {
  /**
   * Runs once the rewind succeeded and the removed message is back in the composer. It is
   * part of the hook's own options, so it runs even when the message row that started the
   * rewind has unmounted meanwhile; callbacks passed to `mutate()` would not (TON-128).
   */
  onRewound?: (result: RewindTurnResult) => void;
  onError?: (error: Error) => void;
}

export interface RewindTurnVariables {
  threadId: string;
  turnId: string;
  restoreFiles?: boolean;
}

/**
 * Options of the rewind mutation (exported for tests). Everything that must happen after a
 * rewind lives here, in the mutation's own callbacks: TanStack only runs callbacks passed to
 * `mutate()` while the calling component is still mounted, and the message row that starts a
 * rewind is removed from the transcript by the rewind itself (TON-128).
 */
export function rewindTurnMutationOptions(
  api: Pick<Ton618ApiClient, "rewindTurn">,
  queryClient: QueryClient,
  getOptions: () => UseRewindTurnOptions | undefined,
): MutationOptions<RewindTurnResult, Error, RewindTurnVariables> {
  return {
    mutationFn: ({ threadId, turnId, restoreFiles }) =>
      api.rewindTurn(threadId, turnId, { restoreFiles }),
    onSuccess: (result, { threadId, turnId }) => {
      const rewoundTurnId = result.turnId || turnId;
      const removed = [rewoundTurnId, ...(result.removedTurnIds ?? [])];
      // The prompt goes back in the composer and queued steers of the removed turns are
      // forgotten first: nothing below may stop that (TON-128, TON-129).
      applyRewindResult(threadId, {
        ...result,
        turnId: rewoundTurnId,
        removedTurnIds: result.removedTurnIds ?? [],
      });
      // The server truncated turns/blocks: trim the local stream the same way (the WS
      // `thread_rewound` event may already have done it) instead of clearing it, so the
      // transcript never goes blank and the socket's status stays (TON-40), then refetch.
      discardThreadSnapshot(threadId);
      useThreadStreamStore.getState().removeTurns(threadId, removed);
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.context(threadId),
      });
      scheduleThreadRefresh(queryClient);
      getOptions()?.onRewound?.(result);
    },
    onError: (error) => getOptions()?.onError?.(error),
  };
}

export function useRewindTurn(options?: UseRewindTurnOptions) {
  const api = useApi();
  const queryClient = useQueryClient();
  const optionsRef = useRef(options);
  optionsRef.current = options;
  return useMutation<RewindTurnResult, Error, RewindTurnVariables>(
    rewindTurnMutationOptions(api, queryClient, () => optionsRef.current),
  );
}

export function useCompactThread() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (threadId) => api.compactThread(threadId),
    onSuccess: (_data, threadId) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useDecidePlan() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; planId: string; input: DecidePlanInput }
  >({
    mutationFn: ({ threadId, planId, input }) =>
      api.decidePlan(threadId, planId, input),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useDecideApproval() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; approvalId: string; decision: ApprovalDecision }
  >({
    mutationFn: ({ threadId, approvalId, decision }) =>
      api.decideApproval(threadId, approvalId, decision),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useAnswerQuestion() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; questionId: string; input: AnswerQuestionInput }
  >({
    mutationFn: ({ threadId, questionId, input }) =>
      api.answerQuestion(threadId, questionId, input),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useStopTask() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { threadId: string; taskId: string }>({
    mutationFn: ({ threadId, taskId }) => api.stopTask(threadId, taskId),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}

export function useResumeTask() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    void,
    Error,
    { threadId: string; taskId: string; message?: string }
  >({
    mutationFn: ({ threadId, taskId, message }) =>
      api.resumeTask(threadId, taskId, message),
    onSuccess: (_data, { threadId }) => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
    },
  });
}
