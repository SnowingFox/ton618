import * as React from "react";
import { steerEnterKey } from "@ton618/core";
import { ChatRowGap } from "./chat-row-rhythm";
import { ChatSendEnter } from "./chat-send-enter";

/**
 * A mid-turn steer row in chat (TON-335): the sender-change gap above it, and, when the steer
 * lands while the turn runs, a height glide so the transcript eases instead of jumping (the
 * bubble keeps its own rise-in).
 */
export function ChatSteerSlot({
  steerId,
  gap,
  entering,
  children,
}: {
  steerId?: string;
  gap: boolean;
  entering: boolean;
  children: React.ReactNode;
}): React.JSX.Element | null {
  if (!children) return null;
  return (
    <>
      {gap && <ChatRowGap />}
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
