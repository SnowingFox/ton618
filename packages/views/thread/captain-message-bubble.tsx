import * as React from "react";
import type { CaptainAvatar as CaptainAvatarValue, SteerBlock, TurnAttachment } from "@ton618/core";
import { MessageSquare } from "lucide-react";
import { HarnessLogo, StreamingMarkdown, cn } from "@ton618/ui";
import { ThreadEntityChip } from "../entities/entity-chips";
import { ChatAnswerBubble, ChatCaptainColumn, useChatRoom } from "../workstreams/chat-presentation";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import type { RowPlace, ThreadRowPlace } from "./chat-row-groups";
import { isFromOwnCaptain, type InboundMessage } from "./inbound-message-model";
import { CollapsibleMessageText } from "./collapsible-message-text";
import { InboundMessageBubble, useCaptainSender, useResolvedThreadRef } from "./inbound-message";
import { MessageAttachmentsProvider } from "../composer/written-mention";
import { AttachmentThumbnails } from "./turn-attachments";
import { WaitingActions, namedThread, useMessageRow } from "./waiting-row";

/** A message of a crew thread shows this many lines, then "Show more". */
const THREAD_MESSAGE_LINES = 3;

/** A captain sending into one of its threads: who it is, as the chat column draws it. */
export interface CaptainMessageSender {
  id: string;
  name: string;
  avatar?: CaptainAvatarValue;
}

/** A thread that is no captain: the harness it runs on, in the place of an avatar. */
function ThreadAvatar({ harness }: { harness?: string }): React.JSX.Element {
  return (
    <span data-slot="thread-avatar" data-harness={harness} className="flex size-6 items-center justify-center rounded-md bg-secondary/80 text-muted-foreground-1">
      {harness ? <HarnessLogo harness={harness} size={15} /> : <MessageSquare className="size-3.5" aria-hidden="true" />}
    </span>
  );
}

/**
 * The captain's message inside a crew thread (TON-349, owner image-0a29d85b): the captain's
 * avatar, name and time above a chat bubble with the message (markdown, attachments). The crew's
 * own trace below stays the normal transcript. A message of any other thread that waits for its turn
 * looks the same, with that thread's face, name and code (TON-433).
 */
export function CaptainMessageBubble({
  message,
  sentAt,
  attachments,
  onOpenDrivePath,
  animate = false,
  place,
  className = "px-[var(--conversation-text-inset)]",
}: {
  message: InboundMessage;
  sentAt?: string;
  attachments?: readonly TurnAttachment[];
  onOpenDrivePath?: (drivePath: string) => void;
  animate?: boolean;
  place?: RowPlace;
  className?: string;
}): React.JSX.Element | null {
  const captain = useCaptainSender(message);
  const sender: CaptainMessageSender = captain ?? {
    id: message.threadId ?? "",
    name: message.title || "Captain",
  };
  const row = useMessageRow();
  const own = isFromOwnCaptain(message);
  // A crew thread shows its harness, its title and its code (TON-433).
  const thread = useResolvedThreadRef(own ? undefined : message.threadId, own ? undefined : message.threadCode);
  const threadId = message.threadId ?? (thread && ("threadId" in thread ? thread.threadId : thread.id));
  const code = message.threadCode ?? thread?.code;
  if (!captain && !own) sender.name = message.title || thread?.title || code || "Thread";
  const at = place ?? row.place;
  const body = message.body.trim();
  if (!body && !(attachments && attachments.length > 0)) return null;
  const text = (
    <MessageAttachmentsProvider attachments={attachments}>
      <StreamingMarkdown
        content={body}
        isStreaming={false}
        mode="full"
        className="text-[12.5px] leading-[1.55] text-foreground [&_li]:leading-[1.55] [&_p]:leading-[1.55]"
      />
    </MessageAttachmentsProvider>
  );
  const time = formatChatTime(sentAt) || undefined;
  return (
    <div
      data-slot="captain-message"
      data-captain-id={sender.id || undefined}
      className={cn("py-1", className, animate && "glass-rise-in")}
    >
      <ChatCaptainColumn
        room={{ captain: sender }}
        place={at}
        avatar={captain || own ? undefined : <ThreadAvatar harness={thread?.harness} />}
        chip={own || !code ? undefined : threadId ? <ThreadEntityChip thread={{ id: threadId, code }} hideIcon className="mx-0 text-[11px]!" /> : <span className="font-mono">{code}</span>}
        working={false}
        timestamp={time}
        timestampTooltip={formatChatTimeFull(sentAt) || undefined}
        timestampIso={sentAt}
        alwaysShowTime
      >
        {attachments && attachments.length > 0 && (
          <AttachmentThumbnails attachments={[...attachments]} onOpenDrivePath={onOpenDrivePath} />
        )}
        {(body || row.waiting) && (
          <div className={cn("relative w-fit min-w-0", own ? cn("max-w-full", (row.waiting || row.waited) && "sm:max-w-[calc(100%-7rem)]") : "max-w-[92%] sm:max-w-[min(77%,calc(100%-7rem))]")}>
            {body && (
              <ChatAnswerBubble>
                <CollapsibleMessageText lines={own ? Infinity : THREAD_MESSAGE_LINES}>{text}</CollapsibleMessageText>
              </ChatAnswerBubble>
            )}
            {row.waiting && <WaitingActions waiting={row.waiting} text={body} at="end" word={at?.name === false} />}
          </div>
        )}
      </ChatCaptainColumn>
    </div>
  );
}

