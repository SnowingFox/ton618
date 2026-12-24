import type { TextBlock, TurnRecord } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import type { TurnSegment } from "./transcript-model";

/** The marker, alone on the last line (or lines). */
const SILENT_END_RE = /(?:^|\n)\s*(?:`?\[\s*no[-_\s]?reply\s*\]`?\s*)+$/i;

/**
 * What stands above the marker in a text that is not meant to be read ("" = nothing), or null for a text
 * that is. Such a text is blank, or its last line is only the agreed marker `[no-reply]`: then the captain says
 * nothing to the owner, and the words above it are its own note (TON-317, TON-484). The server has the same rule
 * (`protocol.SilentReply`); both are tested with `testdata/silent_replies.json`.
 */
export function silentReplyNote(content: string | null | undefined): string | null {
  const text = (content ?? "").trim();
  if (!text) return "";
  const end = SILENT_END_RE.exec(text);
  return end ? text.slice(0, end.index).trim() : null;
}

/** True when an assistant text block is not meant to be read (`silentReplyNote`). */
export function isSilentReplyText(content: string | null | undefined): boolean {
  return silentReplyNote(content) !== null;
}

/** One copy per block, so that a turn that goes on doesn't draw the note anew with every word. */
const notesForPerson = new WeakMap<object, TextBlock>();
const shownNotes = new WeakSet<object>();

/** The note above a marker, as a text that shows whatever the captain did after it (`withNoteForPerson`). */
export function withoutMarker(block: TextBlock): TextBlock {
  const copy = notesForPerson.get(block) ?? { ...block, content: silentReplyNote(block.content) ?? block.content };
  notesForPerson.set(block, copy);
  shownNotes.add(copy);
  return copy;
}

/** This text is all that somebody gets as an answer. */
export const isNoteForPerson = (block: object): boolean => shownNotes.has(block);

/** A text that still arrives, without a last line that is the marker or can still become it. */
export function withoutArrivingMarker(text: string): string {
  const line = text.lastIndexOf("\n") + 1;
  const kept = text.slice(line).trim() && mayBecomeSilentReply(text.slice(line)) ? text.slice(0, line) : text;
  return silentReplyNote(kept) ?? (kept === text ? text : kept.trimEnd());
}

/** The text so far is, or can still become, `[no-reply]`: it must not flash as a bubble. */
export function mayBecomeSilentReply(text: string): boolean {
  let rest = text.trim().toLowerCase().replace(/^(?:`?\[\s*no[-_\s]?reply\s*\]`?\s*)+(?=[`[])/, "");
  // Each piece of the sentinel in order, as SILENT_END_RE accepts it.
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
