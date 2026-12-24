import { isOptimisticTurnId, type ChatBlock, type MessageSource, type SteerBlock, type TextBlock, type ToolCallBlock, type TurnAttachment, type TurnRecord } from "@ton618/core";
import { isSilentReplyText, withoutArrivingMarker } from "./chat-silent-turn-model";
import { isNoteForPerson } from "./chat-note-for-person";
import { steerPresentation } from "./coalesced-steer-model";
import { decideCrewUpdate, type CrewUpdateDecision } from "./crew-update-decision";
import { isCrewTraffic } from "./crew-update-model";
import type { InboundMessage } from "./inbound-message-model";
import { findImageTextIndexes, isActionCardBlock, type TurnSegment } from "./transcript-segments";

/**
 * Crew messages stay out of the captain chat (TON-357, owner): crew talk is read in the crew
 * threads. Only the crew's message rows go. The captain's replies, a person's messages, cards,
 * errors and files are drawn as in any other turn, and a turn with none of that draws nothing.
 * Answering a crew message with `[no-reply]` is the captain saying "nothing here for the owner": its
 * working notes then draw nothing either, no row and no link to them (TON-379). They stay stored.
 *
 * A crew row goes only on positive evidence in what the server stored: a sender's thread id and a
 * report that asks for nothing. It stays when the crew failed, asks, proposes a plan or a flow change,
 * wants an approval or attached a file, when sender or status are missing, and when the turn failed,
 * was cancelled or holds a plan, a question or an approval. A link in the crew's text is not a file.
 *
 * The server says on each crew message whether it is news for the owner (`report`). In a turn where nobody
 * wrote, the captain's answer to a routine one stays away too, and nothing shows while the turn runs. It
 * shows once a message is done, or when the captain marked the turn for its owner. A reminder the captain set
 * for itself is routine too; one that anybody else set is not.
 * Without a mark the chat shows it: a message too many is better than one that is missing.
 */

/** A crew's flow proposal arrives as a plain message; the captain or the owner has to decide on it. */
const FLOW_PROPOSAL_RE = /^\s*(?:\[message from [^\n]*\]\s*)?\[flow proposal\]/;

const isId = (value: unknown): boolean => typeof value === "string" && value.trim() !== "";

/**
 * True for a crew message that is only news for the captain. Reads the stored source, never a sender
 * or status parsed from the text (TON-332); the text can only keep a row, not hide one.
 */
export function isRoutineCrewMessage(source: MessageSource | null | undefined, text: string, attachments: readonly TurnAttachment[] | undefined): boolean {
  if (attachments?.length) return false;
  if (source?.report === "routine" || source?.kind === "flow") return true;
  if (source?.kind === "thread") return !source.isBot && isId(source.threadId) && !FLOW_PROPOSAL_RE.test(text);
  if (source?.kind !== "crew_update" || !Array.isArray(source.items) || source.items.length === 0) return false;
  return source.items.every((it) => isId(it?.threadId) && (it.status === "completed" || (it.status === "cancelled" && source.report === "done")));
}

/**
 * A crew message shows while it waits (TON-433) and goes once its turn starts, because the chat leaves it
 * out from then on. `false` here keeps its row in the chat, drawn as it was while it waited.
 */
export const CREW_MESSAGE_GOES_ONCE_STARTED = true;

/** The chat doesn't draw this message once its turn has started. */
export function leavesOnceStarted(source: MessageSource | null | undefined, text: string, attachments: readonly TurnAttachment[] | undefined): boolean {
  return isRoutineCrewMessage(source, text, attachments) && (CREW_MESSAGE_GOES_ONCE_STARTED || source?.kind !== "thread");
}

/**
 * Who a message is for. `routine`: only the captain. `news`: the owner hears about it, once the captain has
 * an answer. `crew`: from crew, and the server didn't say. `other`: a person, or anyone else.
 */
export type MessageAudience = "routine" | "news" | "crew" | "other";

function audienceOf(source: MessageSource | null | undefined, text: string, attachments: readonly TurnAttachment[] | undefined): MessageAudience {
  if (attachments?.length) return "other";
  if (source?.report === "routine") return "routine";
  if (source?.report === "done" || source?.kind === "flow") return "news";
  return isRoutineCrewMessage(source, text, attachments) ? "crew" : "other";
}

