import * as React from "react";
import {
  returnMessage,
  useThreadInteractionStore,
  useThreadStreamStore,
  type ThreadDetail,
  type ThreadStreamState,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import {
  acknowledgeSteers,
  collectDeliveredSteerIds,
  mergeQueuedSteers,
  settleRestoredSteers,
  type QueuedSteer,
} from "./steer-queue";

/**
 * Settles queued steers restored from persistent storage on page load against the server's live
 * thread detail so they are never replayed blindly across reloads (TON-129).
 */
export function useRestoredSteerSettlement({
  threadId,
  detail,
  detailFetching,
  stream,
  liveActiveTurnId,
  steerQueue,
}: {
  threadId: string | undefined;
  detail: ThreadDetail | undefined;
  detailFetching: boolean;
  stream: ThreadStreamState | undefined;
  liveActiveTurnId: string | null;
  steerQueue: readonly QueuedSteer[];
}): void {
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
      returnMessage(threadId, merged, merged.attachments, merged.replyTo);
      toast.message("Unsent message moved back to the composer");
    }
  }, [threadId, serverDetailLoaded, detail, liveActiveTurnId, steerQueue]);
}
