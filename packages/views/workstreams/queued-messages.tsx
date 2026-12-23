import * as React from "react";
import { Reply, X } from "lucide-react";
import { useAuthMe, useSendAfterCut, useWithdrawQueuedMessage, type QueuedMessage, type WorkstreamMember } from "@ton618/core";
import { Button, EdgeFadeScrollArea, Tooltip, TooltipContent, TooltipTrigger, toast } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { useThreadReadOnly } from "../thread/thread-read-only";
import { ChatPersonAvatar, MessageOriginMark } from "./chat-presentation";
import { QueuedText } from "./queued-text";
import {
  afterCutNotice,
  groupQueued,
  holdNotice,
  messageOrigin,
  peopleQueue,
  resolveChatPerson,
  stripConnectorMetadata,
} from "./workstream-model";

/**
 * Messages that start their turn later: behind a turn that doesn't take them (TON-228, TON-381), or
 * while an update is installed (TON-386). Visible to everyone, with their sender. The sender (or the
 * owner) can withdraw one. After a run that a server stop or crash cut, they wait until a person who may
 * write here sends them (TON-374). The list takes about a third of the chat at most and scrolls inside.
 */
export function QueuedMessages({
  threadId,
  queue,
  members,
  canModerate,
}: {
  threadId: string;
  queue: readonly QueuedMessage[];
  members: readonly WorkstreamMember[];
  canModerate?: boolean;
}) {
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const withdraw = useWithdrawQueuedMessage();
  const groups = React.useMemo(() => groupQueued(peopleQueue(queue)), [queue]);
  const readOnly = useThreadReadOnly();
  const sendAfterCut = useSendAfterCut();
  const cut = afterCutNotice(queue);
  const notice = cut?.text ?? holdNotice(queue, viewerId);
  if (groups.length === 0 && !notice) return null;
  const removable = peopleQueue(queue).filter((q) => q.afterCut && (canModerate || q.senderUserId === viewerId));
  return (
    <div
      data-slot="workstream-queue"
      aria-live="polite"
      className="flex w-full flex-col gap-1 pb-1.5"
    >
      <div className="flex min-h-5 items-center px-1 text-micro text-muted-foreground-3">
        {notice ? (
          <span data-slot={cut ? "after-cut-notice" : "turn-hold-notice"} className="min-w-0 text-muted-foreground-1">
            {notice}
          </span>
        ) : (
          <span>Up next{groups.length > 1 ? ` · ${groups.length}` : ""}</span>
        )}
        {cut && !readOnly && (
          <div className="ml-auto flex shrink-0 items-center gap-1 pl-2">
            {removable.length > 0 && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                disabled={withdraw.isPending}
                onClick={() => removable.forEach((q) => withdraw.mutate({ threadId, queuedId: q.id }))}
              >
                Remove
              </Button>
            )}
            <Button
              type="button"
              variant="secondary"
              size="xs"
              disabled={sendAfterCut.isPending}
              onClick={() =>
                sendAfterCut.mutate({ threadId, turnId: cut.turnId }, { onError: (err) => toast.error(`Couldn't send: ${err.message}`) })
              }
            >
              {cut.hidden > 0 ? `Send with ${cut.hidden} from issues` : "Send"}
            </Button>
          </div>
        )}
      </div>
      <EdgeFadeScrollArea
        slot="queued-messages"
        fadeClassName="from-panel"
        viewportClassName="max-h-[min(240px,30dvh)]"
        contentClassName="gap-1"
      >
        {groups.map((group) => {
          const head = group[0]!;
          const person = resolveChatPerson(head.senderUserId, members, viewerId);
          const origin = messageOrigin(head.source);
          const canWithdraw = person.isYou || canModerate;
          // A plain thread has no member list: another editor's name isn't known here.
          const agent = head.source?.kind === "thread" ? head.source.threadCode || head.source.title : "";
          const name = agent ? agent : person.isYou ? "You" : members.length === 0 ? "Another editor" : person.name;
          return (
            <div
              key={head.id}
              data-slot="queued-message"
              className="glass-rise-in flex min-w-0 items-start gap-2 rounded-xl border-[0.5px] border-dashed border-border-2 bg-panel px-2.5 py-2"
            >
              <ChatPersonAvatar person={person} size={20} className="mt-px" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <div className="flex min-w-0 items-center gap-1.5 text-micro">
                  <span className="font-medium text-muted-foreground-1">
                    {name}
                  </span>
                  <MessageOriginMark via={origin.via} where={origin.where} />
                  <span className="text-muted-foreground-3">
                    · {head.startError ? "not sent" : "waiting"} · {formatRelativeTimeAgo(head.createdAt)}
                  </span>
                </div>
                {head.startError && (
                  <p data-slot="queued-start-error" className="text-micro break-words text-destructive">
                    Couldn't start: {head.startError}. Copy the text and send it again.
                  </p>
                )}
                {group.map((q) => (
                  <div key={q.id} className="group/queued flex min-w-0 items-start gap-1">
                    <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                      {q.replyTo && (
                        <div
                          data-slot="queued-reply-ref"
                          className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-3"
                        >
                          <Reply className="size-3 shrink-0" aria-hidden="true" />
                          <span className="shrink-0 font-medium text-muted-foreground-2">
                            {q.replyTo.senderName}
                          </span>
                          {q.replyTo.preview ? (
                            <span className="min-w-0 truncate">{q.replyTo.preview}</span>
                          ) : null}
                        </div>
                      )}
                      <QueuedText
                        text={
                          stripConnectorMetadata(q.message) ||
                          (q.attachments?.length
                            ? `${q.attachments.length} attachment${q.attachments.length > 1 ? "s" : ""}`
                            : "")
                        }
                      />
                    </div>
                    {canWithdraw && (
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-xs"
                              aria-label="Withdraw this message"
                              disabled={withdraw.isPending}
                              onClick={() => withdraw.mutate({ threadId, queuedId: q.id })}
                              className="size-5 shrink-0 text-muted-foreground-3 opacity-0 transition-opacity duration-150 focus-visible:opacity-100 group-hover/queued:opacity-100 pointer-coarse:opacity-100"
                            />
                          }
                        >
                          <X className="size-3" />
                        </TooltipTrigger>
                        <TooltipContent side="top">Withdraw</TooltipContent>
                      </Tooltip>
                    )}
                  </div>
                ))}
              </div>
            </div>
          );
        })}
      </EdgeFadeScrollArea>
    </div>
  );
}