const turnAudience = (turn: TurnRecord): MessageAudience => audienceOf(turn.source, turn.userMessage, turn.attachments);
const steerAudience = (steer: SteerBlock): MessageAudience =>
  fromOneSender(steer) ? audienceOf(steer.source, steer.steerText || steer.text || "", steer.attachments) : "other";

/** One sender's message, or several that the server put together because they have the same sender and mark. */
const fromOneSender = (steer: SteerBlock): boolean => steerPresentation(steer) === "inbound" || Boolean(steer.source?.report);

/** A mid-turn crew message whose row stays out of the chat. */
export function isHiddenCrewSteer(steer: SteerBlock): boolean {
  return fromOneSender(steer) && isRoutineCrewMessage(steer.source, steer.steerText || steer.text || "", steer.attachments);
}

/** `[no-reply]` while it streams in, alone or under a note: "[no-re" must not flash. */
function mutedWhileArriving(block: TextBlock): TextBlock {
  const content = block.streaming ? withoutArrivingMarker(block.content) : block.content;
  return content === block.content ? block : { ...block, content };
}

/** The same turn while a text in it may still turn out silent, whoever started the turn (TON-389). */
function muteArriving(segments: readonly TurnSegment[]): readonly TurnSegment[] {
  const muted = segments.map((seg) => {
    const finalTextBlock = seg.finalTextBlock && mutedWhileArriving(seg.finalTextBlock);
    const pureTextBlocks = seg.pureTextBlocks.map(mutedWhileArriving);
    return finalTextBlock === seg.finalTextBlock && pureTextBlocks.every((b, i) => b === seg.pureTextBlocks[i]) ? seg : { ...seg, finalTextBlock, pureTextBlocks };
  });
  return muted.every((seg, i) => seg === segments[i]) ? segments : muted;
}

/** The text a segment ends on: nothing the captain did or said comes after it, thoughts and blanks aside. */
function closingText(seg: TurnSegment): TextBlock | null {
  const last = seg.blocks.findLast(
    (b) => b.kind !== "thinking" && b.kind !== "diff" && b.kind !== "error" && !(b.kind === "text" && !b.content.trim()) && !(b.kind === "tool_call" && isActionCardBlock(b)),
  );
  if (last?.kind !== "text" || isSilentReplyText(last.content)) return null;
  return seg.subagentTasks.some((t) => t.seq > last.seq) ? null : last;
}

/** A file list, chart, diagram or image in a text; any `![` counts, also one with a reference link. */
const holdsMedia = (block: TextBlock) => block.content.includes("![") || findImageTextIndexes([block], -1).length > 0;

/**
 * The captain's marks that its turn is for the owner: `ton threads for-owner`, or a question it asked on an
 * issue (`via: "ask"`). They are no steps, so the segments don't hold them.
 */
export function ownerMarks(blocks: readonly ChatBlock[]): ToolCallBlock[] {
  return blocks.filter((b): b is ToolCallBlock => b.kind === "tool_call" && (b.toolKind === "for_owner" || b.toolName === "ton618_for_owner"));
}

/** What the captain meant when it marked the turn itself: its last words after the mark, else before it. */
function markedText(seg: TurnSegment, marks: readonly ToolCallBlock[]): TextBlock | undefined {
  const mark = marks.findLast((b) => (b.input as { via?: string } | undefined)?.via !== "ask");
  if (!mark) return undefined;
  const said = seg.blocks.filter((b): b is TextBlock => b.kind === "text" && !isSilentReplyText(b.content));
  return said.findLast((b) => b.seq > mark.seq) ?? said.at(-1);
}

export interface CaptainTexts {
  shown: ReadonlySet<ChatBlock>;
  /** Per segment: finished answers that stay away because they are only for crew. */
  kept: ChatBlock[][];
}

