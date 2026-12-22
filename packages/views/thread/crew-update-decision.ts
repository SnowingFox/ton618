import type { SteerBlock, TurnRecord } from "@ton618/core";
import { steerPresentation } from "./coalesced-steer-model";
import {
  crewUpdateItems,
  isCrewTraffic,
  pairCrewReplies,
  type CrewReplyEntry,
  type CrewUpdateItem,
  type CrewUpdateLabel,
  type SequencedItem,
} from "./crew-update-model";
import { resolveInboundMessage, type InboundMessage } from "./inbound-message-model";
import type { TurnSegment } from "./transcript-model";

/**
 * When a captain turn may draw as one crew update line (TON-349). Conservative by rule (review of
 * #314, captain direction): only when we are SURE the turn is crew traffic and harmless.
 *
 * Every message in the turn must be known crew traffic: the prompt AND every steer (an owner's
 * message through Lark, an issue comment, a schedule, a folded group or a sender we can't tell
 * keeps the full turn). And the turn must hold nothing the line would hide: decision cards,
 * errors, diffs, subagents, images, a restart or cancellation notice, setup or retry status.
 */
export interface CrewUpdateDecision {
  draw: boolean;
  /** Requests in arrival order (prompt first, then each crew steer at its block seq). */
  requests: SequencedItem[];
}

const NO: CrewUpdateDecision = { draw: false, requests: [] };

/** A crew steer's inbound view, or null when the steer is anything else or uncertain. */
export function crewSteer(steer: SteerBlock): InboundMessage | null {
  if (steerPresentation(steer) !== "inbound" || !steer.source) return null;
  const inbound = resolveInboundMessage(steer.steerText || steer.text || "", steer.source, steer.attachments?.some((a) => a.kind === "file"));
  return isCrewTraffic(inbound) ? inbound : null;
}

/**
 * Anything that MAY be an image or a file reference in captain text keeps the full view (review
 * v3 M2, conservative on purpose): any `![` (inline, reference-style or with bracketed alt),
 * `<img`, a reference definition line, a Drive/attachment URL, or an image file name.
 */
const MAYBE_MEDIA_RE = /!\[|<img\b|^\s*\[[^\]]+\]:\s*\S|\/api\/(?:drive|threads\/[^/\s]+\/attachments)\/|\.(?:png|jpe?g|gif|webp|svg|avif|bmp|pdf|mp4|mov)\b/im;

/** True when a segment holds something only the full turn shows. */
function segmentHasExtras(seg: TurnSegment): boolean {
  if (seg.actionCardBlocks.length > 0 || seg.errorBlocks.length > 0 || seg.endDiffBlocks.length > 0) return true;
  if (seg.subagentTasks.length > 0 || seg.liftedTextBlocks.length > 0) return true;
  const texts = [...seg.pureTextBlocks, ...(seg.finalTextBlock ? [seg.finalTextBlock] : [])];
  if (texts.some((b) => MAYBE_MEDIA_RE.test(b.content))) return true;
  // Pending gates and proposed plans of the captain's own turn live in trays; keep the full view.
  return seg.blocks.some((b) => b.kind === "approval" || b.kind === "question" || b.kind === "plan");
}

/**
 * True when the turn record itself carries a notice the full renderer shows, or the turn is
 * still live (review v2 M9): a running turn streams through the normal live path (Working,
 * streaming text) and folds into the line only once it has ended.
 */
function turnHasNotice(turn: TurnRecord): boolean {
  if (turn.status !== "completed") return true;
  if (turn.errorCode || turn.errorMessage) return true;
  if (turn.machineStatus || turn.sandboxStatus || turn.retrying) return true;
  return Boolean(turn.setupStatus && turn.setupStatus.phase && turn.setupStatus.phase !== "ready");
}

/**
 * Decides whether a captain turn draws as a crew update line. `inbound` is the turn prompt's
 * inbound view; `hasSetupView` is true when the page attached a setup status to the turn.
 */
export function decideCrewUpdate({
  roomPresent,
  inbound,
  turn,
  segments,
  chronological,
  hasSetupView,
}: {
  roomPresent: boolean;
  inbound: InboundMessage | null;
  turn: TurnRecord;
  segments: readonly TurnSegment[];
  chronological: boolean;
  hasSetupView: boolean;
}): CrewUpdateDecision {
  if (!roomPresent || !isCrewTraffic(inbound) || hasSetupView || turnHasNotice(turn)) return NO;
  // Legacy steers with no blocks: we can't tell who sent them.
  if (!chronological && (turn.steers ?? []).some((t) => t.trim())) return NO;
  for (const seg of segments) {
    if (segmentHasExtras(seg)) return NO;
    if (seg.steerAfter && !crewSteer(seg.steerAfter)) return NO;
  }
  return { draw: true, requests: crewRequests(inbound, turn, segments) };
}

export type { CrewUpdateItem };

/**
 * The turn's crew requests in arrival order, for both renderers (review v2 M7): the opening
 * prompt first (seq 0) when it is crew traffic, then each crew steer at its block seq. `owner`
 * is the steer block id a request came with (empty for the prompt).
 */
export function crewRequests(
  inbound: InboundMessage | null,
  turn: Pick<TurnRecord, "attachments">,
  segments: readonly TurnSegment[],
): Array<SequencedItem & { owner: string }> {
  const out: Array<SequencedItem & { owner: string }> = [];
  if (isCrewTraffic(inbound)) {
    for (const item of crewUpdateItems(inbound!, turn.attachments)) out.push({ item, seq: 0, owner: "" });
  }
  for (const seg of segments) {
    const steer = seg.steerAfter;
    const crew = steer ? crewSteer(steer) : null;
    if (!steer || !crew) continue;
    for (const item of crewUpdateItems(crew, steer.attachments)) out.push({ item, seq: steer.seq, owner: steer.id });
  }
  return out;
}

/**
 * Needs captain / Answered for each crew steer of a turn that keeps its full view (TON-349 L3),
 * keyed by steer block id. Pairs over the same ordered list as the update line, opening prompt
 * included, so switching renderers never changes which request a reply answered (M7).
 */
export function crewSteerLabels(
  requests: ReadonlyArray<SequencedItem & { owner: string }>,
  replies: readonly CrewReplyEntry[],
): ReadonlyMap<string, Exclude<CrewUpdateLabel, null>> {
  const out = new Map<string, Exclude<CrewUpdateLabel, null>>();
  pairCrewReplies(requests, replies).forEach((p, i) => {
    const id = requests[i]!.owner;
    if (!p.asking || !id) return;
    const label = p.reply ? "answered" : "needs_captain";
    // One steer with several requests reads Needs captain while any is unanswered.
    if (out.get(id) !== "needs_captain") out.set(id, label);
  });
  return out;
}
