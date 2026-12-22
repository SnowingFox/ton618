import type { SteerBlock, TextBlock, TurnAttachment, TurnRecord } from "@ton618/core";
import { isSilentReplyText } from "./chat-silent-turn-model";
import { crewSteer, decideCrewUpdate, type CrewUpdateDecision } from "./crew-update-decision";
import { crewUpdateItems, isCrewTraffic, type CrewUpdateItem } from "./crew-update-model";
import type { InboundMessage } from "./inbound-message-model";
import type { TurnSegment } from "./transcript-segments";

/**
 * Crew messages stay out of the captain chat (TON-357, owner): crew talk is read in the crew
 * threads. Only the crew's message rows go. What the captain wrote, a person's messages, cards,
 * errors and files are drawn as in any other turn, and a turn with none of that draws nothing. The
 * captain stays silent by ending with `[no-reply]`; nothing it wrote is dropped.
 *
 * A crew row stays when it needs a look (the crew failed, asks, proposes a plan or wants an approval),
 * carries a file, or has no stored crew sender, and when the turn failed, was cancelled or holds a
 * plan, a question or an approval. A picture or a link in the crew's text is not a file.
 */

/** Crew reports that ask for nothing: finished work and plain messages. Anything else keeps its row. */
const ROUTINE = new Set(["completed", "message"]);

function isRoutine(items: readonly CrewUpdateItem[], attachments: readonly TurnAttachment[] | undefined): boolean {
  return items.length > 0 && !attachments?.length && items.every((it) => ROUTINE.has(it.status) && !it.attachments?.length);
}

/** A mid-turn crew message whose row stays out of the chat. */
export function isHiddenCrewSteer(steer: SteerBlock): boolean {
  const crew = crewSteer(steer);
  return crew !== null && isRoutine(crewUpdateItems(crew, steer.attachments), steer.attachments);
}

/** `[no-reply]` while it streams in: "[no-re" must not flash as a bubble. */
const SENTINEL = "[no-reply]";
function mutedWhileArriving(block: TextBlock): TextBlock {
  const text = block.content.trim().toLowerCase();
  return block.streaming && text && SENTINEL.startsWith(text) ? { ...block, content: "" } : block;
}

/** What the captain said between its steps, which a finished chat turn shows only in its trace. */
function hasNarration(segments: readonly TurnSegment[]): boolean {
  return segments.some((seg) => seg.workBlocks.some((b) => b.kind === "text" && !isSilentReplyText(b.content)));
}

function saysSomething(seg: TurnSegment): boolean {
  return [seg.finalTextBlock, ...seg.pureTextBlocks, ...seg.liftedTextBlocks].some((b) => b && !isSilentReplyText(b.content));
}

export interface CrewTurnView {
  /** `row`: the crew update line of TON-349. `full`: the turn, minus what `hidePrompt` and `segments` leave out. */
  mode: "full" | "row";
  /** The turn's own message is a crew message that stays out of the chat. */
  hidePrompt: boolean;
  segments: readonly TurnSegment[];
  /** The crew requests of the row. */
  decision: CrewUpdateDecision;
}

/** How a chat turn treats the crew messages in it. Outside a chat nothing changes. */
export function crewTurnView({ inChat, inbound, turn, segments, chronological, hasSetupView, isActiveTurn }: {
  inChat: boolean;
  inbound: InboundMessage | null;
  turn: TurnRecord;
  segments: readonly TurnSegment[];
  chronological: boolean;
  hasSetupView: boolean;
  isActiveTurn: boolean;
}): CrewTurnView {
  const asIs: CrewTurnView = { mode: "full", hidePrompt: false, segments, decision: { draw: false, requests: [] } };
  if (!inChat || turn.status === "failed" || turn.status === "cancelled" || turn.errorCode || turn.errorMessage) return asIs;
  // Only the server's stored sender counts: a person may have pasted a crew message (TON-332).
  const fromCrew = Boolean(turn.source) && isCrewTraffic(inbound);
  const hide = (hidePrompt: boolean, hidden: (steer: SteerBlock) => boolean): CrewTurnView => {
    if (!hidePrompt && !segments.some((seg) => seg.steerAfter && hidden(seg.steerAfter))) return asIs;
    return {
      ...asIs,
      hidePrompt,
      segments: segments.map((seg) => ({
        ...seg,
        finalTextBlock: seg.finalTextBlock && mutedWhileArriving(seg.finalTextBlock),
        pureTextBlocks: seg.pureTextBlocks.map(mutedWhileArriving),
        steerAfter: seg.steerAfter && hidden(seg.steerAfter) ? undefined : seg.steerAfter,
      })),
    };
  };
  // While a turn that crew started runs there is only the captain's Working line. What needs a look
  // comes with the finished turn.
  if (fromCrew && isActiveTurn) return hide(true, (steer) => crewSteer(steer) !== null);
  if (segments.some((seg) => seg.blocks.some((b) => b.kind === "plan" || b.kind === "question" || b.kind === "approval"))) return asIs;
  if (!fromCrew) return hide(false, isHiddenCrewSteer);

  const routinePrompt = isRoutine(crewUpdateItems(inbound!, turn.attachments), turn.attachments);
  const decision = decideCrewUpdate({ roomPresent: true, inbound, turn, segments, chronological, hasSetupView });
  if (decision.draw) {
    const routine = routinePrompt && segments.every((seg) => !seg.steerAfter || isHiddenCrewSteer(seg.steerAfter));
    // A silent turn has no bubble to open its steps from: what it said on the way stays in the row.
    const unreachable = hasNarration(segments) && !segments.some(saysSomething);
    if (!routine || unreachable) return { ...asIs, mode: "row", decision };
  }
  return hide(routinePrompt, isHiddenCrewSteer);
}