/**
 * What an ended turn shows of the captain's text; its bubbles, the crew row and the trace all go by it
 * (TON-379). Decided per segment, the part between two incoming messages, because `[no-reply]` answers
 * only what came in last. Media always shows. A segment that ends on a real text is a finished answer
 * and shows as in any chat turn. One that answers only crew and doesn't end on a text has nothing for
 * the owner: its plain texts are working notes, whatever their length or place.
 *
 * As long as only routine messages came in, a finished answer stays away as well (TON-357). News, or a mark
 * of the captain, opens the turn until a `[no-reply]`, because the captain may answer it only after the next
 * routine message. In a turn where somebody wrote no finished answer stays away, also not one before that
 * message. So a running turn can only show more, never less. `audience` tells who a message is for (null: the
 * turn's own message).
 */
export function captainTexts(segments: readonly TurnSegment[], audience: (steer: SteerBlock | null) => MessageAudience, marks: readonly ToolCallBlock[] = []): CaptainTexts {
  const shown = new Set<ChatBlock>();
  const kept: ChatBlock[][] = segments.map(() => []);
  const person = audience(null) === "other" || segments.some((seg) => seg.steerAfter && audience(seg.steerAfter) === "other");
  let onlyCrew = true;
  let open = person;
  segments.forEach((seg, i) => {
    const before = segments[i - 1];
    // Messages that came in back to back, with nothing said or done between them, are answered together.
    const answered = !before || before.subagentTasks.length > 0 || before.blocks.some((b) => b.kind !== "thinking" && !(b.kind === "text" && !b.content.trim()));
    const from = audience(before?.steerAfter ?? null);
    onlyCrew = from !== "other" && (answered || onlyCrew);
    const here = marks.filter((m) => m.seq > (before?.steerAfter?.seq ?? -1) && m.seq < (seg.steerAfter?.seq ?? Infinity));
    open ||= from !== "routine" || here.length > 0;
    // Where the server says who a message is for, the answer is one message: the captain's last word.
    const oneMessage = !person && from !== "crew";
    const closing = closingText(seg);
    const marked = closing ? undefined : markedText(seg, here);
    const drawn = new Set<ChatBlock>([...seg.pureTextBlocks, ...seg.liftedTextBlocks, ...(seg.finalTextBlock ? [seg.finalTextBlock] : [])]);
    for (const b of seg.blocks) {
      if (b.kind !== "text" || isSilentReplyText(b.content)) continue;
      if (holdsMedia(b) || isNoteForPerson(b) || b === marked || (open && (b === closing || (!oneMessage && drawn.has(b) && (closing || !onlyCrew))))) shown.add(b);
      else if (b === closing) kept[i]!.push(b);
    }
    const last = seg.blocks.findLast((b) => b.kind === "text" && b.content.trim());
    if (!person && last?.kind === "text" && isSilentReplyText(last.content)) open = false;
  });
  return { shown, kept };
}

/** The segments with exactly the texts in `shown` on screen, in the order they were written. */
function showOnly(segments: readonly TurnSegment[], shown: ReadonlySet<ChatBlock>): TurnSegment[] {
  return segments.map((seg) => {
    const texts = seg.blocks.filter((b): b is TextBlock => b.kind === "text" && shown.has(b));
    if (!seg.hasWork) return { ...seg, pureTextBlocks: texts };
    return { ...seg, liftedTextBlocks: texts.slice(0, -1), finalTextBlock: texts.at(-1) ?? null, workBlocks: seg.workBlocks.filter((b) => !shown.has(b)) };
  });
}

export interface CrewTurnView {
  /** `row`: the crew update line of TON-349. `full`: the turn, minus what `hidePrompt` and `segments` leave out. */
  mode: "full" | "row";
  /** The turn's own message is a crew message, a reminder or a nudge that stays out of the chat. */
  hidePrompt: boolean;
  segments: readonly TurnSegment[];
  /** The captain's texts on screen, once the turn has ended. Unset when the turn is drawn as any other. */
  shown?: ReadonlySet<ChatBlock>;
  /** Per segment: finished answers of the captain that are not on screen (`captainTexts`). */
  kept?: ReadonlyArray<readonly ChatBlock[]>;
  /** The crew requests of the row. */
  decision: CrewUpdateDecision;
}

const isGate = (b: ChatBlock) => b.kind === "plan" || b.kind === "question" || b.kind === "approval";

