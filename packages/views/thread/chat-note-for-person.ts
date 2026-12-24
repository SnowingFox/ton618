import type { ChatBlock, MessageSource, TextBlock, TurnRecord } from "@ton618/core";
import { silentReplyNote, withoutMarker } from "./chat-silent-turn-model";
import { partitionTurnBlocks, splitTurnIntoSegments, type TurnSegment } from "./transcript-segments";

const fromPerson = (source: MessageSource | null | undefined): boolean => !source?.kind || source.kind === "connector";

/** Where somebody was last owed an answer: a person's message, or the captain's mark for its owner. -1 is the turn's own message. */
function askedAt(turn: Pick<TurnRecord, "source">, blocks: readonly ChatBlock[]): number | null {
  const last = blocks.findLastIndex((b) =>
    b.kind === "steer" ? fromPerson(b.source) : b.kind === "tool_call" && b.toolName === "ton618_for_owner" && (b.input as { via?: string } | undefined)?.via !== "ask");
  return last >= 0 || fromPerson(turn.source) ? last : null;
}

/** The texts of a part that the chat draws. A silent one is drawn as nothing, but takes the place of the last text. */
const drawnTexts = (seg: TurnSegment): TextBlock[] => [...seg.pureTextBlocks, ...seg.liftedTextBlocks, ...(seg.finalTextBlock ? [seg.finalTextBlock] : [])];

/**
 * The blocks of a captain's turn, where the note above a `[no-reply]` is a normal text when somebody would get no
 * answer without it (TON-484): a person who wrote in the turn, or the owner when the captain marked the turn for
 * them (`ton threads for-owner`). It is the note the first part after that ends on, because later ones answer whoever
 * wrote later, and only while the chat draws nothing else for them. The server goes by the text each part ends on
 * (`protocol.AnswerOf`).
 */
export function withNoteForPerson(turn: Pick<TurnRecord, "source" | "completedAt">, blocks: readonly ChatBlock[]): readonly ChatBlock[] {
  const asked = askedAt(turn, blocks);
  if (asked === null) return blocks;
  const after = new Set(blocks.slice(asked + 1));
  const isNote = (b: ChatBlock) => b.kind === "text" && Boolean(silentReplyNote(b.content));
  if (![...after].some(isNote)) return blocks;
  const parts = splitTurnIntoSegments(partitionTurnBlocks(blocks), undefined, turn.completedAt ? 0 : undefined);
  if (parts.some((part) => drawnTexts(part).some((b) => after.has(b) && silentReplyNote(b.content) === null))) return blocks;
  for (const part of parts) {
    const texts = part.blocks.filter((b): b is TextBlock => b.kind === "text" && after.has(b) && b.content.trim() !== "");
    const note = part.hasWork ? texts.slice(-1).find(isNote) : texts.findLast(isNote);
    if (note) return blocks.map((b) => (b === note ? withoutMarker(note) : b));
  }
  return blocks;
}
