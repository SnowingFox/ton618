import type { ChatBlock } from "@ton618/core";
import { isSilentReplyText } from "./chat-silent-turn-model";
import { presentToolCall } from "./tool-presentation";

/**
 * What a chat turn's trace lists, in order: the tools the captain used and what it said between them
 * (TON-357). Left out are bookkeeping calls, `[no-reply]`, and the message a stretch of work ended
 * with: the chat shows that one. Text followed by anything else, even a thought, may not be shown
 * there, so it is listed.
 */
export function traceSteps(blocks: readonly ChatBlock[]): ChatBlock[] {
  const steps: ChatBlock[] = [];
  let followed = false;
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const block = blocks[i]!;
    if (block.kind === "diff" || block.kind === "error") continue; // Drawn on their own, after the text.
    if (block.kind === "tool_call") {
      if (presentToolCall(block)?.kind === "hidden") continue;
      steps.push(block);
    } else if (block.kind === "text") {
      if (isSilentReplyText(block.content)) continue;
      if (followed) steps.push(block);
    }
    followed = block.kind !== "steer";
  }
  return steps.reverse();
}

/** How many of the listed steps are tools. */
export function traceToolCount(steps: readonly ChatBlock[]): number {
  return steps.filter((block) => block.kind === "tool_call").length;
}
