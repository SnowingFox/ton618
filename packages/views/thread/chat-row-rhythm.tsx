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
 *
 * A turn that draws nothing (TON-357) only links to the turn above it. Reads and announcements
 * follow the links in a loop, never through a render per turn: a captain can have hundreds of silent
 * turns in a row, and a chain of 50 nested updates makes React drop the whole transcript.
 */
interface TailRecord {
  tail?: ChatRowSender;
  /** Set when the turn draws nothing: the turn whose tail stands for it. */
  above?: string;
  owner: object;
}
const records = new Map<string, TailRecord>();
/** The silent turn right below a turn: the reverse of `above`. */
const silentBelow = new Map<string, string>();
const listeners = new Map<string, Set<() => void>>();

function forget(turnId: string): void {
  const above = records.get(turnId)?.above;
  if (above && silentBelow.get(above) === turnId) silentBelow.delete(above);
  records.delete(turnId);
}

function record(turnId: string, next: TailRecord): void {
  forget(turnId);
  records.set(turnId, next);
  if (next.above) silentBelow.set(next.above, turnId);
}

export function readChatTail(turnId: string | undefined): ChatRowSender | undefined {
  let id = turnId;
  for (let hops = records.size; id && hops >= 0; hops -= 1) {
    const rec = records.get(id);
    if (!rec?.above) return rec?.tail;
    id = rec.above;
  }
  return undefined;
}

function announce(turnId: string): void {
  let id: string | undefined = turnId;
  for (let hops = records.size; id && hops >= 0; hops -= 1) {
    listeners.get(id)?.forEach((fn) => fn());
    id = silentBelow.get(id);
  }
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

/**
 * Publishes a turn's last chat row sender for the turn below, or, for a turn that draws nothing,
 * which turn stands above it. Renders nothing. When a silent turn gets its final message another
 * publisher takes over, so a publisher only removes what is still its own.
 */
export function ChatTailPublisher({ turnId, tail, above }: { turnId: string; tail?: ChatRowSender; above?: string }): null {
  const [owner] = React.useState(() => ({}));
  record(turnId, { tail, above, owner });
  React.useLayoutEffect(() => {
    record(turnId, { tail, above, owner });
    announce(turnId);
  }, [turnId, tail, above, owner]);
  React.useEffect(
    () => () => {
      if (records.get(turnId)?.owner === owner) forget(turnId);
    },
    [turnId, owner],
  );
  return null;
}
