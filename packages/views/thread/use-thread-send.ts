import * as React from "react";
import {
  convertLocalSendToSteer,
  EMPTY_ATTACHMENTS,
  clearCloudThreadManuallySlept,
  isQueuedSendResponse,
  isSteeredTurnResponse,
  newId,
  useCancelTurn,
  useCompactThread,
  useComposerStore,
  useRememberQueuedMessage,
  useSendTurn,
  useSteerTurn,
  useThreadInteractionStore,
  useThreadStreamStore,
  type ExecutionTarget,
  type ThreadDetail,
  type TurnAttachment,
  type TurnIntent,
  type TurnReplyRef,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { isOfficialSelection } from "../billing/credits-model";
import { useFundingGate, type FundingNeed } from "../billing/funding-sheet";
import type { ComposerSubmitMeta } from "../composer/composer-logic";
import { planRefusedMessage } from "./plan-send-refusal";

export function errorCode(err: unknown): string | undefined {
  if (err && typeof err === "object" && "code" in err) {
    const code = (err as { code?: unknown }).code;
    return typeof code === "string" ? code : undefined;
  }
  return undefined;
}

export interface SendMessageOptions {
  fromComposer: boolean;
  /** For messages that left the composer earlier (queued steers / skills). */
  attachments?: TurnAttachment[];
  planMode?: boolean;
  /** Sent as a command (TON-176: `/outcomes new`). */
  intent?: TurnIntent;
  /** Earlier message this message replies to (TON-316). */
  replyTo?: TurnReplyRef;
  /** Skip optimistic turn bubble (e.g. flushing an already-visible queued row). */
  skipOptimistic?: boolean;
}

export interface UseThreadSendParams {
  threadId: string | undefined;
  detail: ThreadDetail | undefined;
  targets: readonly ExecutionTarget[];
  activeTurnId: string | null;
  chatRoomViewerId: string | undefined;
  questionRouting: {
    answerAsOther: boolean;
    submitText: (text: string) => boolean;
  };
}

export function useThreadSend({
  threadId,
  detail,
  targets,
  activeTurnId,
  chatRoomViewerId,
  questionRouting,
}: UseThreadSendParams) {
  const sendTurn = useSendTurn();
  const rememberQueued = useRememberQueuedMessage();
  const cancelTurn = useCancelTurn();
  const steerTurn = useSteerTurn();
  const compactThread = useCompactThread();
  const fundingGate = useFundingGate();
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const [fundingNeeds, setFundingNeeds] = React.useState<FundingNeed[]>([]);

  const clearDraft = useComposerStore((s) => s.clearDraft);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const clearReplyTo = useComposerStore((s) => s.clearReplyTo);

  /** Put text (and images / reply reference) back into the composer without losing a current draft. */
  const restoreToComposer = React.useCallback(
    (text: string, restoredAttachments?: TurnAttachment[], restoredReplyTo?: TurnReplyRef) => {
      if (!threadId) return;
      const store = useComposerStore.getState();
      store.restoreDraft(threadId, text, restoredAttachments);
      if (restoredReplyTo && !store.replyToByThread[threadId]) {
        store.setReplyTo(threadId, restoredReplyTo);
      }
    },
    [threadId],
  );

  const enqueueLocalPending = React.useCallback(
    (
      targetThreadId: string,
      text: string,
      attachments?: TurnAttachment[],
      replyTo?: TurnReplyRef,
    ) => {
      const trimmed = text.trim();
      if (!trimmed && (!attachments || attachments.length === 0)) return;
      useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
        id: newId(),
        text: trimmed,
        attachments: attachments && attachments.length > 0 ? [...attachments] : undefined,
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
    (
      text: string,
      options: SendMessageOptions = {
        fromComposer: true,
      },
    ) => {
      if (!threadId) return;
      const targetThreadId = threadId;
      clearCloudThreadManuallySlept(detail?.thread.parentThreadId || targetThreadId);
      const composer = useComposerStore.getState();
      const planComposerText = composer.draftsByThread[targetThreadId] ?? undefined;

      // Pre-send funding check for Cloud / official model turns.
      const currentTarget = targets.find((t) => t.id === detail?.thread.targetId);
      const runsOnCloud = detail?.thread.runOn === "cloud" || Boolean(currentTarget?.machineId);
      const usesOfficialModel = isOfficialSelection(composer.routeId, composer.modelKey);
      if (runsOnCloud || usesOfficialModel) {
        const missing = fundingGate.checkFunding({ runsOnCloud, usesOfficialModel });
        if (missing.length > 0) {
          if (!options.fromComposer) {
            restoreToComposer(
              text,
              options.attachments && options.attachments.length > 0
                ? options.attachments
                : undefined,
            );
          }
          setFundingNeeds(missing);
          setFundingOpen(true);
          return;
        }
      }
      const baseAttachments = options.fromComposer
        ? (composer.attachmentsByThread[targetThreadId] ?? EMPTY_ATTACHMENTS).filter(
            (a) => a.kind !== "skill",
          )
        : [];
      const extraAttachments = options.attachments ?? [];
      const outgoingAttachments = options.fromComposer
        ? [...baseAttachments, ...extraAttachments]
        : extraAttachments;
      const effectivePlanMode = options.planMode ?? false;
      const replyTo = options.fromComposer
        ? (composer.replyToByThread[targetThreadId] ?? undefined)
        : options.replyTo;

      // Clear composer and paint the user bubble IMMEDIATELY (zero wait on POST /turns).
      if (options.fromComposer) {
        clearDraft(targetThreadId);
        clearAttachments(targetThreadId);
        clearReplyTo(targetThreadId);
        if (composer.planMode) composer.setPlanMode(false);
      }

      const tempTurnId = options.skipOptimistic ? null : `optimistic-${newId()}`;
      if (tempTurnId) {
        useThreadStreamStore.getState().addOptimisticTurn(targetThreadId, {
          id: tempTurnId,
          threadId: targetThreadId,
          userMessage: text,
          attachments:
            outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined,
          harness: composer.harness,
          modelKey: composer.modelKey,
          routeId: composer.routeId,
          effort: composer.effort,
          fastMode: composer.fastMode,
          planMode: effectivePlanMode,
          permissionMode: composer.permissionMode,
          intent: options.intent,
          replyTo,
          // Workstreams draw the sender's avatar on the optimistic bubble too (TON-228).
          senderUserId: chatRoomViewerId,
          status: "running",
          startedAt: new Date().toISOString(),
        });
      }

      sendTurn.mutate(
        {
          threadId: targetThreadId,
          input: {
            message: text,
            attachments:
              outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined,
            harness: composer.harness,
            modelKey: composer.modelKey,
            routeId: composer.routeId,
            effort: composer.effort,
            fastMode: composer.fastMode,
            planMode: effectivePlanMode,
            permissionMode: composer.permissionMode,
            intent: options.intent,
            replyTo,
          },
          // The send's motion bookkeeping settles in the hook, even if this view unmounts (TON-355).
          localSendId: tempTurnId ?? undefined,
          optimisticId: tempTurnId ?? undefined,
          // The exact draft, so a refused plan comes back verbatim (TON-349 v4 H2).
          composerText: options.fromComposer ? planComposerText : undefined,
        },
        {
          onSuccess: (res) => {
            if (isSteeredTurnResponse(res)) {
              // The server routed the message into the live turn: show it pending → delivered.
              const trimmed = text.trim();
              // A send the server turned into a steer keeps its original submission time, so its
              // entrance never restarts after the reply (TON-335). Convert before the optimistic
              // turn is removed, which forgets the send.
              const localSteerId = tempTurnId
                ? convertLocalSendToSteer(targetThreadId, tempTurnId, trimmed, res.steerId)
                : newId();
              if (tempTurnId) {
                useThreadStreamStore
                  .getState()
                  .removeOptimisticTurn(targetThreadId, tempTurnId, res.turnId);
              }
              if (outgoingAttachments.length > 0) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(
                    targetThreadId,
                    [res.steerId, `${res.turnId}:${trimmed}`],
                    [...outgoingAttachments],
                  );
              }
              const turnSteers =
                useThreadStreamStore.getState().threads[targetThreadId]?.turnsById[res.turnId]
                  ?.steers ?? [];
              useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
                id: localSteerId,
                text: trimmed,
                attachments:
                  outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined,
                replyTo,
                turnId: res.turnId,
                baseline: turnSteers.filter((s) => s.trim() === trimmed).length,
                steerId: res.steerId,
                status: res.status === "delivered" ? "delivered" : "queued",
                createdAt: Date.now(),
              });
            } else if (isQueuedSendResponse(res)) {
              // A workstream member's message while someone else's turn runs (TON-228): it
              // waits on the server, shown to everyone under the transcript, and runs next.
              if (tempTurnId) {
                useThreadStreamStore.getState().removeOptimisticTurn(targetThreadId, tempTurnId);
              }
              rememberQueued(res.queued);
            } else if (tempTurnId) {
              useThreadStreamStore
                .getState()
                .replaceOptimisticTurn(targetThreadId, tempTurnId, res);
            }
          },
          onError: (err) => {
            // A refused plan request is restored as `/plan …` by the send hook itself (works
            // after unmount too, TON-349 H2): never queued, steered or restored as plain text.
            if (effectivePlanMode) {
              toast.info(planRefusedMessage(err));
              return;
            }
            // A 409 continues as a /steer of the same send: carry its submission time over before
            // the placeholder goes away, so the fallback steer keeps its entrance (TON-355 L5).
            const fallbackSteerId =
              errorCode(err) === "turn_already_active" && tempTurnId
                ? convertLocalSendToSteer(targetThreadId, tempTurnId, text.trim())
                : undefined;
            if (tempTurnId) {
              useThreadStreamStore
                .getState()
                .removeOptimisticTurn(targetThreadId, tempTurnId);
            }
            // Another member's turn is running (it acts with their models and keys, so it
            // takes no input from us): hold the message and send it once the thread is idle.
            if (errorCode(err) === "turn_owner_only") {
              enqueueLocalPending(
                targetThreadId,
                text,
                outgoingAttachments.length > 0 ? outgoingAttachments : undefined,
                replyTo,
              );
              return;
            }
            // A live turn already owns the thread (e.g. older server without SendOrSteer,
            // or a turn finishing up): seamlessly steer into it, or queue locally to
            // auto-merge & send as soon as the slot frees — never toast 409!
            if (errorCode(err) === "turn_already_active") {
              const trimmed = text.trim();
              const queueId = fallbackSteerId ?? newId();
              const turnId = activeTurnId;
              const baseline = turnId
                ? (
                    useThreadStreamStore.getState().threads[targetThreadId]?.turnsById[turnId]
                      ?.steers ?? []
                  ).filter((s) => s.trim() === trimmed).length
                : 0;
              const att =
                outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined;
              if (att && turnId) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(targetThreadId, [`${turnId}:${trimmed}`], att);
              }
              useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
                id: queueId,
                text: trimmed,
                attachments: att,
                replyTo,
                turnId,
                baseline,
                status: "sending",
                createdAt: Date.now(),
              });
              steerTurn.mutate(
                {
                  threadId: targetThreadId,
                  text: trimmed,
                  attachments: att,
                  replyTo,
                  // The hook links or releases this fallback's identity, even after unmount.
                  fallbackOf:
                    fallbackSteerId && tempTurnId
                      ? { localSteerId: fallbackSteerId, tempId: tempTurnId }
                      : undefined,
                },
                {
                  onSuccess: (receipt) => {
                    if (att && receipt?.steerId) {
                      useThreadStreamStore
                        .getState()
                        .rememberSteerAttachments(
                          targetThreadId,
                          [receipt.steerId, `${receipt.turnId ?? turnId ?? ""}:${trimmed}`],
                          att,
                        );
                    }
                    useThreadInteractionStore.getState().updateSteer(targetThreadId, queueId, {
                      status: receipt?.status === "delivered" ? "delivered" : "queued",
                      steerId: receipt?.steerId,
                      turnId: receipt?.turnId ?? turnId,
                    });
                  },
                  onError: (steerErr) => {
                    // Turn is closing/draining its stdin: keep it queued locally so it
                    // auto-merges with any other queued messages and sends once idle.
                    if (
                      errorCode(steerErr) === "no_active_turn" ||
                      errorCode(steerErr) === "turn_owner_only" ||
                      /stdin closed|broken pipe|turn input channel closed|already cancelled/i.test(
                        steerErr.message,
                      )
                    ) {
                      useThreadInteractionStore.getState().updateSteer(targetThreadId, queueId, {
                        status: "queued",
                        localOnly: true,
                      });
                      return;
                    }
                    useThreadInteractionStore.getState().removeSteer(targetThreadId, queueId);
                    restoreToComposer(
                      text,
                      att,
                      errorCode(steerErr) === "invalid_reply_to" ? undefined : replyTo,
                    );
                    toast.error(steerErr.message);
                  },
                },
              );
              return;
            }
            restoreToComposer(
              text,
              outgoingAttachments.length > 0 ? outgoingAttachments : undefined,
              errorCode(err) === "invalid_reply_to" ? undefined : replyTo,
            );
            toast.error(err.message);
          },
        },
      );
    },
    [
      threadId,
      detail,
      targets,
      fundingGate,
      activeTurnId,
      sendTurn,
      steerTurn,
      clearDraft,
      clearAttachments,
      clearReplyTo,
      restoreToComposer,
      enqueueLocalPending,
      rememberQueued,
      chatRoomViewerId,
    ],
  );

  const handleSend = (text: string, meta?: ComposerSubmitMeta) => {
    if (questionRouting.answerAsOther && questionRouting.submitText(text)) {
      if (threadId) {
        clearDraft(threadId);
        clearReplyTo(threadId);
      }
      return;
    }
    const skillAttachments: TurnAttachment[] = (meta?.skills ?? []).map((sk) => ({
      id: `skill:${sk.name}`,
      kind: "skill",
      name: sk.name,
      path: sk.path,
    }));
    sendMessage(text, {
      fromComposer: true,
      planMode: meta?.planMode ?? false,
      intent: meta?.intent,
      attachments: skillAttachments,
    });
  };

  const handleCancel = () => {
    if (!threadId) return;
    cancelTurn.mutate(threadId, {
      onError: (err) => toast.error(err.message),
    });
  };

  const handleCompact = () => {
    if (!threadId) return;
    compactThread.mutate(threadId, {
      onSuccess: () => toast.success("Compacted thread context"),
      onError: (err) => toast.error(err.message),
    });
  };

  return {
    sendTurn,
    steerTurn,
    sendMessage,
    handleSend,
    handleCancel,
    handleCompact,
    restoreToComposer,
    enqueueLocalPending,
    fundingOpen,
    setFundingOpen,
    fundingNeeds,
    isSubmitting: sendTurn.isPending,
  };
}
