import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { ChatAnswerBubble, useChatRowReveal } from "../workstreams/chat-presentation";
import { ChatMessageActions } from "./chat-message-actions";

export function MaybeAnswerBubble({
  bubble,
  showActions = true,
  children,
  text,
  threadId,
  turnId,
  blocks,
  captainName,
  timestamp,
  timestampTooltip,
}: {
  bubble: boolean;
  /** Hide hover actions while the turn is still streaming. */
  showActions?: boolean;
  children: React.ReactNode;
  text?: string;
  threadId?: string;
  turnId?: string;
  blocks?: readonly ChatBlock[];
  captainName?: string;
  timestamp?: string;
  timestampTooltip?: string;
}): React.JSX.Element {
  const rowReveal = useChatRowReveal();
  if (!bubble) return <>{children}</>;
  return (
    <div
      data-slot="chat-answer-row"
      data-revealed={rowReveal?.revealed ? "true" : undefined}
      className="group/chatmsg flex w-full min-w-0 flex-col items-start gap-1 sm:flex-row sm:items-end sm:gap-1.5"
    >
      <div
        className="min-w-0 max-w-[88%] sm:max-w-[min(80%,560px)]"
        {...rowReveal?.bubbleTouchProps}
      >
        <ChatAnswerBubble>{children}</ChatAnswerBubble>
      </div>
      {showActions && text && threadId && turnId ? (
        <ChatMessageActions
          threadId={threadId}
          turnId={turnId}
          text={text}
          blocks={blocks}
          captainName={captainName}
          timestamp={timestamp}
          timestampTooltip={timestampTooltip}
        />
      ) : null}
    </div>
  );
}
