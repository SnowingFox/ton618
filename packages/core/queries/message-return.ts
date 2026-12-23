import type { TurnAttachment, TurnReplyRef } from "../protocol/targets";
import { useComposerStore } from "../stores/composer-store";
import { clipboardRanges } from "../stores/clipboard-ranges";
import type { PastedPart } from "../stores/pasted-parts";
import { useWorkspaceStore } from "../stores/workspace-store";

/**
 * Handles the answer to a person's message, also after the view that sent it is gone: TanStack
 * drops the callbacks given to `mutate()` then, and with them a message that has to come back. An
 * answer that arrives after somebody else signed in is not handled.
 */
export function onAnswer<T>(
  answer: Promise<T>,
  { onSuccess, onError }: { onSuccess?: (result: T) => void; onError?: (error: Error) => void },
): void {
  const user = useWorkspaceStore.getState().lastUserId;
  const here = () => !user || useWorkspaceStore.getState().lastUserId === user;
  answer.then(
    (result) => here() && onSuccess?.(result),
    (error: Error) => here() && onError?.(error),
  );
}

/** A message that was not sent goes back in its composer, in front of what is typed there now. */
export function returnMessage(
  threadId: string,
  message: { text: string; pasted?: readonly PastedPart[] },
  attachments?: readonly TurnAttachment[],
  replyTo?: TurnReplyRef,
): void {
  const composer = useComposerStore.getState();
  const uploads = attachments?.filter((a) => a.kind !== "skill" && a.kind !== "clipboard");
  composer.restoreDraft(threadId, message.text, uploads, message.pasted ?? clipboardRanges(message.text, attachments));
  if (replyTo && !composer.replyToByThread[threadId]) composer.setReplyTo(threadId, replyTo);
}
