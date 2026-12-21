import { useComposerStore } from "../stores/composer-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import type { TurnAttachment, TurnReplyRef } from "../protocol/targets";

/**
 * The composer text for a refused plan request (review v4 H2). The view passes the person's
 * exact draft (`composerText`) and that is restored verbatim. Without it, the plan's prompt is
 * the text after the composer stripped `/plan `, so `/plan ` + prompt always parses back as a
 * plan with the same prompt, even when the prompt itself starts with `/plan` or `/plan.md`.
 */
export function planDraftText(prompt: string, composerText?: string): string {
  if (composerText !== undefined && composerText.trim()) return composerText;
  return `/plan ${prompt}`;
}

/**
 * Puts a refused plan request back for its own thread (TON-349 review v3/v4 H2, M12), from the
 * send mutation's hook-level onError, so it runs even after the view that sent it unmounted: the
 * optimistic turn goes away, and the thread's draft becomes the exact plan text (with its
 * uploads and its quoted message) unless the person already typed something new there. A retry
 * from that draft plans again, quoting the same message.
 */
export function restoreRefusedPlanSend(args: {
  threadId: string;
  prompt: string;
  composerText?: string;
  attachments?: readonly TurnAttachment[];
  replyTo?: TurnReplyRef;
  replyToRejected?: boolean;
  optimisticId?: string;
}): void {
  const { threadId, optimisticId } = args;
  if (optimisticId) useThreadStreamStore.getState().removeOptimisticTurn(threadId, optimisticId);
  const composer = useComposerStore.getState();
  if ((composer.draftsByThread[threadId] ?? "").trim()) return;
  const uploads = args.attachments?.filter((a) => a.kind !== "skill");
  composer.restoreDraft(threadId, planDraftText(args.prompt, args.composerText), uploads && uploads.length > 0 ? uploads : undefined);
  // The quote comes back too, unless the server rejected it or a new one was picked meanwhile.
  if (args.replyTo && !args.replyToRejected && !composer.replyToByThread[threadId]) {
    composer.setReplyTo(threadId, args.replyTo);
  }
}
