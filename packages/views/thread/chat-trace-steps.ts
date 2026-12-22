import type { ChatBlock } from "@ton618/core";
import { isSilentReplyText } from "./chat-silent-turn-model";
import { presentToolCall } from "./tool-presentation";

/**
 * What a chat message's trace lists, in order: the tools the captain used and what it said between
 * them. The chat shows only the message a stretch of work ended with, so the words before that are
 * read here (TON-357). Bookkeeping calls and `[no-reply]` are left out.
 */
export function traceSteps(blocks: readonly ChatBlock[]): ChatBlock[] {
  return blocks.filter((block, i) => {
    if (block.kind === "tool_call") return presentToolCall(block)?.kind !== "hidden";
    if (block.kind !== "text" || isSilentReplyText(block.content)) return false;
    const next = blocks.slice(i + 1).find((b) => b.kind !== "thinking");
    return next !== undefined && next.kind !== "steer";
  });
}
