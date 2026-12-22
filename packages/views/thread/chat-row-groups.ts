import type { SteerBlock, TurnRecord } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import { messageOrigin, type ChatPerson } from "../workstreams/workstream-model";
import { legacySteerPresentation, steerPresentation } from "./coalesced-steer-model";
import { isFromOwnCaptain, resolveInboundMessage, type InboundMessage } from "./inbound-message-model";
import type { TurnSegment } from "./transcript-model";
import { parseTimeMs } from "./transcript-task-resolution";

/**
 * Message groups (TON-382): rows in a row from the same sender read as one. The name stands above the
 * first, the avatar beside the last, 4px apart (TON-335). Someone else's row, any other row, or more
 * than ten minutes ends a group.
 *
 * A sender key is "captain", "inbound" (crew, issue, automation and wake rows) or `u:<userId>`.
 */
export type ChatRowSender = string;

export const CAPTAIN_ROW: ChatRowSender = "captain";
export const INBOUND_ROW: ChatRowSender = "inbound";

export function personRow(userId: string | undefined): ChatRowSender {
  return `u:${userId ?? ""}`;
}

/** One drawn row: whose it is and when. */
export interface ChatRow {
  sender: ChatRowSender;
  /** Drawn with a name and an avatar: the captain and other people, never your own messages. */
  named: boolean;
  startMs?: number;
  endMs?: number;
  /** The app and room a person wrote from ("lark:Ops"): its mark sits on the name line. */
  origin?: string;
}

/** Where a row sits in its group. */
export interface RowPlace {
  row: ChatRow;
  /** First of its group: draws the name line. */
  name: boolean;
  /** Needs the larger gap above. */
  gap: boolean;
  /** The next row, which decides who carries the avatar; the turn's last row looks into `belowTurnId`. */
  below?: ChatRow;
  belowTurnId?: string;
}

const GROUP_GAP_MS = 10 * 60_000;

/**
 * True when `next`, right below `row`, belongs to the same group. The time between them runs from the
 * end of one to the start of the next, so a long turn doesn't leave its group when its reply lands.
 */
export function joinsGroup(row: ChatRow, next: ChatRow | undefined): boolean {
  if (!next || row.sender !== next.sender || row.origin !== next.origin) return false;
  const from = row.endMs ?? row.startMs;
  const to = next.startMs ?? next.endMs;
  return from === undefined || to === undefined || to - from <= GROUP_GAP_MS;
}

/** Places consecutive rows; `prev` is the row above the first one. */
export function placeRows(rows: readonly ChatRow[], prev?: ChatRow): RowPlace[] {
  return rows.map((row, i) => {
    const above = i > 0 ? rows[i - 1] : prev;
    const joins = above !== undefined && joinsGroup(above, row);
    return {
      row,
      name: row.named && !joins,
      gap: above !== undefined && (above.sender !== row.sender || (row.named && !joins)),
      below: rows[i + 1],
    };
  });
}

/** Places the rows of one turn: its last row is followed by whatever the turn below draws first. */
export function placeTurnRows(rows: readonly ChatRow[], prev: ChatRow | undefined, nextTurnId: string | undefined): RowPlace[] {
  const places = placeRows(rows, prev);
  const last = places[places.length - 1];
  if (last) last.belowTurnId = nextTurnId;
  return places;
}

/** Who the turn's prompt is from, or undefined when it draws nothing. */
export function chatPromptSender(
  turn: Pick<TurnRecord, "userMessage" | "attachments">,
  inbound: boolean,
  person: ChatPerson | null | undefined,
): ChatRowSender | undefined {
  if (inbound) return INBOUND_ROW;
  if (!turn.userMessage && !turn.attachments?.length) return undefined;
  return personRow(person?.userId);
}

/** Who a mid-turn steer row is from, matching how `TurnSteerBlockRow` draws it. */
export function steerRowSender(steer: SteerBlock, room: ChatRoom, person: ChatPerson | null | undefined): ChatRowSender {
  const presentation = steerPresentation(steer);
  if (presentation === "group") return INBOUND_ROW;
  if (presentation === "inbound" && !(messageOrigin(steer.source).via && person)) return INBOUND_ROW;
  return personRow(person?.userId ?? room.viewerId);
}

const drawsSteer = (steer: SteerBlock) => Boolean((steer.steerText || steer.text || "").trim() || steer.attachments?.length);

/** A message's row: a person's (named unless it is yours), or an inbound one. */
function messageRow(sender: ChatRowSender, person: ChatPerson | null | undefined, at: string | undefined, source?: TurnRecord["source"]): ChatRow {
  const ms = parseTimeMs(at);
  const row: ChatRow = { sender, named: sender !== INBOUND_ROW && Boolean(person && !person.isYou), startMs: ms, endMs: ms };
  const { via, where } = messageOrigin(source);
  return row.named && via ? { ...row, origin: `${via}:${where ?? ""}` } : row;
}

