import type { ChatBlock, QueuedMessage, SteerBlock, TurnRecord } from "@ton618/core";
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
 * A sender key is "captain", "inbound" (crew, issue, automation and wake rows), `u:<userId>`, or
 * `t:<threadId>` for a thread's message that is drawn with its name and avatar (TON-433).
 */
export type ChatRowSender = string;

export const CAPTAIN_ROW: ChatRowSender = "captain";
export const INBOUND_ROW: ChatRowSender = "inbound";
/** The "N earlier updates" line (TON-357) stands between two rows, so they are no group. */
export const UPDATES_LINE: ChatRow = { sender: "updates", named: false };

export function personRow(userId: string | undefined): ChatRowSender {
  return `u:${userId ?? ""}`;
}

export function threadRow(threadId: string | undefined): ChatRowSender {
  return `t:${threadId ?? ""}`;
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
  /** What the captain wrote since the row above that stays out of the chat: the line above this row. */
  updates?: readonly ChatBlock[];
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

/**
 * Places waiting messages outside a chat (TON-433), by their id: a thread's stand in groups with its name and
 * avatar, a person's and an app's on their own.
 */
export function waitingPlaces(waiting: readonly QueuedMessage[]): Map<string, RowPlace> {
  const places = placeRows(waiting.map(({ source, senderUserId, createdAt }) => {
    const ms = parseTimeMs(createdAt);
    const thread = source?.kind === "thread";
    const sender = thread ? threadRow(source.threadId || source.threadCode) : source ? INBOUND_ROW : personRow(senderUserId);
    return { sender, named: thread, startMs: ms, endMs: ms };
  }));
  return new Map(waiting.map((q, i) => [q.id, places[i]!]));
}

/** Room above and below a row outside a chat: 4px inside a group, 24px around it. */
export function rowPadding(place: RowPlace | undefined): string {
  if (!place) return "py-3";
  return `${place.name || !place.row.named ? "pt-3" : "pt-0"} ${joinsGroup(place.row, place.below) ? "pb-1" : "pb-3"}`;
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
  /** The thread that wrote it, when the row shows its name and avatar. */
  thread?: string,
): ChatRowSender | undefined {
  if (thread !== undefined) return threadRow(thread);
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
  if (sender.startsWith("t:")) return { sender, named: true, startMs: ms, endMs: ms };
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
  /** Hidden updates of this turn above its first row, and those below its last one, for the next turn. */
  keptFirst?: readonly ChatBlock[];
  keptLast?: readonly ChatBlock[];
}

/** Places every row a chat turn draws. */
export function chatTurnPlaces({ room, turn, prompt, person, segments, captainShown, legacySteers, kept = [], keptAbove = [], prev, nextTurnId }: {
  room: ChatRoom;
  turn: TurnRecord;
  prompt: ChatRowSender | undefined;
  person: ChatPerson | null | undefined;
  segments: readonly TurnSegment[];
  /** Per segment: the captain draws something in it. */
  captainShown: readonly boolean[];
  legacySteers: readonly string[] | undefined;
  /** Per segment: what the captain wrote in it that stays out of the chat. */
  kept?: ReadonlyArray<readonly ChatBlock[]>;
  /** The same of the turns above, since the last row on screen. */
  keptAbove?: readonly ChatBlock[];
  prev: ChatRow | undefined;
  nextTurnId: string | undefined;
}): ChatTurnPlaces {
  const rows: ChatRow[] = [];
  const updates = new Map<number, readonly ChatBlock[]>();
  let waiting: readonly ChatBlock[] = [];
  let keptFirst: readonly ChatBlock[] = [];
  const add = (row: ChatRow | undefined) => {
    if (!row) return -1;
    const first = rows.length === 0;
    if (first) keptFirst = waiting;
    if (waiting.length > 0) rows.push(UPDATES_LINE);
    const above = first ? [...keptAbove, ...waiting] : waiting;
    waiting = [];
    const at = rows.push(row) - 1;
    if (above.length > 0) updates.set(at, above);
    return at;
  };
  const promptAt = add(prompt === undefined ? undefined : messageRow(prompt, person, turn.startedAt, turn.source));
  const segmentsAt = segments.map((seg, i) => {
    const captain = add(captainShown[i] ? { sender: CAPTAIN_ROW, named: true, startMs: seg.startedAtMs, endMs: seg.endedAtMs } : undefined);
    if (kept[i]?.length) waiting = [...waiting, ...kept[i]];
    const steer = add(seg.steerAfter && drawsSteer(seg.steerAfter)
      ? messageRow(steerRowSender(seg.steerAfter, room, person), person, seg.steerAfter.createdAt, seg.steerAfter.source)
      : undefined);
    return { captain, steer };
  });
  const legacyAt = (legacySteers ?? []).filter((text) => text.trim()).map((text) =>
    add(messageRow(legacySteerPresentation(text) === "group" ? INBOUND_ROW : personRow(person?.userId ?? room.viewerId), person, undefined)));
  if (waiting.length > 0 && rows.length > 0) rows.push(UPDATES_LINE);
  const places = placeTurnRows(rows, prev, nextTurnId);
  updates.forEach((list, at) => { places[at]!.updates = list; });
  const drawn = rows.filter((row) => row !== UPDATES_LINE);
  return {
    prompt: places[promptAt],
    segments: segmentsAt.map((at) => ({ captain: places[at.captain], steer: places[at.steer] })),
    legacy: legacyAt.map((at) => places[at]!),
    head: drawn[0],
    tail: drawn.at(-1),
    keptFirst,
    keptLast: waiting,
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
