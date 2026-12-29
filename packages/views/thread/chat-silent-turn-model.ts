import type { ChatBlock, MessageSource, TextBlock, TurnRecord } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import type { TurnSegment } from "./transcript-model";

/** The marker, alone on the last line (or lines). */
const SILENT_END_RE = /(?:^|\n)\s*(?:`?\[\s*no[-_\s]?reply\s*\]`?\s*)+$/i;
/** One or more literal `[no-reply]` markers at the very start, glued straight to a word (TON-612). */
const LEADING_GLUED_SILENT_RE = /^(?:\[\s*no[-_\s]?reply\s*\])+(?=\p{L})/iu;
/** Blocks derived from a glued leading marker, so the live filter can keep the note hidden. */
const gluedAutomationNotes = new WeakSet<object>();

/** True when a derived block came from a malformed glued leading `[no-reply]` (TON-612). */
export function isGluedAutomationNote(block: object): boolean {
  return gluedAutomationNotes.has(block);
}

/** Wake-up notes the captain answers for an automation/reminder, never a person. */
export function isAutomationNoteSource(source: MessageSource | null | undefined): boolean {
  const kind = source?.kind;
  return kind === "automation" || kind === "timer" || kind === "outcome" || kind === "flow";
}

/**
 * Earlier stored automation wakes sometimes put `[no-reply]` at the start, glued to a Chinese note
 * (`[no-reply]已将 …`). Returns that note without the marker, or null when the text is not this
 * malformed shape. Spaced or newline-separated markers, code (four spaces or a tab to column four),
 * and prose are left alone.
 */
export function malformedLeadingSilentNote(content: string | null | undefined): string | null {
  if (!content) return null;
  let start = 0;
  while (start < content.length && /\s/.test(content[start]!)) start += 1;
  if (start >= content.length || content[start] !== "[") return null;
  // Markdown code-indented lines (four columns, with tabs advancing to multiples of four) stay literal.
  const lineStart = content.lastIndexOf("\n", start - 1) + 1;
  let column = 0;
  for (let i = lineStart; i < start; i += 1) {
    column += content[i] === "\t" ? 4 - (column % 4) : 1;
  }
  if (column >= 4) return null;
  const match = LEADING_GLUED_SILENT_RE.exec(content.slice(start));
  if (!match) return null;
  const note = content.slice(start + match[0].length).trim();
  return note || null;
}

/**
 * Derived copy of a turn's blocks where malformed leading silent markers on automation-wake replies
 * are normalized to the trailing marker form, without touching stored messages (TON-612). Uses the
 * turn/steer source of each text block so user text, person-opened turns, crew messages, code and
 * real answers keep their exact wording. Single forward pass; allocates only when something changes.
 */
export function normalizeAutomationSilentBlocks(
  turn: Pick<TurnRecord, "source">,
  blocks: readonly ChatBlock[],
): readonly ChatBlock[] {
  let source: MessageSource | null | undefined = turn.source;
  let out: ChatBlock[] | null = null;
  for (let i = 0; i < blocks.length; i += 1) {
    const block = blocks[i]!;
    if (block.kind === "steer") {
      source = block.source;
      if (out) out.push(block);
      continue;
    }
    if (block.kind === "text" && isAutomationNoteSource(source)) {
      const note = malformedLeadingSilentNote(block.content);
      if (note !== null) {
        if (!out) out = blocks.slice(0, i);
        const copy = { ...block, content: `${note}\n[no-reply]` };
        gluedAutomationNotes.add(copy);
        out.push(copy);
        continue;
      }
    }
    if (out) out.push(block);
  }
  return out ?? blocks;
}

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
