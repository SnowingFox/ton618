import * as React from "react";
import { useSendAfterCut, type QueuedMessage } from "@ton618/core";
import { Button, cn, toast } from "@ton618/ui";
import { pauseHint, pauseText } from "../billing/work-pause-model";
import { afterCutNotice, holdNotice, peopleQueue } from "../workstreams/workstream-model";
import { useThreadReadOnly } from "./thread-read-only";

/**
 * The quiet line below the waiting messages that says why they wait, when it is not for the running turn: an
 * update is installed (TON-386), the workspace has no credits or a spending cap is reached (TON-621), or a server stop or crash cut the last run, and they wait until a person who
 * may write here sends them (TON-374).
 */
export function WaitingNotice({ threadId, queue = [], viewerId, canModerate, atEnd, onSend, onRemove }: {
  threadId: string;
  queue: readonly QueuedMessage[] | undefined;
  viewerId: string | undefined;
  canModerate: boolean;
  /** Below a message on the right side. */
  atEnd: boolean;
  onSend: (cutTurnId: string) => void;
  onRemove: (queuedId: string) => void;
}): React.JSX.Element | null {
  const readOnly = useThreadReadOnly();
  const send = useSendAfterCut();
  const cut = afterCutNotice(queue);
  const pause = queue.find((q) => q.paused)?.paused;
  const text = cut?.text ?? (pause ? `${pauseText(pause)}. ${pauseHint(pause)}` : holdNotice(queue, viewerId));
  if (!text) return null;
  const removable = peopleQueue(queue).filter((q) => q.afterCut && (canModerate || q.senderUserId === viewerId));
  return (
    <div
      data-slot={cut ? "after-cut-notice" : pause ? "work-pause-notice" : "turn-hold-notice"}
      aria-live="polite"
      className={cn("ton-arrive flex min-h-6 flex-wrap items-center gap-x-2 gap-y-1 pt-1.5 text-micro text-muted-foreground-1", atEnd ? "justify-end text-right" : "pl-8")}
    >
      <span className="min-w-0">{text}</span>
      {cut && !readOnly && (
        <span className="flex shrink-0 items-center gap-1">
          {removable.length > 0 && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => removable.forEach((q) => onRemove(q.id))}
            >
              Remove
            </Button>
          )}
          <Button
            type="button"
            variant="secondary"
            size="xs"
            disabled={send.isPending}
            onClick={() => {
              onSend(cut.turnId);
              send.mutate({ threadId, turnId: cut.turnId }, { onError: (err) => toast.error(`Couldn't send: ${err.message}`) });
            }}
          >
            {cut.hidden > 0 ? `Send with ${cut.hidden} from issues` : "Send"}
          </Button>
        </span>
      )}
    </div>
  );
}
