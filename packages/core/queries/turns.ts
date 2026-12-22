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
  type SendTurnInput,
  type SendTurnResult,
  type Ton618ApiClient,
} from "../api/client";
import { noteOwnTurn } from "../ads/own-turns";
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
import {
  applyRewindResult,
} from "./rewind";
import {
  DEFAULT_THREAD_WINDOW_TURNS,
} from "./threads";
import { restoreRefusedPlanSend } from "./plan-send-restore";
import {
  seedThreadDetailReactions,
} from "./reactions";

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
      /** Client only: the optimistic turn to drop if a plan request is refused (H2). */
      optimisticId?: string;
      /** Client only: the person's exact draft, restored verbatim if a plan is refused (v4 H2). */
      composerText?: string;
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
      void queryClient.invalidateQueries({
        queryKey: queryKeys.threads.detail(threadId),
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
    onError: (err, { threadId, input, localSendId, optimisticId, composerText }) => {
      // A refused plan request goes back exactly as typed, with its quote, mounted or not (H2/M12).
      if (input.planMode) {
        restoreRefusedPlanSend({
          threadId, prompt: input.message, composerText, attachments: input.attachments, replyTo: input.replyTo,
          replyToRejected: (err as { code?: string }).code === "invalid_reply_to", optimisticId: optimisticId ?? localSendId,
        });
      }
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
    onSuccess: async (_turn, { threadId }) => {
      discardThreadSnapshot(threadId);
      try {
        const fetchedAt = Date.now();
        const fresh = await api.getThread(threadId, undefined, {
          limitTurns: DEFAULT_THREAD_WINDOW_TURNS,
          compactAttachments: true,
        });
        seedThreadDetailReactions(queryClient, threadId, fresh, fetchedAt);
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(threadId),
          fresh,
        );
        useThreadStreamStore.getState().hydrate(threadId, fresh);
        scheduleThreadSnapshot(threadId);
      } catch {
        useThreadStreamStore.getState().clearThread(threadId);
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.detail(threadId),
        });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
    },
  });
}

export function useCancelTurn() {
  const api = useApi();
  return useMutation<void, Error, string>({
    mutationFn: (threadId) => api.cancelTurn(threadId),
  });
}

/** Retry a thread's failed project checkout (re-runs its last message once the repo is ready). */
export function useRetryCheckout() {
  const api = useApi();
  return useMutation<TurnRecord | undefined, Error, string>({
    mutationFn: (threadId) => api.retryCheckout(threadId),
  });
}

export function useSteerTurn() {
  const api = useApi();
  return useMutation<
    SteerReceipt | undefined,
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
      if (!fallbackOf) return;
      if (receipt?.steerId) confirmLocalSteer(fallbackOf.localSteerId, receipt.steerId);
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
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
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
