import * as React from "react";
import {
  DEFAULT_REACTION_MESSAGE_KEY,
  isOptimisticTurnId,
  type ChatBlock,
} from "@ton618/core";
import { ChatAnswerBubble, useChatRowReveal } from "../workstreams/chat-presentation";
import { useAnswerGrowth } from "./chat-answer-growth";
import { ChatMessageActions } from "./chat-message-actions";
import { ChatReactionChips } from "./chat-reaction-chips";

export function MaybeAnswerBubble({
  bubble,
  streaming = false,
  showActions = true,
  children,
  text,
  threadId,
  turnId,
  messageKey = DEFAULT_REACTION_MESSAGE_KEY,
  blocks,
  captainName,
  timestamp,
  timestampTooltip,
  timestampIso,
}: {
  bubble: boolean;
  /** The reply is still streaming: the bubble follows its growing text. */
  streaming?: boolean;
  /** Hide hover actions while the turn is still streaming. */
  showActions?: boolean;
  children: React.ReactNode;
  text?: string;
  threadId?: string;
  turnId?: string;
  messageKey?: string;
  blocks?: readonly ChatBlock[];
  captainName?: string;
  timestamp?: string;
  timestampTooltip?: string;
  timestampIso?: string;
}): React.JSX.Element {
  const rowReveal = useChatRowReveal();
  const bubbleRef = React.useRef<HTMLDivElement>(null);
  const contentRef = React.useRef<HTMLDivElement>(null);
  useAnswerGrowth(bubbleRef, contentRef, bubble && streaming);
  if (!bubble) return <>{children}</>;
  return (
    <div
      data-slot="chat-answer-row"
      data-revealed={rowReveal?.revealed ? "true" : undefined}
      className="group/chatmsg flex w-full min-w-0 flex-col items-start"
    >
      <div
        data-slot="chat-bubble-anchor"
        className="relative flex w-fit max-w-[92%] min-w-0 flex-col items-start sm:max-w-[77%]"
      >
        <ChatAnswerBubble bubbleRef={bubbleRef}>
          {/* Always there, so the text keeps its elements when the stream ends */}
          <div ref={contentRef} data-slot="chat-answer-content">
            {children}
          </div>
        </ChatAnswerBubble>
        {showActions && text && threadId && turnId ? (
          <ChatMessageActions
            threadId={threadId}
            turnId={turnId}
            messageKey={messageKey}
            text={text}
            senderName={captainName}
            blocks={blocks}
            captainName={captainName}
            timestamp={timestamp}
            timestampTooltip={timestampTooltip}
            timestampIso={timestampIso}
            showTimestamp={rowReveal?.continues}
          />
        ) : null}
      </div>
      {threadId && turnId && !isOptimisticTurnId(turnId) ? (
        <ChatReactionChips threadId={threadId} turnId={turnId} messageKey={messageKey} />
      ) : null}
    </div>
  );
}
