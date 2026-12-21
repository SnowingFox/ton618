import * as React from "react";
import type { SteerBlock, TurnRecord } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import { messageOrigin, type ChatPerson } from "../workstreams/workstream-model";
import { resolveInboundMessage } from "./inbound-message";

/**
 * Chat message rhythm (TON-335): consecutive rows from the same sender sit close together (4px),
 * a change of sender (you ↔ captain, crew updates ↔ people, one teammate ↔ another) gets clearly
 * more room (18px). The chat turn article has a 4px top padding and a 4px flex gap; a spacer adds
 * the extra room before a row whose sender differs from the row above it.
 *
 * A sender key is "captain", "inbound" (crew, issue, automation and wake rows) or `u:<userId>`.
 */
export type ChatRowSender = string;

export const CAPTAIN_ROW: ChatRowSender = "captain";
export const INBOUND_ROW: ChatRowSender = "inbound";

export function personRow(userId: string | undefined): ChatRowSender {
  return `u:${userId ?? ""}`;
}

/** Who the turn's first row (its prompt) is from, or undefined when the prompt draws nothing. */
export function chatPromptRow(
  turn: Pick<TurnRecord, "userMessage" | "attachments">,
  inbound: boolean,
  sender: ChatPerson | null | undefined,
): ChatRowSender | undefined {
  if (inbound) return INBOUND_ROW;
  if (!turn.userMessage && !(turn.attachments && turn.attachments.length > 0)) return undefined;
  return personRow(sender?.userId);
}

/** Who a mid-turn steer row is from, matching how `TurnSteerBlockRow` draws it. */
export function steerRowSender(
  steer: SteerBlock,
  room: ChatRoom,
  sender: ChatPerson | null | undefined,
): ChatRowSender {
  if (messageOrigin(steer.source).via && sender) return personRow(sender.userId);
  const text = (steer.steerText || steer.text || "").trim();
  const files = Boolean(steer.attachments?.some((a) => a.kind === "file"));
  if (resolveInboundMessage(text, steer.source, files)) return INBOUND_ROW;
  return personRow(sender?.userId ?? room.viewerId);
}

/** True when a row needs the larger sender-change gap above it. */
export function isSenderChange(prev: ChatRowSender | undefined, next: ChatRowSender): boolean {
  return prev !== undefined && prev !== next;
}

/** The extra room above a row whose sender changed: 4px gap + 10px + 4px gap = 18px between bubbles. */
export function ChatRowGap({ prev, next }: { prev: ChatRowSender | undefined; next: ChatRowSender }) {
  if (!isSenderChange(prev, next)) return null;
  return <div aria-hidden="true" data-slot="chat-row-gap" className="h-2.5 shrink-0" />;
}

/*
 * The last row's sender per rendered turn, so the next turn knows who spoke right above its first
 * row. Written while the turn renders (siblings render in order, so the next turn reads it on its
 * first paint, no shift) and announced after commit for turns whose last row changes later.
 */
const tails = new Map<string, ChatRowSender>();
const listeners = new Map<string, Set<() => void>>();

export function recordChatTail(turnId: string, tail: ChatRowSender | undefined): void {
  if (tail === undefined) tails.delete(turnId);
  else tails.set(turnId, tail);
}

export function readChatTail(turnId: string | undefined): ChatRowSender | undefined {
  return turnId ? tails.get(turnId) : undefined;
}

function notifyChatTail(turnId: string): void {
  listeners.get(turnId)?.forEach((fn) => fn());
}

/** Records a turn's last row sender and tells the turn below when it changes. */
export function usePublishChatTail(turnId: string, tail: ChatRowSender | undefined): void {
  recordChatTail(turnId, tail);
  React.useLayoutEffect(() => {
    recordChatTail(turnId, tail);
    notifyChatTail(turnId);
  }, [turnId, tail]);
  React.useEffect(
    () => () => {
      tails.delete(turnId);
    },
    [turnId],
  );
}

/** The last row sender of another rendered turn (the one above), re-read when it changes. */
export function useChatTail(turnId: string | undefined): ChatRowSender | undefined {
  const subscribe = React.useCallback(
    (fn: () => void) => {
      if (!turnId) return () => undefined;
      let set = listeners.get(turnId);
      if (!set) listeners.set(turnId, (set = new Set()));
      set.add(fn);
      return () => {
        set.delete(fn);
        if (set.size === 0) listeners.delete(turnId);
      };
    },
    [turnId],
  );
  const read = () => readChatTail(turnId);
  return React.useSyncExternalStore(subscribe, read, read);
}

/** Publishes a turn's last chat row sender for the turn below. Renders nothing. */
export function ChatTailPublisher({ turnId, tail }: { turnId: string; tail?: ChatRowSender }): null {
  usePublishChatTail(turnId, tail);
  return null;
}
