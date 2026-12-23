import * as React from "react";
import {
  withClipboardRanges,
  EMPTY_ATTACHMENTS,
  NO_PASTED,
  draftAt,
  isQueuedSendResponse,
  isSteeredTurnResponse,
  newId,
  onAnswer,
  returnMessage,
  useComposerStore,
  useRememberQueuedMessage,
  useSendTurn,
  useSteerTurn,
  useThreadInteractionStore,
  useThreadStreamStore,
  type EffortLevel,
  type PastedPart,
  type Thread,
  type ThreadDetail,
  type ThreadStreamState,
  type TurnAttachment,
  type TurnReplyRef,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import type { ComposerSubmitMeta } from "../composer/composer-logic";
import { planRefusedMessage } from "../thread/plan-send-refusal";
import { errorCode, type SendMessageOptions } from "../thread/use-thread-send";
import { useThreadSteerQueue } from "../thread/use-thread-steer-queue";

const NOOP_QUESTION_ROUTING: { answerAsOther: boolean; submitText: (text: string) => boolean } = {
  answerAsOther: false,
  submitText: () => false,
};

export interface UseSideThreadSendParams {
  sideThreadId: string;
  thread: Thread | undefined;
  detail: ThreadDetail | undefined;
  detailFetching: boolean;
  stream: ThreadStreamState | undefined;
  activeTurnId: string | null;
  isStreaming: boolean;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  /** Any thread but a side thread (TON-349): `/plan` starts a planning turn. */
  allowPlanMode?: boolean;
  /** Text typed here answers the thread's open question when that takes free text (TON-219). */
  questionRouting?: typeof NOOP_QUESTION_ROUTING;
}

/**
 * Send and steer controller for `SideThreadView` (TON-163, TON-293, TON-295):
 * preserves optimistic sends and steer visibility via `SteerQueue` and
 * `QueuedMessages`, while keeping the side thread's own model/effort separate
 * from the main thread's composer store.
 */
export function useSideThreadSend({
  sideThreadId,
  thread,
  detail,
  detailFetching,
  stream,
  activeTurnId,
  isStreaming,
  modelKey,
  routeId,
  effort,
  fastMode,
  allowPlanMode = false,
  questionRouting = NOOP_QUESTION_ROUTING,
}: UseSideThreadSendParams) {
  const sendTurn = useSendTurn();
  const rememberQueued = useRememberQueuedMessage();
  const steerTurn = useSteerTurn();
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const clearReplyTo = useComposerStore((s) => s.clearReplyTo);

  const enqueueLocalPending = React.useCallback(
    (
      targetThreadId: string,
      text: string,
      pendingAttachments?: TurnAttachment[],
      replyTo?: TurnReplyRef,
      pasted?: readonly PastedPart[],
    ) => {
      if (!text.trim() && (!pendingAttachments || pendingAttachments.length === 0)) return;
      useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
        id: newId(),
        text,
        pasted,
        attachments:
          pendingAttachments && pendingAttachments.length > 0
            ? [...pendingAttachments]
            : undefined,
        replyTo,
        turnId: activeTurnId,
        baseline: 0,
        status: "queued",
        localOnly: true,
        createdAt: Date.now(),
      });
    },
    [activeTurnId],
  );

  const sendMessage = React.useCallback(
    (text: string, options: SendMessageOptions = { fromComposer: true }) => {
      if (!thread) return;
      const composer = useComposerStore.getState();
      const { pasted = NO_PASTED } = options;
      // What comes back if it is not sent: the draft exactly as it was written, `/plan` included.
      const written = options.fromComposer ? draftAt(composer, sideThreadId) : { text, pasted };
      const uploads = options.fromComposer
        ? (composer.attachmentsByThread[sideThreadId] ?? EMPTY_ATTACHMENTS).filter(
            (a) => a.kind !== "skill",
          )
        : [];
      const extraAttachments = options.attachments ?? [];
      const outgoing = withClipboardRanges(text, pasted, [...uploads, ...extraAttachments]);
      if (!text.trim() && outgoing.length === 0) return;
      // /plan starts a planning turn (TON-349 H2), and a thread that is planning keeps planning: a
      // message from here never ends its plan mode. A read-only side thread never plans.
      const planMode = allowPlanMode && Boolean(options.planMode || thread.planMode);
      const replyTo = options.fromComposer
        ? (composer.replyToByThread[sideThreadId] ?? undefined)
        : options.replyTo;
      const returnedReply = (err: unknown) =>
        errorCode(err) === "invalid_reply_to" ? undefined : replyTo;

      if (options.fromComposer) {
        clearDraft(sideThreadId);
        clearAttachments(sideThreadId);
        clearReplyTo(sideThreadId);
      }

      // Optimistic: the message shows the moment it is sent (CLAUDE.md).
      const tempId = options.skipOptimistic ? null : `optimistic-${newId()}`;
      if (tempId) {
        useThreadStreamStore.getState().addOptimisticTurn(sideThreadId, {
          id: tempId,
          threadId: sideThreadId,
          userMessage: text,
          attachments: outgoing.length > 0 ? outgoing : undefined,
          replyTo,
          harness: thread.harness,
          modelKey,
          routeId,
          effort,
          fastMode,
          planMode,
          status: "running",
          startedAt: new Date().toISOString(),
        });
      }

      onAnswer(
        sendTurn.mutateAsync({
          threadId: sideThreadId,
          input: {
            message: text,
            attachments: outgoing.length > 0 ? outgoing : undefined,
            replyTo,
            modelKey,
            routeId,
            effort,
            fastMode,
            planMode,
            intent: options.intent,
          },
        }),
        {
          onSuccess: (res) => {
            if (isSteeredTurnResponse(res)) {
              if (tempId) {
                useThreadStreamStore
                  .getState()
                  .removeOptimisticTurn(sideThreadId, tempId, res.turnId);
              }
              const trimmed = text.trim();
              if (outgoing.length > 0) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(
                    sideThreadId,
                    [res.steerId, `${res.turnId}:${trimmed}`],
                    outgoing,
                  );
              }
              // Keep the steered message visible in SteerQueue until turn_steered arrives (TON-295).
              const turnSteers =
                useThreadStreamStore.getState().threads[sideThreadId]?.turnsById[res.turnId]
                  ?.steers ?? [];
              useThreadInteractionStore.getState().enqueueSteer(sideThreadId, {
                id: newId(),
                text,
                pasted,
                attachments: outgoing.length > 0 ? [...outgoing] : undefined,
                turnId: res.turnId,
                baseline: turnSteers.filter((s) => s.trim() === trimmed).length,
                steerId: res.steerId,
                status: res.status === "delivered" ? "delivered" : "queued",
                createdAt: Date.now(),
              });
              return;
            }
            if (isQueuedSendResponse(res)) {
              // Record in the thread's server queue before clearing the optimistic turn so
              // the sent message stays visible without vanishing (TON-295).
              rememberQueued(res.queued);
              if (tempId) {
                useThreadStreamStore.getState().removeOptimisticTurn(sideThreadId, tempId);
              }
              return;
            }
            if (tempId) {
              useThreadStreamStore.getState().replaceOptimisticTurn(sideThreadId, tempId, res);
            }
          },
          onError: (err) => {
            if (tempId) {
              useThreadStreamStore.getState().removeOptimisticTurn(sideThreadId, tempId);
            }
            // A refused plan request comes back as it was written, `/plan` included (TON-349 H2):
            // it is never queued or steered.
            if (planMode) {
              returnMessage(sideThreadId, written, outgoing, returnedReply(err));
              toast.info(planRefusedMessage(err));
              return;
            }
            if (errorCode(err) === "turn_owner_only") {
              enqueueLocalPending(
                sideThreadId,
                text,
                outgoing.length > 0 ? outgoing : undefined,
                replyTo,
                pasted,
              );
              return;
            }
            if (errorCode(err) === "turn_already_active") {
              const trimmed = text.trim();
              const queueId = newId();
              const turnId = activeTurnId;
              const baseline = turnId
                ? (
                    useThreadStreamStore.getState().threads[sideThreadId]?.turnsById[turnId]
                      ?.steers ?? []
                  ).filter((s) => s.trim() === trimmed).length
                : 0;
              const att = outgoing.length > 0 ? [...outgoing] : undefined;
              if (att && turnId) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(sideThreadId, [`${turnId}:${trimmed}`], att);
              }
              useThreadInteractionStore.getState().enqueueSteer(sideThreadId, {
                id: queueId,
                text,
                pasted,
                attachments: att,
                replyTo,
                turnId,
                baseline,
                status: "sending",
                createdAt: Date.now(),
              });
              onAnswer(
                steerTurn.mutateAsync({ threadId: sideThreadId, text, attachments: att, replyTo }),
                {
                  onSuccess: (receipt) => {
                    if (isQueuedSendResponse(receipt)) {
                      useThreadInteractionStore.getState().removeSteer(sideThreadId, queueId);
                      return;
                    }
                    if (att && receipt?.steerId) {
                      useThreadStreamStore
                        .getState()
                        .rememberSteerAttachments(
                          sideThreadId,
                          [receipt.steerId, `${receipt.turnId ?? turnId ?? ""}:${trimmed}`],
                          att,
                        );
                    }
                    useThreadInteractionStore.getState().updateSteer(sideThreadId, queueId, {
                      status: receipt?.status === "delivered" ? "delivered" : "queued",
                      steerId: receipt?.steerId,
                      turnId: receipt?.turnId ?? turnId,
                    });
                  },
                  onError: (steerErr) => {
                    if (
                      errorCode(steerErr) === "no_active_turn" ||
                      errorCode(steerErr) === "turn_owner_only" ||
                      /stdin closed|broken pipe|turn input channel closed|already cancelled/i.test(
                        steerErr.message,
                      )
                    ) {
                      useThreadInteractionStore.getState().updateSteer(sideThreadId, queueId, {
                        status: "queued",
                        localOnly: true,
                      });
                      return;
                    }
                    useThreadInteractionStore.getState().removeSteer(sideThreadId, queueId);
                    returnMessage(sideThreadId, written, att, returnedReply(steerErr));
                    toast.error(steerErr.message);
                  },
                },
              );
              return;
            }
            returnMessage(sideThreadId, written, outgoing, returnedReply(err));
            toast.error(err.message);
          },
        },
      );
    },
    [
      thread,
      sideThreadId,
      allowPlanMode,
      modelKey,
      routeId,
      effort,
      fastMode,
      activeTurnId,
      clearDraft,
      clearAttachments,
      clearReplyTo,
      sendTurn,
      rememberQueued,
      steerTurn,
      enqueueLocalPending,
    ],
  );

  const handleSubmit = React.useCallback(
    (text: string, meta?: ComposerSubmitMeta) => {
      if (questionRouting.answerAsOther && questionRouting.submitText(text)) {
        clearDraft(sideThreadId);
        clearReplyTo(sideThreadId);
        return;
      }
      const skills: TurnAttachment[] = (meta?.skills ?? []).map((sk) => ({
        id: `skill:${sk.name}`,
        kind: "skill",
        name: sk.name,
        path: sk.path,
      }));
      sendMessage(text, { fromComposer: true, attachments: skills, planMode: meta?.planMode, intent: meta?.intent, pasted: meta?.pasted });
    },
    [sendMessage, questionRouting, sideThreadId, clearDraft, clearReplyTo],
  );

  const queue = useThreadSteerQueue({
    threadId: sideThreadId,
    detail,
    detailFetching,
    stream,
    activeTurnId,
    activeTurnOwner: undefined,
    isStreaming,
    hasChatRoom: false,
    chatRoomViewerId: undefined,
    questionRouting,
    sendMessage,
    enqueueLocalPending,
    getSendSettings: () => ({ modelKey, routeId, effort, fastMode }),
  });

  // A running turn can't switch into plan mode: a `/plan` steer would run as a normal message.
  const steer = React.useMemo(() => ({
    ...queue,
    handleSteer: (text: string, meta?: ComposerSubmitMeta, opts?: Parameters<typeof queue.handleSteer>[2]) => {
      if (allowPlanMode && meta?.planMode) {
        toast.info("Plan mode starts with a new turn. Send /plan once the thread is idle.");
        return;
      }
      queue.handleSteer(text, meta, opts);
    },
  }), [queue, allowPlanMode]);

  return {
    sendMessage,
    handleSubmit,
    steer,
    isSubmitting: sendTurn.isPending,
  };
}
