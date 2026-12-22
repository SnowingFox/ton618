import type { TurnRecord } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import type { TurnSegment } from "./transcript-model";

const SILENT_REPLY_RE = /^`?\[\s*no[-_\s]?reply\s*\]`?$/i;

/**
 * True when an assistant text block is blank or the agreed silent-turn sentinel (`[no-reply]`),
 * used when a captain acknowledges with an emoji reaction and intentionally skips a text reply
 * (TON-317).
 */
export function isSilentReplyText(content: string | null | undefined): boolean {
  const trimmed = (content ?? "").trim();
  if (!trimmed) return true;
  return SILENT_REPLY_RE.test(trimmed);
}

/** The text so far is, or can still become, `[no-reply]`: it must not flash as a bubble. */
export function mayBecomeSilentReply(text: string): boolean {
  let rest = text.trim().toLowerCase();
  // Each piece of the sentinel in order, as SILENT_REPLY_RE accepts it.
  for (const piece of [/^`?/, "[", /^\s*/, "no", /^[-_\s]?/, "reply", /^\s*/, "]", /^`?/]) {
    if (typeof piece !== "string") rest = rest.replace(piece, "");
    else if (rest.startsWith(piece)) rest = rest.slice(piece.length);
    else return piece.startsWith(rest);
  }
  return rest === "";
}

/** True when a single turn segment carries any visible assistant content in chat presentation. */
export function segmentHasVisibleChatContent(seg: Pick<
  TurnSegment,
  | "pureTextBlocks"
  | "liftedTextBlocks"
  | "finalTextBlock"
  | "actionCardBlocks"
  | "endDiffBlocks"
  | "errorBlocks"
  | "subagentTasks"
  | "steerAfter"
>): boolean {
  if (seg.finalTextBlock && !isSilentReplyText(seg.finalTextBlock.content)) return true;
  if (seg.pureTextBlocks.some((b) => !isSilentReplyText(b.content))) return true;
  if (seg.liftedTextBlocks.some((b) => !isSilentReplyText(b.content))) return true;
  if (seg.actionCardBlocks.length > 0) return true;
  if (seg.endDiffBlocks.length > 0) return true;
  if (seg.errorBlocks.length > 0) return true;
  if (seg.subagentTasks.length > 0) return true;
  if (seg.steerAfter) return true;
  return false;
}

/**
 * True when a completed chat turn has no visible assistant output (e.g. the captain reacted with
 * an emoji and ended silently or emitted `[no-reply]`), so the empty captain row/avatar is omitted
 * cleanly instead of rendering an orphaned avatar (TON-317).
 */
export function isSilentCompletedChatTurn({
  room,
  turnStatus,
  isActiveTurn,
  segments,
  steers,
  hasPreStreamStatus,
  canRetry,
}: {
  room: ChatRoom | null;
  turnStatus: TurnRecord["status"];
  isActiveTurn: boolean;
  segments: readonly TurnSegment[];
  steers?: readonly string[];
  hasPreStreamStatus: boolean;
  canRetry: boolean;
}): boolean {
  if (!room) return false;
  if (isActiveTurn || turnStatus !== "completed") return false;
  if (hasPreStreamStatus || canRetry) return false;
  if (steers?.some((s) => s.trim().length > 0)) return false;
  return !segments.some(segmentHasVisibleChatContent);
}
