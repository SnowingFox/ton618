import * as React from "react";
import type { CaptainAvatar as CaptainAvatarValue, SteerBlock, TurnAttachment } from "@ton618/core";
import { StreamingMarkdown, cn } from "@ton618/ui";
import { ChatAnswerBubble, ChatCaptainColumn } from "../workstreams/chat-presentation";
import { formatChatTime, formatChatTimeFull } from "../workstreams/workstream-model";
import type { InboundMessage } from "./inbound-message-model";
import { InboundMessageBubble, useCaptainSender } from "./inbound-message";
import { AttachmentThumbnails } from "./turn-attachments";

/** A captain sending into one of its threads: who it is, as the chat column draws it. */
export interface CaptainMessageSender {
  id: string;
  name: string;
  avatar?: CaptainAvatarValue;
}

/**
 * True when an inbound message came from a captain thread (`ton threads tell` from a captain,
 * or the brief it started the thread with). TON-349: drawn as the captain's chat message.
 * Messages stored before `isBot` (or only with the text header) resolve the sender against the
 * captain list (`useCaptainSender`).
 */
export function useIsFromCaptain(message: InboundMessage | null): boolean {
  const thread = message && message.kind === "thread" ? message : EMPTY_THREAD_MESSAGE;
  const captain = useCaptainSender(thread);
  return Boolean(message && message.kind === "thread" && (message.isBot || captain));
}

const EMPTY_THREAD_MESSAGE: InboundMessage = { kind: "connector", body: "", items: [] };

/**
 * The captain's message inside a crew thread (TON-349, owner image-0a29d85b): the captain's
 * avatar, name and time above a chat bubble with the message (markdown, attachments). The crew's
 * own trace below stays the normal transcript.
 */
export function CaptainMessageBubble({
  message,
  sentAt,
  attachments,
  onOpenDrivePath,
  animate = false,
}: {
  message: InboundMessage;
  sentAt?: string;
  attachments?: readonly TurnAttachment[];
  onOpenDrivePath?: (drivePath: string) => void;
  animate?: boolean;
}): React.JSX.Element | null {
  const captain = useCaptainSender(message);
  const sender: CaptainMessageSender = captain ?? {
    id: message.threadId ?? "",
    name: message.title || "Captain",
  };
  const body = message.body.trim();
  if (!body && !(attachments && attachments.length > 0)) return null;
  const time = formatChatTime(sentAt) || undefined;
  return (
    <div
      data-slot="captain-message"
      data-captain-id={sender.id || undefined}
      className={cn("px-[var(--conversation-text-inset)] py-1", animate && "glass-rise-in")}
    >
      <ChatCaptainColumn
        room={{ captain: sender }}
        working={false}
        timestamp={time}
        timestampTooltip={formatChatTimeFull(sentAt) || undefined}
        timestampIso={sentAt}
        alwaysShowTime
      >
        {attachments && attachments.length > 0 && (
          <AttachmentThumbnails attachments={[...attachments]} onOpenDrivePath={onOpenDrivePath} />
        )}
        {body && (
          <ChatAnswerBubble>
            <StreamingMarkdown
              content={body}
              isStreaming={false}
              mode="full"
              className="text-[12.5px] leading-[1.55] text-foreground [&_li]:leading-[1.55] [&_p]:leading-[1.55]"
            />
          </ChatAnswerBubble>
        )}
      </ChatCaptainColumn>
    </div>
  );
}

/**
 * A steer another thread sent into this one, in the transcript look: the captain's chat bubble
 * when the sender is a captain (TON-349), else the quiet "Message from TH-n" row.
 */
export function ThreadSteerRow({
  message,
  steer,
  attachments,
  animate,
  onOpenDrivePath,
}: {
  message: InboundMessage;
  steer: Pick<SteerBlock, "createdAt">;
  attachments: readonly TurnAttachment[];
  animate: boolean;
  onOpenDrivePath?: (drivePath: string) => void;
}): React.JSX.Element {
  const fromCaptain = useIsFromCaptain(message);
  if (fromCaptain) {
    return (
      <CaptainMessageBubble
        message={message}
        sentAt={steer.createdAt}
        attachments={attachments}
        onOpenDrivePath={onOpenDrivePath}
        animate={animate}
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
 * sender is a captain (its brief or a later message, TON-349), else the quiet inbound row.
 */
export function ThreadPromptRow({
  message,
  sentAt,
  timestampLabel,
  attachments,
  onOpenDrivePath,
}: {
  message: InboundMessage;
  sentAt?: string;
  timestampLabel?: string;
  attachments?: readonly TurnAttachment[];
  onOpenDrivePath?: (drivePath: string) => void;
}): React.JSX.Element {
  const fromCaptain = useIsFromCaptain(message);
  if (fromCaptain) {
    return <CaptainMessageBubble message={message} sentAt={sentAt} attachments={attachments} onOpenDrivePath={onOpenDrivePath} />;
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
