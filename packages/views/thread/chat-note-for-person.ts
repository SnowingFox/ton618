import type { ChatBlock, MessageSource, TurnRecord } from "@ton618/core";
import { silentReplyNote } from "./chat-silent-turn-model";

const fromPerson = (source: MessageSource | null | undefined): boolean => !source?.kind || source.kind === "connector";

/**
 * The blocks of a captain's turn, where the note above a `[no-reply]` is a normal text when somebody would get no
 * answer without it (TON-484): a person who wrote in the turn, or the owner when the captain marked the turn for
 * them (`ton threads for-owner`). Only the first note after that, because later ones answer whoever wrote later, and
 * only while nothing else answers them. The server has the same rule (`protocol.AnswerOf`). In a part of only texts
 * the chat draws every one of them, so there an earlier text is an answer too.
 */
export function withNoteForPerson(turn: Pick<TurnRecord, "source">, blocks: readonly ChatBlock[]): readonly ChatBlock[] {
  let note = -1;
  let endsPart = true;
  let onlyTexts = true;
  let asked = fromPerson(turn.source);
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const b = blocks[i]!;
    if (b.kind === "steer") {
      endsPart = true;
      onlyTexts = true;
      if (fromPerson(b.source)) {
        asked = true;
        break;
      }
    } else if (b.kind === "tool_call" && b.toolName === "ton618_for_owner" && (b.input as { via?: string } | undefined)?.via !== "ask") {
      asked = true;
      break;
    } else if (b.kind === "text" && b.content.trim()) {
      const above = endsPart || onlyTexts ? silentReplyNote(b.content) : "";
      if (above === null) return blocks;
      if (above) note = i;
      endsPart = false;
    } else if (b.kind !== "text") onlyTexts = false;
  }
  if (!asked || note < 0) return blocks;
  return blocks.map((b, i) => (i === note ? withoutMarker(b) : b));
}

/** One copy per block, so that a turn that goes on doesn't draw the note anew with every word. */
const copies = new WeakMap<ChatBlock, ChatBlock>();
const notes = new WeakSet<ChatBlock>();
/** This text is all that somebody gets as an answer: it shows, whatever the captain did after it. */
export const isNoteForPerson = (block: ChatBlock): boolean => notes.has(block);
function withoutMarker(block: ChatBlock): ChatBlock {
  if (block.kind !== "text") return block;
  const copy = copies.get(block) ?? { ...block, content: silentReplyNote(block.content) ?? block.content };
  copies.set(block, copy);
  notes.add(copy);
  return copy;
}
