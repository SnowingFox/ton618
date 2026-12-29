import * as React from "react";
import type { ChatBlock, TaskBlock } from "@ton618/core";
import { isSilentReplyText } from "./chat-silent-turn-model";
import { presentToolCall } from "./tool-presentation";
import { getTaskFamily, isSubagentToolCall, partitionTurnBlocks } from "./transcript-model";

/**
 * What a chat turn's trace lists, in order: the tools the captain used and everything it said that the
 * chat does not show (TON-357). It mirrors how a turn is drawn (`finalizeTurnSegment`): between two
 * mid-turn messages, a stretch of only text is shown whole; in a stretch with work, only its last
 * block can be on screen. A closing `[no-reply]` or blank text takes that last place without being
 * shown, so the words before it are listed. Bookkeeping calls and `[no-reply]` itself never are.
 * With `shown` (a turn with crew messages, TON-379) the texts on screen are known, not worked out.
 */
export function traceSteps(
  turnBlocks: readonly ChatBlock[],
  shown?: ReadonlySet<ChatBlock> | null,
  subagents: readonly TaskBlock[] = partitionTurnBlocks(turnBlocks).subagentTasks,
): ChatBlock[] {
  const blocks = withSubagents(turnBlocks, subagents);
  const listed = new Set<ChatBlock>(subagents);
  if (shown) {
    return blocks.filter((b) => (b.kind === "text" ? !shown.has(b) && !isSilentReplyText(b.content) : listed.has(b) || (b.kind === "tool_call" && presentToolCall(b)?.kind !== "hidden")));
  }
  const steps: ChatBlock[] = [];
  let stretch: ChatBlock[] = [];
  const close = () => {
    const last = stretch[stretch.length - 1];
    if (stretch.some((b) => b.kind !== "text")) {
      steps.push(...stretch.filter((b) => b.kind === "tool_call" || listed.has(b) || (b.kind === "text" && b !== last && !isSilentReplyText(b.content))));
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

/** The turn's blocks with each of its subagents once, as the turn draws it: settled, and not once more by its call or twin. */
function withSubagents(blocks: readonly ChatBlock[], subagents: readonly TaskBlock[]): ChatBlock[] {
  const rest = blocks.filter((b) => !(b.kind === "tool_call" ? isSubagentToolCall(b) : b.kind === "task" && getTaskFamily(b.task) === "subagent"));
  const out: ChatBlock[] = [];
  const waiting = [...subagents].sort((a, b) => a.seq - b.seq);
  for (const block of rest) {
    while (waiting[0] && waiting[0].seq < block.seq) out.push(waiting.shift()!);
    out.push(block);
  }
  return [...out, ...waiting];
}

/** The subagents of the turn being drawn (its partition), or null to work them out. */
export const TurnSubagentsContext = React.createContext<readonly TaskBlock[] | null>(null);

/** The captain's texts on screen in the turn being drawn (`captainTexts`), or null to work them out. */
export const ShownTextsContext = React.createContext<ReadonlySet<ChatBlock> | null>(null);

const NO_BLOCKS: readonly ChatBlock[] = [];

/** The trace of the turn being drawn. */
export function useTraceSteps(blocks: readonly ChatBlock[] = NO_BLOCKS): ChatBlock[] {
  const shown = React.useContext(ShownTextsContext);
  const subagents = React.useContext(TurnSubagentsContext);
  return React.useMemo(() => traceSteps(blocks, shown, subagents ?? undefined), [blocks, shown, subagents]);
}

/** How many of the listed steps are tools or subagents. */
export function traceToolCount(steps: readonly ChatBlock[]): number {
  return steps.filter((block) => block.kind === "tool_call" || block.kind === "task").length;
}
