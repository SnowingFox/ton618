import type { ChatBlock } from "@ton618/core";
import {
  buildStepGroupSummary,
  classifyExplorationTool,
  computeExplorationCounts,
  type TranscriptStep,
} from "@ton618/ui";
import { toTranscriptStep } from "./transcript-steps";

interface Activity {
  id: string;
  kind: "thinking" | "files" | "tools";
  label: string;
  since?: number;
}

/** Summarize the main agent's work only. Keep tool arguments, outputs and thought
 * contents out of the presentation, even for a single command or thought. */
export function chatActivity(blocks: readonly ChatBlock[]) {
  const steps = blocks
    .filter((b) => b.kind === "thinking" || b.kind === "tool_call" || b.kind === "task")
    .map(toTranscriptStep);
  const activities: Activity[] = [];
  const tools: TranscriptStep[] = [];
  let run: TranscriptStep[] = [];
  let running = false;

  function flush() {
    const first = run[0];
    if (!first) return;
    const category = classifyExplorationTool(first);
    const label = buildStepGroupSummary(computeExplorationCounts(run), first.status === "running").label;
    activities.push({
      id: first.id,
      kind: category === "file" || category === "directory" ? "files" : "tools",
      label: first.status === "error" ? `${label} · failed` : label,
    });
    run = [];
  }

  for (const step of steps) {
    if (step.kind === "thinking") {
      flush();
      activities.push({
        id: step.id,
        kind: "thinking",
        label: step.status === "running" ? "Thinking" : "Thought",
        since: step.status === "running" && step.block.createdAt ? Date.parse(step.block.createdAt) : undefined,
      });
      continue;
    }
    const category = classifyExplorationTool(step);
    if (step.status === "running") running = true;
    if (run[0] && (classifyExplorationTool(run[0]) !== category || run[0].status !== step.status)) flush();
    if (!category) {
      activities.push({
        id: step.id, kind: "tools",
        label: step.status === "running" ? "Using a tool" : step.status === "error" ? "Tool failed" : "Used a tool",
      });
      continue;
    }
    tools.push(step);
    run.push(step);
  }
  flush();
  const summary = tools.length
    ? buildStepGroupSummary(computeExplorationCounts(tools), running).label
    : activities.find((a) => a.kind === "tools")?.label;
  return { summary, activities };
}

/**
 * One live state per chat turn (TON-335): the Working line shows only while the turn is still
 * working and its newest segment has no visible reply yet. Once the reply bubble is there (even
 * while it streams), the bubble is the live state and Working goes away, so a finished reply and
 * "Working · 6s" are never on screen together.
 */
export function shouldShowChatWorking({
  inChat,
  isLastSegment,
  tailWaiting,
  pendingInteractive,
  captainLive,
  segmentHasReply,
}: {
  inChat: boolean;
  isLastSegment: boolean;
  tailWaiting: boolean;
  pendingInteractive: boolean;
  /** The turn is running and nothing else (crew, waking, retrying, an error) owns the live line. */
  captainLive: boolean;
  segmentHasReply: boolean;
}): boolean {
  return inChat && isLastSegment && !tailWaiting && !pendingInteractive && captainLive && !segmentHasReply;
}
