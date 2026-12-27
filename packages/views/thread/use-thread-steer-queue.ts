import * as React from "react";
import {
  withClipboardRanges,
  EMPTY_ATTACHMENTS,
  EMPTY_STEER_QUEUE,
  confirmLocalSteer,
  draftAt,
  isIncomplete,
  isQueuedSendResponse,
  registerLocalSteer,
  isSteeredTurnResponse,
  newId,
  onAnswer,
  returnMessage,
  useCancelSteer,
  useComposerStore,
  useRememberQueuedMessage,
  useSendTurn,
  useSteerTurn,
  useThreadInteractionStore,
  useThreadStreamStore,
  type EffortLevel,
  type HarnessId,
  type PastedPart,
  type PermissionMode,
  type ThreadDetail,
  type ThreadStreamState,
  type TurnAttachment,
  type TurnReplyRef,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import type { ComposerSubmitMeta } from "../composer/composer-logic";
import {
  STEER_ROW_EXIT_MS,
  STEER_ROW_MIN_VISIBLE_MS,
  acknowledgeSteers,
  collectDeliveredSteerIds,
  findUndeliveredSteers,
  mergeQueuedSteers,
  shouldAutoFlushLocalSteers,
  type QueuedSteer,
} from "./steer-queue";
import { useRestoredSteerSettlement } from "./use-restored-steer-settlement";
import { errorCode, type SendMessageOptions } from "./use-thread-send";

export interface SteerFlushSettings {
  harness?: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  permissionMode?: PermissionMode;
}

export interface UseThreadSteerQueueParams {
  threadId: string | undefined;
  detail: ThreadDetail | undefined;
  detailFetching: boolean;
  stream: ThreadStreamState | undefined;
  activeTurnId: string | null;
  activeTurnOwner: string | undefined;
  isStreaming: boolean;
  hasChatRoom: boolean;
  chatRoomViewerId: string | undefined;
  questionRouting: {
    answerAsOther: boolean;
    submitText: (text: string) => boolean;
  };
  sendMessage: (text: string, options?: SendMessageOptions) => void;
  enqueueLocalPending: (
    targetThreadId: string,
    text: string,
    attachments?: TurnAttachment[],
    replyTo?: TurnReplyRef,
    pasted?: readonly PastedPart[],
  ) => void;
  /** Override model/effort settings used when flushing local steers (e.g. SideThreadView). */
  getSendSettings?: () => SteerFlushSettings;
}

export function useThreadSteerQueue({
  threadId,
  detail,
  detailFetching,
  stream,
  activeTurnId,
  activeTurnOwner,
  isStreaming,
  hasChatRoom,
  chatRoomViewerId,
  questionRouting,
  sendMessage,
  enqueueLocalPending,
  getSendSettings,
}: UseThreadSteerQueueParams) {
  const sendTurn = useSendTurn();
  const rememberQueued = useRememberQueuedMessage();
  const steerTurn = useSteerTurn();
  const cancelSteer = useCancelSteer();
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const clearReplyTo = useComposerStore((s) => s.clearReplyTo);
  const getSendSettingsRef = React.useRef(getSendSettings);
  getSendSettingsRef.current = getSendSettings;

  // Cross-navigation queued steers
  const steerQueue = useThreadInteractionStore((s) =>
    threadId ? (s.steerQueueByThread[threadId] ?? EMPTY_STEER_QUEUE) : EMPTY_STEER_QUEUE,
  );

  const updateQueued = React.useCallback(
    (id: string, patch: Partial<QueuedSteer>) => {
      if (!threadId) return;
      useThreadInteractionStore.getState().updateSteer(threadId, id, patch);
    },
    [threadId],
  );

  /** Start a row's exit animation; the cleanup effect below removes it. */
  const dismissQueued = React.useCallback(
    (id: string) => updateQueued(id, { acknowledgedAt: Date.now(), busy: false }),
    [updateQueued],
  );

  // Flush all locally-queued messages as ONE combined message once the thread settles.
  // Rows stay mounted in place (`busy: true`) while the request is in flight so the
  // Next step bar never collapses/remounts and no optimistic turn flashes or jumps.
  const localFlushInFlightRef = React.useRef(false);
  /** The thread on screen, or none once this view is gone. */
  const shownThreadRef = React.useRef<string | undefined>(undefined);
  React.useLayoutEffect(() => {
    shownThreadRef.current = threadId;
    return () => {
      shownThreadRef.current = undefined;
    };
  }, [threadId]);
  const [localFlushBackoffMs, setLocalFlushBackoffMs] = React.useState(0);
  const flushLocalQueued = React.useCallback(
    (targetThreadId: string, opts?: { manual?: boolean }) => {
      if (localFlushInFlightRef.current) return;
      const queue =
        useThreadInteractionStore.getState().steerQueueByThread[targetThreadId] ?? [];
      // Rows queued before this page showed the thread are only sent on an explicit
      // "Send now"; otherwise they are settled against the server first (TON-129).
      const pending = queue.filter(
        (q) =>
          q.localOnly &&
          q.acknowledgedAt === undefined &&
          !q.busy &&
          !isIncomplete(q.pasted) &&
          (opts?.manual || !q.restored),
      );
      if (pending.length === 0) return;
      localFlushInFlightRef.current = true;
      const merged = mergeQueuedSteers(pending);
      const pendingIds = new Set(pending.map((p) => p.id));
      useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
        prev.map((q) => (pendingIds.has(q.id) ? { ...q, busy: true } : q)),
      );

      const composer = useComposerStore.getState();
      const settings = getSendSettingsRef.current?.();
      onAnswer(
        sendTurn.mutateAsync({
          threadId: targetThreadId,
          input: {
            message: merged.text,
            attachments:
              merged.attachments && merged.attachments.length > 0
                ? merged.attachments
                : undefined,
            replyTo: merged.replyTo,
            ...(settings
              ? {
                  harness: settings.harness,
                  modelKey: settings.modelKey,
                  routeId: settings.routeId,
                  effort: settings.effort,
                  fastMode: settings.fastMode,
                  permissionMode: settings.permissionMode,
                }
              : {
                  harness: composer.harness,
                  modelKey: composer.modelKey,
                  routeId: composer.routeId,
                  effort: composer.effort,
                  fastMode: composer.fastMode,
                  permissionMode: composer.permissionMode,
                }),
            planMode: false,
          },
        }),
        {
          onSuccess: (res) => {
            localFlushInFlightRef.current = false;
            setLocalFlushBackoffMs(0);
            if (isSteeredTurnResponse(res)) {
              // Server routed the message into the live turn: promote the primary row
              // in place (same React key → zero collapse/remount flicker).
              const primaryId = pending[0]!.id;
              const extraIds = new Set(pending.slice(1).map((p) => p.id));
              const trimmed = merged.text.trim();
              if (merged.attachments && merged.attachments.length > 0) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(
                    targetThreadId,
                    [res.steerId, `${res.turnId}:${trimmed}`],
                    [...merged.attachments],
                  );
              }
              const turnSteers =
                useThreadStreamStore.getState().threads[targetThreadId]?.turnsById[res.turnId]
                  ?.steers ?? [];
              useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
                prev
                  .filter((q) => !extraIds.has(q.id))
                  .map((q) =>
                    q.id === primaryId
                      ? {
                          ...q,
                          text: merged.text,
                          pasted: merged.pasted,
                          attachments: merged.attachments,
                          turnId: res.turnId,
                          baseline: turnSteers.filter((s) => s.trim() === trimmed).length,
                          steerId: res.steerId,
                          status: res.status === "delivered" ? "delivered" : "queued",
                          localOnly: undefined,
                          busy: false,
                        }
                      : q,
                  ),
              );
              return;
            }
            if (isQueuedSendResponse(res)) {
              // Server queued the flushed message in a workstream (TON-228, TON-295): record it
              // in the thread's server queue before dropping the local rows so it never vanishes.
              rememberQueued(res.queued);
              useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
                prev.filter((q) => !pendingIds.has(q.id)),
              );
              return;
            }
            // Started a new turn: clear the flushed local rows now that the turn exists.
            useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
              prev.filter((q) => !pendingIds.has(q.id)),
            );
          },
          onError: (err) => {
            localFlushInFlightRef.current = false;
            if (errorCode(err) === "turn_already_active" || errorCode(err) === "turn_owner_only") {
              // Live turn is still tearing down or closed its stdin: keep the exact same
              // rows quietly in place and wait until idle (or bounded backoff if idle).
              useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
                prev.map((q) =>
                  pendingIds.has(q.id) ? { ...q, busy: false, localOnly: true } : q,
                ),
              );
              setLocalFlushBackoffMs((prev) =>
                prev === 0 ? 1200 : Math.min(prev * 2, 8000),
              );
              if (opts?.manual) {
                toast.message("Waiting for the running turn to settle before sending");
              }
              return;
            }
            useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
              prev.filter((q) => !pendingIds.has(q.id)),
            );
            returnMessage(
              targetThreadId,
              merged,
              merged.attachments,
              errorCode(err) === "invalid_reply_to" ? undefined : merged.replyTo,
            );
            toast.error(err.message);
          },
        },
      );
    },
    [sendTurn, rememberQueued],
  );

  const handleSteer = (
    text: string,
    meta?: ComposerSubmitMeta,
    options?: {
      fromComposer?: boolean;
      attachments?: TurnAttachment[];
      replyTo?: TurnReplyRef;
      pasted?: readonly PastedPart[];
    },
  ) => {
    if (!threadId) return;
    const targetThreadId = threadId;
    // Only to match what the stream shows: the message keeps the indentation of its first line.
    const trimmed = text.trim();
    const fromComposer = options?.fromComposer ?? true;
    const composer = useComposerStore.getState();
    const pasted = meta?.pasted ?? options?.pasted;
    const written = fromComposer ? draftAt(composer, targetThreadId) : { text, pasted };
    const replyTo = fromComposer
      ? (composer.replyToByThread[targetThreadId] ?? undefined)
      : options?.replyTo;
    const baseAttachments = fromComposer
      ? (composer.attachmentsByThread[threadId] ?? EMPTY_ATTACHMENTS).filter(
          (a) => a.kind !== "skill",
        )
      : (options?.attachments ?? []);
    const skillAttachments: TurnAttachment[] = (meta?.skills ?? []).map((sk) => ({
      id: `skill:${sk.name}`,
      kind: "skill",
      name: sk.name,
      path: sk.path,
    }));
    const combinedAttachments = withClipboardRanges(text, pasted, [...baseAttachments, ...skillAttachments]);
    const steerAttachments = combinedAttachments.length ? combinedAttachments : undefined;
    if (!trimmed && !steerAttachments) return;
    if (
      fromComposer &&
      trimmed &&
      !meta?.planMode && questionRouting.answerAsOther && // a /plan is never an answer
      questionRouting.submitText(trimmed)
    ) {
      clearDraft(targetThreadId);
      clearReplyTo(targetThreadId);
      return;
    }
    // A plan is always a turn of its own: it waits behind the running one (TON-535).
    // A workstream (TON-228): another member's turn takes no steer from you, so the message goes
    // through the send route, which steers your own live turn or queues it on the server where
    // every member sees it. Delegate before clearing composer state so a blocked funding gate
    // keeps the user's draft and attachments intact (TON-295).
    if (meta?.planMode || (hasChatRoom && activeTurnOwner && chatRoomViewerId && activeTurnOwner !== chatRoomViewerId)) {
      sendMessage(text, {
        fromComposer,
        pasted,
        attachments: fromComposer ? skillAttachments : steerAttachments,
        planMode: meta?.planMode,
        intent: meta?.intent,
        replyTo: fromComposer ? undefined : replyTo,
        skipOptimistic: !meta?.planMode,
      });
      return;
    }

    if (fromComposer) {
      clearDraft(targetThreadId);
      if (steerAttachments) clearAttachments(targetThreadId);
      clearReplyTo(targetThreadId);
      // With its own settings this is a thread beside the page: the composer's plan mode is the page's.
      if (composer.planMode && !getSendSettings) composer.setPlanMode(false);
    }

    // If messages are already held locally waiting for a draining turn to settle,
    // append here so all pending messages merge into ONE combined turn.
    const existingLocal = (
      useThreadInteractionStore.getState().steerQueueByThread[targetThreadId] ?? []
    ).some((q) => q.localOnly && q.acknowledgedAt === undefined);
    if (existingLocal) {
      enqueueLocalPending(targetThreadId, text, steerAttachments, replyTo, pasted);
      return;
    }

    const turnId = activeTurnId;
    const baseline = turnId
      ? (stream?.turnsById[turnId]?.steers ?? []).filter(
          (s) => s.trim() === trimmed,
        ).length
      : 0;
    const id = newId();
    if (steerAttachments && turnId) {
      useThreadStreamStore
        .getState()
        .rememberSteerAttachments(
          targetThreadId,
          [`${turnId}:${trimmed}`],
          steerAttachments,
        );
    }
    // The steer's entrance belongs to this tab's send (in memory only, TON-335).
    registerLocalSteer(targetThreadId, id, trimmed);
    useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
      id,
      text,
      pasted,
      attachments: steerAttachments,
      replyTo,
      turnId,
      baseline,
      status: "sending",
      createdAt: Date.now(),
    });
    onAnswer(
      steerTurn.mutateAsync({
        threadId: targetThreadId,
        text,
        attachments: steerAttachments,
        intent: meta?.intent,
        replyTo,
      }),
      {
        onSuccess: (receipt) => {
          if (isQueuedSendResponse(receipt)) {
            useThreadInteractionStore.getState().removeSteer(targetThreadId, id);
            return;
          }
          if (steerAttachments && receipt?.steerId) {
            useThreadStreamStore
              .getState()
              .rememberSteerAttachments(
                targetThreadId,
                [receipt.steerId, `${receipt.turnId ?? turnId ?? ""}:${trimmed}`],
                steerAttachments,
              );
          }
          if (receipt?.steerId) confirmLocalSteer(id, receipt.steerId);
          useThreadInteractionStore.getState().updateSteer(targetThreadId, id, {
            status: receipt?.status === "delivered" ? "delivered" : "queued",
            steerId: receipt?.steerId,
            turnId: receipt?.turnId ?? turnId,
          });
        },
        onError: (err) => {
          if (errorCode(err) === "turn_owner_only") {
            // Another member's turn: hold the row locally; it sends once the thread is idle.
            useThreadInteractionStore.getState().updateSteer(targetThreadId, id, {
              status: "queued",
              localOnly: true,
              steerId: undefined,
            });
            return;
          }
          if (
            errorCode(err) === "no_active_turn" ||
            /stdin closed|broken pipe|turn input channel closed|already cancelled/i.test(
              err.message,
            )
          ) {
            // Turn finished or closed stdin meanwhile: keep the exact same row in place as
            // localOnly (zero collapse/remount flicker) and attempt one in-place flush.
            useThreadInteractionStore.getState().updateSteer(targetThreadId, id, {
              status: "queued",
              localOnly: true,
              steerId: undefined,
            });
            // From another page it would go out with the model chosen there: it waits here.
            if (shownThreadRef.current === targetThreadId) flushLocalQueued(targetThreadId);
            return;
          }
          useThreadInteractionStore.getState().removeSteer(targetThreadId, id);
          returnMessage(
            targetThreadId,
            written,
            steerAttachments,
            errorCode(err) === "invalid_reply_to" ? undefined : replyTo,
          );
          toast.error(err.message);
        },
      },
    );
  };

  // Reset retry backoff whenever streaming state or thread changes.
  React.useEffect(() => {
    setLocalFlushBackoffMs(0);
  }, [threadId, isStreaming]);

  // Queued steers persist across reloads; until this thread's detail and stream have
  // loaded, "no active turn" only means "not loaded yet", so hold the queue.
  const steerStateReady = Boolean(detail && stream);
  const liveActiveTurnId =
    detail?.liveActive && detail.activeTurnId ? detail.activeTurnId : null;

  React.useEffect(() => {
    if (!threadId) return;
    if (!shouldAutoFlushLocalSteers(steerQueue, { ready: steerStateReady, isStreaming })) {
      return;
    }
    const delayMs = localFlushBackoffMs > 0 ? localFlushBackoffMs : 150;
    const timer = window.setTimeout(() => flushLocalQueued(threadId), delayMs);
    return () => window.clearTimeout(timer);
  }, [threadId, steerStateReady, steerQueue, isStreaming, localFlushBackoffMs, flushLocalQueued]);

  // Delivered once the stream shows the steer on its turn (turn_steered, including mergedSteerIds)
  React.useEffect(() => {
    if (!threadId || steerQueue.length === 0) return;
    const next = acknowledgeSteers(
      steerQueue,
      (turnId) => stream?.turnsById[turnId]?.steers,
      Date.now(),
      collectDeliveredSteerIds(stream),
    );
    if (next) {
      useThreadInteractionStore.getState().setSteerQueue(threadId, next);
    }
  }, [threadId, stream, steerQueue]);

  useRestoredSteerSettlement({
    threadId,
    detail,
    detailFetching,
    stream,
    liveActiveTurnId,
    steerQueue,
  });

  // When a turn ends without consuming queued steers, combine them and send together
  // (or restore to composer if the turn was explicitly cancelled).
  React.useEffect(() => {
    if (!threadId || !steerStateReady) return;
    const undelivered = findUndeliveredSteers(steerQueue, activeTurnId, liveActiveTurnId);
    if (undelivered.length === 0) return;
    const timer = window.setTimeout(() => {
      const currentQueue =
        useThreadInteractionStore.getState().steerQueueByThread[threadId] ?? [];
      const still = findUndeliveredSteers(currentQueue, activeTurnId, liveActiveTurnId);
      if (still.length === 0) return;
      const stillIds = new Set(still.map((s) => s.id));
      useThreadInteractionStore.getState().setSteerQueue(threadId, (queue) =>
        queue.filter((q) => !stillIds.has(q.id)),
      );
      const merged = mergeQueuedSteers(still);
      const lastTurnId = still[still.length - 1]?.turnId;
      const lastTurnStatus = lastTurnId
        ? useThreadStreamStore.getState().threads[threadId]?.turnsById[lastTurnId]?.status
        : undefined;
      if (lastTurnStatus === "cancelled") {
        returnMessage(threadId, merged, merged.attachments, merged.replyTo);
        toast.message("Turn stopped — queued messages moved back to composer");
      } else {
        sendMessage(merged.text, {
          fromComposer: false,
          pasted: merged.pasted,
          attachments: merged.attachments,
          replyTo: merged.replyTo,
          skipOptimistic: true,
        });
      }
    }, 1200);
    return () => window.clearTimeout(timer);
  }, [
    threadId,
    steerStateReady,
    steerQueue,
    activeTurnId,
    liveActiveTurnId,
    sendMessage,
  ]);

  // Leaving rows: keep them visible briefly, then let them collapse out
  React.useEffect(() => {
    if (!threadId) return;
    const leaving = steerQueue.filter((item) => item.acknowledgedAt !== undefined);
    if (leaving.length === 0) return;
    const timers = leaving.map((item) =>
      window.setTimeout(
        () => useThreadInteractionStore.getState().removeSteer(threadId, item.id),
        Math.max(
          STEER_ROW_EXIT_MS + 20,
          STEER_ROW_MIN_VISIBLE_MS - (Date.now() - item.createdAt),
        ),
      ),
    );
    return () => timers.forEach((t) => window.clearTimeout(t));
  }, [threadId, steerQueue]);

  /** Withdraw a queued steer (locally or on the server); resolves false if already consumed. */
  const withdrawSteer = React.useCallback(
    (item: QueuedSteer, onDone: (ok: boolean) => void) => {
      if (!threadId) {
        onDone(false);
        return;
      }
      if (item.localOnly || !item.steerId) {
        onDone(true);
        return;
      }
      updateQueued(item.id, { busy: true });
      onAnswer(
        cancelSteer.mutateAsync({ threadId, steerId: item.steerId }),
        {
          onSuccess: () => onDone(true),
          onError: (err) => {
            updateQueued(item.id, { busy: false });
            toast.error(
              errorCode(err) === "steer_not_found" ||
                errorCode(err) === "steer_delivered" ||
                errorCode(err) === "already_delivered"
                ? "Already delivered to the agent"
                : err.message,
            );
            onDone(false);
          },
        },
      );
    },
    [threadId, cancelSteer, updateQueued],
  );

  const handleEditQueued = (item: QueuedSteer) =>
    withdrawSteer(item, (ok) => {
      if (!ok || !threadId) return;
      dismissQueued(item.id);
      returnMessage(threadId, item, item.attachments, item.replyTo);
    });

  const handleRemoveQueued = (item: QueuedSteer) =>
    withdrawSteer(item, (ok) => {
      if (ok) dismissQueued(item.id);
    });

  // Never cancel/kill the running turn or its subagents when clicking ↑:
  // merge & flush locally-queued rows, or cleanly cancel-then-remerge multiple server-queued steers.
  const handleSendNowQueued = async (item: QueuedSteer) => {
    if (!threadId) return;
    if (item.localOnly) {
      flushLocalQueued(threadId, { manual: true });
      return;
    }
    const queuedOnServer = steerQueue.filter(
      (q) => !q.localOnly && q.acknowledgedAt === undefined && q.status === "queued" && q.steerId,
    );
    // Taking back one whose pasted text was not kept would lose it: then they stay as they are.
    if (queuedOnServer.length > 1 && !queuedOnServer.some((q) => isIncomplete(q.pasted))) {
      for (const q of queuedOnServer) updateQueued(q.id, { busy: true });
      const results = await Promise.allSettled(
        queuedOnServer.map((q) =>
          cancelSteer.mutateAsync({ threadId, steerId: q.steerId! }),
        ),
      );
      const alreadyDelivered = results.some(
        (r) =>
          r.status === "rejected" &&
          (errorCode(r.reason) === "already_delivered" ||
            errorCode(r.reason) === "steer_delivered"),
      );
      if (alreadyDelivered) {
        for (const q of queuedOnServer) updateQueued(q.id, { busy: false });
        toast.message("Already delivered to the agent");
        return;
      }
      const merged = mergeQueuedSteers(queuedOnServer);
      for (const q of queuedOnServer) dismissQueued(q.id);
      handleSteer(merged.text, undefined, {
        fromComposer: false,
        pasted: merged.pasted,
        attachments: merged.attachments,
        replyTo: merged.replyTo,
      });
      return;
    }
    toast.message("Queued — the agent reads it at its next step");
  };

  return {
    steerQueue,
    handleSteer,
    handleEditQueued,
    handleRemoveQueued,
    handleSendNowQueued,
  };
}