export interface ChatTurnPlaces {
  prompt?: RowPlace;
  /** Per segment: the captain's row, then the steer below it. */
  segments: Array<{ captain?: RowPlace; steer?: RowPlace }>;
  /** Text-only steers of old turns, in drawn order. */
  legacy: RowPlace[];
  /** The turn's first and last row, for the turns around it. */
  head?: ChatRow;
  tail?: ChatRow;
}

/** Places every row a chat turn draws. */
export function chatTurnPlaces({ room, turn, prompt, person, segments, captainShown, legacySteers, prev, nextTurnId }: {
  room: ChatRoom;
  turn: TurnRecord;
  prompt: ChatRowSender | undefined;
  person: ChatPerson | null | undefined;
  segments: readonly TurnSegment[];
  /** Per segment: the captain draws something in it. */
  captainShown: readonly boolean[];
  legacySteers: readonly string[] | undefined;
  prev: ChatRow | undefined;
  nextTurnId: string | undefined;
}): ChatTurnPlaces {
  const rows: ChatRow[] = [];
  const add = (row: ChatRow | undefined) => (row ? rows.push(row) - 1 : -1);
  const promptAt = add(prompt === undefined ? undefined : messageRow(prompt, person, turn.startedAt, turn.source));
  const segmentsAt = segments.map((seg, i) => ({
    captain: add(captainShown[i] ? { sender: CAPTAIN_ROW, named: true, startMs: seg.startedAtMs, endMs: seg.endedAtMs } : undefined),
    steer: add(seg.steerAfter && drawsSteer(seg.steerAfter)
      ? messageRow(steerRowSender(seg.steerAfter, room, person), person, seg.steerAfter.createdAt, seg.steerAfter.source)
      : undefined),
  }));
  const legacyAt = (legacySteers ?? []).filter((text) => text.trim()).map((text) =>
    add(messageRow(legacySteerPresentation(text) === "group" ? INBOUND_ROW : personRow(person?.userId ?? room.viewerId), person, undefined)));
  const places = placeTurnRows(rows, prev, nextTurnId);
  return {
    prompt: places[promptAt],
    segments: segmentsAt.map((at) => ({ captain: places[at.captain], steer: places[at.steer] })),
    legacy: legacyAt.map((at) => places[at]!),
    head: rows[0],
    tail: rows[rows.length - 1],
  };
}

export type ThreadRowPlace = RowPlace & { /** What the row stands under. */ after: "prompt" | "steer" };

/**
 * Places a captain's messages into one of its crew threads (TON-349), the only rows there with a name
 * and an avatar. Anything the crew does in between ends a group.
 */
export function threadTurnPlaces({ turn, inbound, segments, drawn }: {
  turn: TurnRecord;
  inbound: InboundMessage | null;
  segments: readonly TurnSegment[];
  /** Per segment: the crew draws something in it. */
  drawn: readonly boolean[];
}): { prompt?: RowPlace; segments: Array<{ steer?: ThreadRowPlace }> } {
  const row = (message: InboundMessage | null, at: string | undefined, files: number | undefined): ChatRow | undefined => {
    if (!isFromOwnCaptain(message) || !(message!.body.trim() || files)) return undefined;
    const ms = parseTimeMs(at);
    return { sender: CAPTAIN_ROW, named: true, startMs: ms, endMs: ms };
  };
  const other: ChatRow = { sender: INBOUND_ROW, named: false };
  const rows: ChatRow[] = [];
  const prompt = row(inbound, turn.startedAt, turn.attachments?.length);
  rows.push(prompt ?? other);
  const at = segments.map((seg, i) => {
    if (drawn[i]) rows.push(other);
    const steer = seg.steerAfter;
    if (!steer || !drawsSteer(steer)) return -1;
    const text = (steer.steerText || steer.text || "").trim();
    const message = steerPresentation(steer) === "inbound"
      ? resolveInboundMessage(text, steer.source, Boolean(steer.attachments?.some((a) => a.kind === "file")))
      : null;
    const own = row(message, steer.createdAt, steer.attachments?.length);
    return rows.push(own ?? other) - 1;
  });
  const places = placeRows(rows);
  return {
    prompt: prompt && places[0],
    segments: at.map((i) => (i > 0 && places[i]!.row.named ? { steer: { ...places[i]!, after: i === 1 ? "prompt" : "steer" } } : {})),
  };
}
