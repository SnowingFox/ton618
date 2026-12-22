import type { ChatBlock, MessageSource, SteerBlock, TextBlock, TurnAttachment, TurnRecord } from "@ton618/core";
import { isSilentReplyText, mayBecomeSilentReply } from "./chat-silent-turn-model";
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
  if (source?.kind === "thread") return !source.isBot && isId(source.threadId) && !FLOW_PROPOSAL_RE.test(text);
  if (source?.kind !== "crew_update" || !Array.isArray(source.items) || source.items.length === 0) return false;
  return source.items.every((it) => isId(it?.threadId) && it.status === "completed");
}

/** A mid-turn crew message whose row stays out of the chat. */
export function isHiddenCrewSteer(steer: SteerBlock): boolean {
  return steerPresentation(steer) === "inbound" && isRoutineCrewMessage(steer.source, steer.steerText || steer.text || "", steer.attachments);
}

/** `[no-reply]` while it streams in: "[no-re" must not flash as a bubble. */
function mutedWhileArriving(block: TextBlock): TextBlock {
  return block.streaming && block.content && mayBecomeSilentReply(block.content) ? { ...block, content: "" } : block;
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
 * What an ended turn shows of the captain's text; its bubbles, the crew row and the trace all go by it
 * (TON-379). Decided per segment, the part between two incoming messages, because `[no-reply]` answers
 * only what came in last. Media always shows. A segment that ends on a real text is a finished answer
 * and shows as in any chat turn. One that answers only crew and doesn't end on a text has nothing for
 * the owner: its plain texts are working notes, whatever their length or place.
 * `fromCrew` tells whether a message is the crew's (null: the turn's own message).
 */
export function shownTexts(segments: readonly TurnSegment[], fromCrew: (steer: SteerBlock | null) => boolean): ReadonlySet<ChatBlock> {
  const shown = new Set<ChatBlock>();
  let onlyCrew = true;
  segments.forEach((seg, i) => {
    const before = segments[i - 1];
    // Messages that came in back to back, with nothing said or done between them, are answered together.
    const answered = !before || before.subagentTasks.length > 0 || before.blocks.some((b) => b.kind !== "thinking" && !(b.kind === "text" && !b.content.trim()));
    onlyCrew = fromCrew(before?.steerAfter ?? null) && (answered || onlyCrew);
    const closing = closingText(seg);
    const drawn = new Set<ChatBlock>([...seg.pureTextBlocks, ...seg.liftedTextBlocks, ...(seg.finalTextBlock ? [seg.finalTextBlock] : [])]);
    for (const b of seg.blocks) {
      if (b.kind !== "text" || isSilentReplyText(b.content)) continue;
      if (holdsMedia(b) || b === closing || (drawn.has(b) && (closing || !onlyCrew))) shown.add(b);
    }
  });
  return shown;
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
  /** The turn's own message is a crew message that stays out of the chat. */
  hidePrompt: boolean;
  segments: readonly TurnSegment[];
  /** The captain's texts on screen, once the turn has ended. Unset when the turn is drawn as any other. */
  shown?: ReadonlySet<ChatBlock>;
  /** The crew requests of the row. */
  decision: CrewUpdateDecision;
}

/** How a chat turn treats the crew messages in it. Outside a chat nothing changes. */
export function crewTurnView({ inChat, inbound, turn, segments: all, chronological, hasSetupView, isActiveTurn }: {
  inChat: boolean;
  inbound: InboundMessage | null;
  turn: TurnRecord;
  segments: readonly TurnSegment[];
  chronological: boolean;
  hasSetupView: boolean;
  isActiveTurn: boolean;
}): CrewTurnView {
  const segments = inChat && isActiveTurn ? muteArriving(all) : all;
  const asIs: CrewTurnView = { mode: "full", hidePrompt: false, segments, decision: { draw: false, requests: [] } };
  if (!inChat || turn.status === "failed" || turn.status === "cancelled" || turn.errorCode || turn.errorMessage) return asIs;
  const hide = (hidePrompt: boolean): CrewTurnView => {
    if (!hidePrompt && !segments.some((seg) => seg.steerAfter && isHiddenCrewSteer(seg.steerAfter))) return asIs;
    const shown = isActiveTurn ? undefined : shownTexts(segments, (steer) => (steer ? isHiddenCrewSteer(steer) : hidePrompt));
    return {
      ...asIs,
      hidePrompt,
      shown,
      segments: (shown ? showOnly(segments, shown) : segments).map((seg) => ({
        ...seg,
        steerAfter: seg.steerAfter && isHiddenCrewSteer(seg.steerAfter) ? undefined : seg.steerAfter,
      })),
    };
  };
  if (segments.some((seg) => seg.blocks.some((b) => b.kind === "plan" || b.kind === "question" || b.kind === "approval"))) return asIs;

  const routinePrompt = isRoutineCrewMessage(turn.source, turn.userMessage, turn.attachments);
  const routine = routinePrompt && segments.every((seg) => !seg.steerAfter || isHiddenCrewSteer(seg.steerAfter));
  if (!isActiveTurn && !routine && turn.source && isCrewTraffic(inbound)) {
    const decision = decideCrewUpdate({ roomPresent: true, inbound, turn, segments, chronological, hasSetupView });
    const media = segments.some((seg) => seg.blocks.some((b) => b.kind === "text" && holdsMedia(b)));
    if (decision.draw && !media) return { ...asIs, mode: "row", shown: shownTexts(segments, () => true), decision };
  }
  return hide(routinePrompt);
}
