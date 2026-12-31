import type { Ton618ApiClient } from "../api/client";
import { draftAt, useComposerStore } from "../stores/composer-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { rewoundDraftText } from "./rewind";
import { onAnswer, returnMessage } from "./message-return";

/** How long after a Stop the page waits to hear how the turn ended. */
const STOP_ANSWER_MS = 30_000;

/** The newest turn that the server knows. */
function lastTurn(threadId: string) {
  const stream = useThreadStreamStore.getState().threads[threadId];
  const id = stream?.turnOrder.findLast((t) => !t.startsWith("optimistic-"));
  return id ? stream?.turnsById[id] : undefined;
}

/** Somebody is writing here: a message that came back would get mixed up with that. */
function composerInUse(threadId: string): boolean {
  const composer = useComposerStore.getState();
  return (
    Boolean(draftAt(composer, threadId).text.trim()) ||
    (composer.attachmentsByThread[threadId]?.length ?? 0) > 0
  );
}

/**
 * A person has pressed Stop here (TON-635). When the turn ends before the agent has read their message, the message goes back
 * in the composer with its files, to be changed, sent or dropped. Not when something is written there already: then the
 * thread's next turn takes the message along, as it does when this page is gone by then.
 */
export function takeBackAfterStop(api: Pick<Ton618ApiClient, "takeBackMessage">, threadId: string): void {
  const stopped = lastTurn(threadId)?.id;
  if (!stopped) return;
  const look = (): boolean => {
    const turn = useThreadStreamStore.getState().threads[threadId]?.turnsById[stopped];
    if (turn && (turn.status === "running" || turn.status === "queued")) return false;
    if (turn?.status !== "cancelled" || turn.delivery !== "pending" || turn.errorCode || turn.source) return true;
    if (lastTurn(threadId)?.id !== stopped || composerInUse(threadId)) return true;
    onAnswer(api.takeBackMessage(threadId, stopped), {
      onSuccess: (message) => {
        useThreadStreamStore.getState().markWithdrawn(threadId, stopped);
        returnMessage(
          threadId,
          { text: rewoundDraftText(message) },
          message.attachments,
          message.replyTo,
        );
      },
      // It has gone back elsewhere, or a newer turn takes it along: nothing is lost.
      onError: () => undefined,
    });
    return true;
  };
  if (look()) return;
  const end = () => {
    clearTimeout(timer);
    unsubscribe();
  };
  const unsubscribe = useThreadStreamStore.subscribe(() => {
    if (look()) end();
  });
  const timer = setTimeout(end, STOP_ANSWER_MS);
}
