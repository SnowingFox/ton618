import { useComposerStore } from "../stores/composer-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import type { TurnAttachment } from "../protocol/targets";

/** The composer text for a refused plan request: `/plan <text>` (never doubled). */
export function withPlanToken(text: string): string {
  return /^\s*\/plan\b/i.test(text) ? text : `/plan ${text}`;
}

/**
 * Puts a refused plan request back for its own thread (TON-349 review v3 H2), from the send
 * mutation's hook-level onError, so it runs even after the view that sent it unmounted: the
 * optimistic turn goes away, and the thread's draft becomes `/plan <text>` (with its uploads)
 * unless the person already typed something new there. A retry from that draft plans again.
 */
export function restoreRefusedPlanSend(
  threadId: string,
  text: string,
  attachments: readonly TurnAttachment[] | undefined,
  optimisticId: string | undefined,
): void {
  if (optimisticId) useThreadStreamStore.getState().removeOptimisticTurn(threadId, optimisticId);
  const composer = useComposerStore.getState();
  if ((composer.draftsByThread[threadId] ?? "").trim()) return;
  const uploads = attachments?.filter((a) => a.kind !== "skill");
  composer.restoreDraft(threadId, withPlanToken(text), uploads && uploads.length > 0 ? uploads : undefined);
}
