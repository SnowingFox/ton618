import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { ChatAnswerBubble } from "../workstreams/chat-presentation";
import { ChatMessageActions } from "./chat-message-actions";

export function MaybeAnswerBubble({
  bubble,
  children,
  text,
  threadId,
  turnId,
  blocks,
  captainName,
  timestamp,
}: {
  bubble: boolean;
  children: React.ReactNode;
  text?: string;
  threadId?: string;
  turnId?: string;
  blocks?: readonly ChatBlock[];
  captainName?: string;
  timestamp?: string;
}): React.JSX.Element {
  if (!bubble) return <>{children}</>;
  return (
    <div className="group/chatmsg relative flex min-w-0 flex-col items-start">
      <ChatAnswerBubble>{children}</ChatAnswerBubble>
      {text && threadId && turnId ? (
        <ChatMessageActions
          threadId={threadId}
          turnId={turnId}
          text={text}
          blocks={blocks}
          captainName={captainName}
          timestamp={timestamp}
        />
      ) : null}
    </div>
  );
}