/** How a chat turn treats the crew messages in it. Outside a chat nothing changes. */
export function crewTurnView({ inChat, inbound, turn, segments: all, marks, chronological, hasSetupView, isActiveTurn }: {
  inChat: boolean;
  inbound: InboundMessage | null;
  turn: TurnRecord;
  segments: readonly TurnSegment[];
  /** `ownerMarks` of the turn. */
  marks?: readonly ToolCallBlock[];
  chronological: boolean;
  hasSetupView: boolean;
  isActiveTurn: boolean;
}): CrewTurnView {
  const segments = inChat && isActiveTurn ? muteArriving(all) : all;
  const asIs: CrewTurnView = { mode: "full", hidePrompt: false, segments, decision: { draw: false, requests: [] } };
  // What waits for its turn shows, whoever wrote it.
  if (!inChat || isOptimisticTurnId(turn.id) || turn.status === "failed" || turn.status === "cancelled" || turn.errorCode || turn.errorMessage) return asIs;
  const routinePrompt = isRoutineCrewMessage(turn.source, turn.userMessage, turn.attachments);
  const texts = (of: readonly TurnSegment[]) => captainTexts(of, (steer) => (steer ? steerAudience(steer) : turnAudience(turn)), marks);
  const hide = (hidePrompt: boolean): CrewTurnView => {
    if (!routinePrompt && !segments.some((seg) => seg.steerAfter && isHiddenCrewSteer(seg.steerAfter))) return asIs;
    // In a running turn the last part is drawn as it arrives; the parts before it are finished.
    const ended = isActiveTurn ? segments.slice(0, -1) : segments;
    const { shown, kept } = texts(ended);
    const quiet = isQuiet(turnAudience(turn)) && segments.every((seg) => !seg.steerAfter || isQuiet(steerAudience(seg.steerAfter)));
    return {
      ...asIs,
      hidePrompt,
      shown: isActiveTurn ? undefined : shown,
      kept,
      segments: [...withoutCrewWork(showOnly(ended, shown), quiet), ...segments.slice(ended.length)].map((seg) => ({
        ...seg,
        steerAfter: seg.steerAfter && isHiddenCrewSteer(seg.steerAfter) ? undefined : seg.steerAfter,
      })),
    };
  };
  if (segments.some((seg) => seg.blocks.some(isGate))) return asIs;

  const routine = routinePrompt && segments.every((seg) => !seg.steerAfter || isHiddenCrewSteer(seg.steerAfter));
  if (!isActiveTurn && !routine && turn.source && isCrewTraffic(inbound)) {
    const decision = decideCrewUpdate({ roomPresent: true, inbound, turn, segments, chronological, hasSetupView });
    const media = segments.some((seg) => seg.blocks.some((b) => b.kind === "text" && holdsMedia(b)));
    // Only crew wrote here, also where the server didn't say what the message is.
    const crewOnly = (from: MessageAudience): MessageAudience => (from === "other" ? "crew" : from);
    if (decision.draw && !media) return { ...asIs, mode: "row", ...captainTexts(segments, (steer) => crewOnly(steer ? steerAudience(steer) : turnAudience(turn)), marks), decision };
  }
  return hide(leavesOnceStarted(turn.source, turn.userMessage, turn.attachments));
}

/** The subagents of the captain are its own business in a turn that nobody wrote in. */
function withoutCrewWork(segments: readonly TurnSegment[], quiet: boolean): readonly TurnSegment[] {
  return quiet ? segments.map((seg) => ({ ...seg, subagentTasks: [], chunks: seg.chunks.filter((c) => c.kind !== "subagents") })) : segments;
}

const isQuiet = (audience: MessageAudience) => audience === "routine" || audience === "news";

/**
 * The part of a running turn that shows, or null to draw the turn as it runs. When nobody wrote in it, that is
 * what is finished: everything up to the last message that came in, and cards and errors after it. It is
 * then drawn like an ended turn, so without a Working line.
 */
export function finishedPart(turn: TurnRecord, blocks: readonly ChatBlock[]): readonly ChatBlock[] | null {
  if (!isQuiet(turnAudience(turn)) || blocks.some((b) => isGate(b) || (b.kind === "steer" && !isQuiet(steerAudience(b))))) return null;
  const last = blocks.findLastIndex((b) => b.kind === "steer");
  return blocks.filter((b, i) => i <= last || b.kind === "error" || (b.kind === "tool_call" && isActionCardBlock(b)));
}
