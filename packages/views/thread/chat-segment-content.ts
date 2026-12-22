import type { ChatRoom } from "../workstreams/chat-presentation";
import type { WorkstreamTurnMeta } from "../workstreams/workstream-message-row";
import { isSilentReplyText } from "./chat-silent-turn-model";
import { shouldShowChatWorking } from "./chat-working-model";
import type { TurnSegment } from "./transcript-model";

/** What the turn as a whole adds to its first and last segment. */
export interface SegmentTurnState {
  room: ChatRoom | null;
  chatFolded: boolean;
  tailWaiting: boolean;
  chatMeta: WorkstreamTurnMeta;
  hasSetupPreStream: boolean;
  hasRetryingPreStream: boolean;
  hasTurnLevelFailure: boolean;
  cancelledNote?: string;
  canRetry: boolean;
}

export interface SegmentContent {
  /** Approvals, questions and plans still waiting on a person. */
  pendingInteractive: TurnSegment["blocks"];
  /** The segment has a message to read. */
  hasAnswer: boolean;
  /** The live "Working for …" line shows in it (chat only). */
  working: boolean;
  /** The captain (or the crew) draws anything in it. */
  drawn: boolean;
}

/** What one segment of a turn draws, before its steer. */
export function segmentContent(seg: TurnSegment, index: number, count: number, turn: SegmentTurnState): SegmentContent {
  const { room, chatMeta } = turn;
  const isFirst = index === 0;
  const isLast = index === count - 1;
  const visible = (block: { content: string }) => !(room && isSilentReplyText(block.content));
  const pendingInteractive = seg.blocks.filter(
    (b) =>
      (b.kind === "approval" && b.status === "pending") ||
      (b.kind === "question" && b.status === "pending") ||
      (b.kind === "plan" && b.status === "proposed"),
  );
  const hasText = seg.pureTextBlocks.some(visible) || seg.liftedTextBlocks.some(visible);
  const hasAnswer = hasText || Boolean(seg.finalTextBlock && !isSilentReplyText(seg.finalTextBlock.content));
  const working = shouldShowChatWorking({
    inChat: Boolean(room),
    isLastSegment: isLast,
    tailWaiting: turn.tailWaiting,
    pendingInteractive: pendingInteractive.length > 0,
    captainLive: chatMeta.showThinkingLine || chatMeta.showInlineThinking,
    segmentHasReply: hasAnswer,
  });
  const drawn =
    working ||
    hasText ||
    Boolean(seg.finalTextBlock && visible(seg.finalTextBlock)) ||
    seg.chunks.some((c) => (c.kind === "work" ? !room : !turn.chatFolded)) ||
    seg.actionCardBlocks.length > 0 ||
    seg.endDiffBlocks.length > 0 ||
    seg.errorBlocks.length > 0 ||
    (isFirst && turn.hasSetupPreStream) ||
    (isLast && (turn.hasRetryingPreStream || turn.hasTurnLevelFailure || Boolean(turn.cancelledNote) || turn.canRetry));
  return { pendingInteractive, hasAnswer, working, drawn };
}
