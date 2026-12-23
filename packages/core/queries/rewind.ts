import type { RewindTurnResult } from "../protocol/fleet";
import { clipboardRanges } from "../stores/clipboard-ranges";
import { movePasted } from "../stores/pasted-parts";
import { useComposerStore } from "../stores/composer-store";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";

const PLAN_TOKEN_RE = /^\s*\/plan(?=\s|$)/i;
const OUTCOME_KICKOFF_RE = /^\s*New outcome:\s*/i;

/**
 * The text a rewound message goes back into the composer as: plan-mode messages keep their
 * leading `/plan` so resending them plans again (the composer reads plan mode from the text);
 * an outcome command goes back as `/outcomes new <goal>` (TON-176).
 */
export function rewoundDraftText(result: Pick<RewindTurnResult, "userMessage" | "planMode" | "intent">): string {
  const text = result.userMessage ?? "";
  if (result.intent === "outcome_new") {
    return `/outcomes new ${text.replace(OUTCOME_KICKOFF_RE, "").trim()}`;
  }
  if (!result.planMode || PLAN_TOKEN_RE.test(text)) return text;
  // An indented first line goes on a line of its own, so that it stays indented.
  return `/plan${text.trim() && /^\s/.test(text) ? "\n" : " "}${text}`;
}

/**
 * Local state after a conversation was rewound (TON-128, TON-129). Runs from the rewind
 * mutation's own `onSuccess`, which TanStack calls even after the message row that started
 * the rewind unmounted (the transcript is trimmed before the per-call callbacks would run):
 * - queued "Next step" messages sent into the removed turns are forgotten, so they can never
 *   be sent again by this or a later page load;
 * - the removed message and its attachments go back in the thread's composer, in front of
 *   anything already typed there.
 */
export function applyRewindResult(threadId: string, result: RewindTurnResult): void {
  const removed = [result.turnId, ...(result.removedTurnIds ?? [])].filter(Boolean);
  useThreadInteractionStore.getState().dropSteersForTurns(threadId, removed);
  const composer = useComposerStore.getState();
  const pendingReply = composer.replyToByThread[threadId];
  if (pendingReply && removed.includes(pendingReply.turnId)) {
    composer.clearReplyTo(threadId);
  }
  const text = rewoundDraftText(result);
  const attachments = result.attachments ?? [];
  if (text.trim() || attachments.length > 0) {
    const original = result.userMessage ?? "";
    const pasted = clipboardRanges(original, attachments);
    composer.restoreDraft(threadId, text, attachments.filter((a) => a.kind !== "clipboard"),
      movePasted({ text: original, pasted }, text, 0));
  }
  if (result.replyTo && !removed.includes(result.replyTo.turnId)) {
    composer.setReplyTo(threadId, result.replyTo);
  }
}