/**
 * A steer another thread sent into this one, in the transcript look: the captain's chat bubble
 * when the sender is this crew's own captain (TON-349), else the quiet "Message from TH-n" row.
 */
export function ThreadSteerRow({
  threadId,
  message,
  steer,
  attachments,
  animate,
  onOpenDrivePath,
  place,
}: {
  threadId: string;
  message: InboundMessage;
  steer: Pick<SteerBlock, "createdAt">;
  attachments: readonly TurnAttachment[];
  animate: boolean;
  onOpenDrivePath?: (drivePath: string) => void;
  place?: ThreadRowPlace;
}): React.JSX.Element {
  const fromCaptain = isFromOwnCaptain(message);
  if (fromCaptain) {
    return (
      <CaptainMessageBubble
        message={message}
        sentAt={steer.createdAt}
        attachments={attachments}
        onOpenDrivePath={onOpenDrivePath}
        animate={animate}
        place={place}
        // The turn's column already has the inset. In a group, 4px from the message above (TON-382).
        className={cn(place?.name === false && (place.after === "prompt" ? "-mt-3.5" : "-mt-2.5"))}
      />
    );
  }
  return (
    <div className="flex flex-col items-end gap-1 py-1.5">
      <InboundMessageBubble
        message={message}
        className={cn("max-w-[85%]", animate && "glass-rise-in")}
        attachments={attachments.length > 0 ? <AttachmentThumbnails attachments={[...attachments]} /> : undefined}
      />
    </div>
  );
}

/**
 * A turn another thread started here, in the transcript look: the captain's chat bubble when the
 * sender is this crew's own captain (its brief or a later message, TON-349), else the inbound row.
 */
export function ThreadPromptRow({
  threadId,
  message,
  sentAt,
  timestampLabel,
  attachments,
  onOpenDrivePath,
  place,
}: {
  threadId: string;
  message: InboundMessage;
  sentAt?: string;
  timestampLabel?: string;
  attachments?: readonly TurnAttachment[];
  onOpenDrivePath?: (drivePath: string) => void;
  place?: RowPlace;
}): React.JSX.Element {
  const named = namedThread(useMessageRow(), message) !== undefined;
  const inChat = useChatRoom() !== null;
  if (named || isFromOwnCaptain(message)) {
    return <CaptainMessageBubble message={message} sentAt={sentAt} attachments={attachments} onOpenDrivePath={onOpenDrivePath} place={place} className={inChat ? "" : undefined} />;
  }
  return (
    <div className="flex min-w-0 justify-end">
      <div className="flex min-w-0 max-w-full justify-end sm:max-w-[85%]">
        <InboundMessageBubble
          message={message}
          timestamp={timestampLabel || undefined}
          attachments={attachments && attachments.length > 0 ? <AttachmentThumbnails attachments={[...attachments]} /> : undefined}
        />
      </div>
    </div>
  );
}
