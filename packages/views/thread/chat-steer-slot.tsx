import * as React from "react";
import { steerEnterKey } from "@ton618/core";
import { ChatRowGap, type ChatRowSender } from "./chat-row-rhythm";
import { ChatSendEnter } from "./chat-send-enter";

/**
 * A mid-turn steer row in chat (TON-335): the sender-change gap above it, and, when the steer
 * lands while the turn runs, a height glide so the transcript eases instead of jumping (the
 * bubble keeps its own rise-in).
 */
export function ChatSteerSlot({
  steerId,
  gapPrev,
  sender,
  entering,
  children,
}: {
  steerId?: string;
  gapPrev?: ChatRowSender;
  sender?: ChatRowSender;
  entering: boolean;
  children: React.ReactNode;
}): React.JSX.Element | null {
  if (!children) return null;
  return (
    <>
      {sender && <ChatRowGap prev={gapPrev} next={sender} />}
      {entering && steerId ? (
        <ChatSendEnter enterKey={steerEnterKey(steerId)} fade={false}>
          {children}
        </ChatSendEnter>
      ) : (
        children
      )}
    </>
  );
}
