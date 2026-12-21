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
function crewSteer(steer: SteerBlock): InboundMessage | null {
  if (steerPresentation(steer) !== "inbound" || !steer.source) return null;
  const inbound = resolveInboundMessage(steer.steerText || steer.text || "", steer.source, steer.attachments?.some((a) => a.kind === "file"));
  return isCrewTraffic(inbound) ? inbound : null;
}

/** True when a segment holds something only the full turn shows. */
function segmentHasExtras(seg: TurnSegment): boolean {
  if (seg.actionCardBlocks.length > 0 || seg.errorBlocks.length > 0 || seg.endDiffBlocks.length > 0) return true;
  if (seg.subagentTasks.length > 0 || seg.liftedTextBlocks.length > 0) return true;
  // Pending gates and proposed plans of the captain's own turn live in trays; keep the full view.
  return seg.blocks.some((b) => b.kind === "approval" || b.kind === "question" || b.kind === "plan");
}

/** True when the turn record itself carries a notice the full renderer shows. */
function turnHasNotice(turn: TurnRecord): boolean {
  if (turn.status !== "completed" && turn.status !== "running" && turn.status !== "queued") return true;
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
  const requests: SequencedItem[] = crewUpdateItems(inbound!, turn.attachments).map((item) => ({ item, seq: 0 }));
  for (const seg of segments) {
    if (segmentHasExtras(seg)) return NO;
    const steer = seg.steerAfter;
    if (!steer) continue;
    const crew = crewSteer(steer);
    if (!crew) return NO;
    for (const item of crewUpdateItems(crew, steer.attachments)) requests.push({ item, seq: steer.seq });
  }
  return { draw: true, requests };
}

export type { CrewUpdateItem };

/**
 * Needs captain / Answered for each crew steer inside a turn that keeps its full view (a
 * person's turn, TON-349 L3): keyed by the steer block id. Same pairing as the update line.
 */
export function crewSteerLabels(
  segments: readonly TurnSegment[],
  replies: readonly CrewReplyEntry[],
): ReadonlyMap<string, Exclude<CrewUpdateLabel, null>> {
  const requests: SequencedItem[] = [];
  const owners: string[] = [];
  for (const seg of segments) {
    const steer = seg.steerAfter;
    if (!steer) continue;
    const crew = crewSteer(steer);
    if (!crew) continue;
    for (const item of crewUpdateItems(crew, steer.attachments)) {
      requests.push({ item, seq: steer.seq });
      owners.push(steer.id);
    }
  }
  const out = new Map<string, Exclude<CrewUpdateLabel, null>>();
  pairCrewReplies(requests, replies).forEach((p, i) => {
    if (!p.asking) return;
    const id = owners[i]!;
    const label = p.reply ? "answered" : "needs_captain";
    // One steer with several requests reads Needs captain while any is unanswered.
    if (out.get(id) !== "needs_captain") out.set(id, label);
  });
  return out;
}
