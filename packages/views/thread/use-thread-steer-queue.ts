import * as React from "react";
import {
  EMPTY_ATTACHMENTS,
  EMPTY_STEER_QUEUE,
  isQueuedSendResponse,
  isSteeredTurnResponse,
  newId,
  useCancelSteer,
  useComposerStore,
  useRememberQueuedMessage,
  useSendTurn,
  useSteerTurn,
  useThreadInteractionStore,
  useThreadStreamStore,
  type EffortLevel,
  type HarnessId,
  type PermissionMode,
  type ThreadDetail,
  type ThreadStreamState,
  type TurnAttachment,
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
  settleRestoredSteers,
  shouldAutoFlushLocalSteers,
  type QueuedSteer,
} from "./steer-queue";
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
  restoreToComposer: (text: string, restoredAttachments?: TurnAttachment[]) => void;
  enqueueLocalPending: (
    targetThreadId: string,
    text: string,
    attachments?: TurnAttachment[],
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
  restoreToComposer,
  enqueueLocalPending,
  getSendSettings,
}: UseThreadSteerQueueParams) {
  const sendTurn = useSendTurn();
  const rememberQueued = useRememberQueuedMessage();
  const steerTurn = useSteerTurn();
  const cancelSteer = useCancelSteer();
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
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
      sendTurn.mutate(
        {
          threadId: targetThreadId,
          input: {
            message: merged.text,
            attachments:
              merged.attachments && merged.attachments.length > 0
                ? merged.attachments
                : undefined,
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
        },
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
                          text: trimmed,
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
            restoreToComposer(merged.text, merged.attachments);
            toast.error(err.message);
          },
        },
      );
    },
    [sendTurn, rememberQueued, restoreToComposer],
  );

  const handleSteer = (
    text: string,
    meta?: ComposerSubmitMeta,
    options?: { fromComposer?: boolean; attachments?: TurnAttachment[] },
  ) => {
    if (!threadId) return;
    const targetThreadId = threadId;
    const trimmed = text.trim();
    const fromComposer = options?.fromComposer ?? true;
    const composer = useComposerStore.getState();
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
    const combinedAttachments = [...baseAttachments, ...skillAttachments];
    const steerAttachments =
      combinedAttachments.length > 0 ? combinedAttachments : undefined;
    if (!trimmed && !steerAttachments) return;
    if (
      fromComposer &&
      trimmed &&
      questionRouting.answerAsOther &&
      questionRouting.submitText(trimmed)
    ) {
      clearDraft(targetThreadId);
      return;
    }
    // A workstream (TON-228): another member's turn takes no steer from you, so the message goes
    // through the send route, which steers your own live turn or queues it on the server where
    // every member sees it. Delegate before clearing composer state so a blocked funding gate
    // keeps the user's draft and attachments intact (TON-295).
    if (hasChatRoom && activeTurnOwner && chatRoomViewerId && activeTurnOwner !== chatRoomViewerId) {
      sendMessage(trimmed, {
        fromComposer,
        attachments: fromComposer ? skillAttachments : steerAttachments,
        planMode: meta?.planMode ?? false,
        intent: meta?.intent,
        skipOptimistic: true,
      });
      return;
    }

    if (fromComposer) {
      clearDraft(targetThreadId);
      if (steerAttachments) clearAttachments(targetThreadId);
      if (composer.planMode) composer.setPlanMode(false);
    }

    // If messages are already held locally waiting for a draining turn to settle,
    // append here so all pending messages merge into ONE combined turn.
    const existingLocal = (
      useThreadInteractionStore.getState().steerQueueByThread[targetThreadId] ?? []
    ).some((q) => q.localOnly && q.acknowledgedAt === undefined);
    if (existingLocal) {
      enqueueLocalPending(targetThreadId, trimmed, steerAttachments);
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
    useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
      id,
      text: trimmed,
      attachments: steerAttachments,
      turnId,
      baseline,
      status: "sending",
      createdAt: Date.now(),
    });
    steerTurn.mutate(
      {
        threadId: targetThreadId,
        text: trimmed,
        attachments: steerAttachments,
        intent: meta?.intent,
      },
      {
        onSuccess: (receipt) => {
          if (steerAttachments && receipt?.steerId) {
            useThreadStreamStore
              .getState()
              .rememberSteerAttachments(
                targetThreadId,
                [receipt.steerId, `${receipt.turnId ?? turnId ?? ""}:${trimmed}`],
                steerAttachments,
              );
          }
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
            flushLocalQueued(targetThreadId);
            return;
          }
          useThreadInteractionStore.getState().removeSteer(targetThreadId, id);
          restoreToComposer(trimmed, steerAttachments);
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

  // Queued messages restored from storage are never sent on their own (TON-129): another tab
  // or browser may have rewound the conversation or consumed them meanwhile. Once the server
  // detail is in (not a disk snapshot), drop the ones whose turn is gone and put the rest
  // back in the composer, unless the server says their turn is still live.
  React.useLayoutEffect(() => {
    if (threadId) useThreadInteractionStore.getState().markSteersRestored(threadId);
  }, [threadId]);
  const serverDetailLoaded = Boolean(
    detail && stream && !stream.hydratedFromSnapshot && !detailFetching,
  );
  React.useEffect(() => {
    if (!threadId || !serverDetailLoaded || !detail) return;
    const interactions = useThreadInteractionStore.getState();
    let queue = interactions.steerQueueByThread[threadId] ?? [];
    if (!queue.some((q) => q.restored && q.acknowledgedAt === undefined)) return;
    // Settle what the stream already shows as delivered first (effect order independent).
    const fresh = useThreadStreamStore.getState().threads[threadId];
    const acked = acknowledgeSteers(
      queue,
      (turnId) => fresh?.turnsById[turnId]?.steers,
      Date.now(),
      collectDeliveredSteerIds(fresh),
    );
    if (acked) {
      interactions.setSteerQueue(threadId, acked);
      queue = acked;
    }
    const known = new Set((detail.turns ?? []).map((t) => t.id));
    const streamTurns = fresh?.turnsById ?? {};
    const oldestIndex = detail.oldestTurnIndex ?? 1;
    const { drop, toComposer } = settleRestoredSteers(queue, {
      liveActiveTurnId,
      turnExists: (turnId) => {
        if (known.has(turnId) || turnId in streamTurns) return true;
        // The detail only holds the newest turns: a turn older than its window may still
        // exist, so only a thread with no older history proves the turn is gone.
        return Boolean(detail.hasMoreTurns) && oldestIndex > 1;
      },
    });
    if (drop.length === 0 && toComposer.length === 0) return;
    const settledIds = new Set([...drop, ...toComposer].map((q) => q.id));
    useThreadInteractionStore
      .getState()
      .setSteerQueue(threadId, (prev) => prev.filter((q) => !settledIds.has(q.id)));
    if (toComposer.length > 0) {
      const merged = mergeQueuedSteers(toComposer);
      restoreToComposer(merged.text, merged.attachments);
      toast.message("Unsent message moved back to the composer");
    }
  }, [threadId, serverDetailLoaded, detail, liveActiveTurnId, steerQueue, restoreToComposer]);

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
        restoreToComposer(merged.text, merged.attachments);
        toast.message("Turn stopped — queued messages moved back to composer");
      } else {
        sendMessage(merged.text, {
          fromComposer: false,
          attachments: merged.attachments,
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
    restoreToComposer,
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
      cancelSteer.mutate(
        { threadId, steerId: item.steerId },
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
      if (!ok) return;
      dismissQueued(item.id);
      restoreToComposer(item.text, item.attachments);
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
    if (queuedOnServer.length > 1) {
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
        attachments: merged.attachments,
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
