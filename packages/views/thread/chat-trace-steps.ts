import * as React from "react";
import type { ChatBlock } from "@ton618/core";
import { isSilentReplyText } from "./chat-silent-turn-model";
import { presentToolCall } from "./tool-presentation";
import { getTaskFamily } from "./transcript-model";

/**
 * What a chat turn's trace lists, in order: the tools the captain used and everything it said that the
 * chat does not show (TON-357). It mirrors how a turn is drawn (`finalizeTurnSegment`): between two
 * mid-turn messages, a stretch of only text is shown whole; in a stretch with work, only its last
 * block can be on screen. A closing `[no-reply]` or blank text takes that last place without being
 * shown, so the words before it are listed. Bookkeeping calls and `[no-reply]` itself never are.
 * With `shown` (a turn with crew messages, TON-379) the texts on screen are known, not worked out.
 */
export function traceSteps(blocks: readonly ChatBlock[], shown?: ReadonlySet<ChatBlock> | null): ChatBlock[] {
  const uncalled = subagentsWithoutCall(blocks);
  if (shown) {
    return blocks.filter((b) => (b.kind === "text" ? !shown.has(b) && !isSilentReplyText(b.content) : uncalled.has(b) || (b.kind === "tool_call" && presentToolCall(b)?.kind !== "hidden")));
  }
  const steps: ChatBlock[] = [];
  let stretch: ChatBlock[] = [];
  const close = () => {
    const last = stretch[stretch.length - 1];
    if (stretch.some((b) => b.kind !== "text")) {
      steps.push(...stretch.filter((b) => b.kind === "tool_call" || uncalled.has(b) || (b.kind === "text" && b !== last && !isSilentReplyText(b.content))));
    }
    stretch = [];
  };
  for (const block of blocks) {
    if (block.kind === "steer") close();
    // Diffs and errors are drawn on their own; bookkeeping calls are not part of the turn at all.
    else if (block.kind !== "diff" && block.kind !== "error" && !(block.kind === "tool_call" && presentToolCall(block)?.kind === "hidden")) stretch.push(block);
  }
  close();
  return steps;
}

/** Subagents that the harness reports without a tool call; one with a call is listed by that. */
function subagentsWithoutCall(blocks: readonly ChatBlock[]): ReadonlySet<ChatBlock> {
  const calls = new Set(blocks.flatMap((b) => (b.kind === "tool_call" ? [b.callId] : [])));
  return new Set(blocks.filter((b) => b.kind === "task" && getTaskFamily(b.task) === "subagent" && !b.task.parentTaskId && !calls.has(b.task.taskId) && !(b.task.callId && calls.has(b.task.callId))));
}

/** The captain's texts on screen in the turn being drawn (`captainTexts`), or null to work them out. */
export const ShownTextsContext = React.createContext<ReadonlySet<ChatBlock> | null>(null);

const NO_BLOCKS: readonly ChatBlock[] = [];

/** The trace of the turn being drawn. */
export function useTraceSteps(blocks: readonly ChatBlock[] = NO_BLOCKS): ChatBlock[] {
  const shown = React.useContext(ShownTextsContext);
  return React.useMemo(() => traceSteps(blocks, shown), [blocks, shown]);
}

/** How many of the listed steps are tools. */
export function traceToolCount(steps: readonly ChatBlock[]): number {
  return steps.filter((block) => block.kind === "tool_call").length;
}
