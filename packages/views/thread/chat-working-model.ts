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
