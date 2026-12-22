import type { MessageSource, SteerBlock, TextBlock, TurnAttachment, TurnRecord } from "@ton618/core";
import { steerPresentation } from "./coalesced-steer-model";
import { decideCrewUpdate, type CrewUpdateDecision } from "./crew-update-decision";
import { isCrewTraffic } from "./crew-update-model";
import type { InboundMessage } from "./inbound-message-model";
import type { TurnSegment } from "./transcript-segments";

/**
 * Crew messages stay out of the captain chat (TON-357, owner): crew talk is read in the crew
 * threads. Only the crew's message rows go. The captain's replies, a person's messages, cards,
 * errors and files are drawn as in any other turn, and a turn with none of that draws nothing.
 * Ending with `[no-reply]` is the captain saying "nothing here for the owner": working notes between
 * its steps then draw nothing either, no row and no link to them (TON-379). They stay stored.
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
const SENTINEL = "[no-reply]";
function mutedWhileArriving(block: TextBlock): TextBlock {
  const text = block.content.trim().toLowerCase();
  return block.streaming && text && SENTINEL.startsWith(text) ? { ...block, content: "" } : block;
}

/**
 * The captain's last word counts as its reply also when a thought or a blank text came after it: a
 * segment keeps such a text among its steps, where a finished chat turn doesn't show it.
 */
function withLastWord(segments: readonly TurnSegment[]): readonly TurnSegment[] {
  const said = (b: TurnSegment["blocks"][number]) => b.kind !== "thinking" && !(b.kind === "text" && !b.content.trim());
  const at = segments.findLastIndex((seg) => seg.blocks.some(said));
  const seg = segments[at];
  const last = seg?.blocks.findLast(said);
  if (!seg || last?.kind !== "text" || !seg.workBlocks.includes(last)) return segments;
  const ended = { ...seg, finalTextBlock: last, workBlocks: seg.workBlocks.filter((b) => b !== last) };
  return segments.map((s, i) => (i === at ? ended : s));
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
  const hide = (hidePrompt: boolean): CrewTurnView => {
    if (!hidePrompt && !segments.some((seg) => seg.steerAfter && isHiddenCrewSteer(seg.steerAfter))) return asIs;
    return {
      ...asIs,
      hidePrompt,
      segments: (isActiveTurn ? segments : withLastWord(segments)).map((seg) => ({
        ...seg,
        finalTextBlock: seg.finalTextBlock && mutedWhileArriving(seg.finalTextBlock),
        pureTextBlocks: seg.pureTextBlocks.map(mutedWhileArriving),
        steerAfter: seg.steerAfter && isHiddenCrewSteer(seg.steerAfter) ? undefined : seg.steerAfter,
      })),
    };
  };
  if (segments.some((seg) => seg.blocks.some((b) => b.kind === "plan" || b.kind === "question" || b.kind === "approval"))) return asIs;

  const routinePrompt = isRoutineCrewMessage(turn.source, turn.userMessage, turn.attachments);
  if (!isActiveTurn && turn.source && isCrewTraffic(inbound)) {
    const decision = decideCrewUpdate({ roomPresent: true, inbound, turn, segments, chronological, hasSetupView });
    const routine = routinePrompt && segments.every((seg) => !seg.steerAfter || isHiddenCrewSteer(seg.steerAfter));
    if (decision.draw && !routine) return { ...asIs, mode: "row", decision };
  }
  return hide(routinePrompt);
}
