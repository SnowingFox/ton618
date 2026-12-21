import type { ChatBlock } from "@ton618/core";
import {
  buildStepGroupSummary,
  computeExplorationCounts,
  type WorkGroupAggregateSummary,
} from "@ton618/ui";
import { toTranscriptStep } from "./transcript-steps";

/** The collapsed "Ran 3 commands, explored 2 files" line of a settled work chunk. */
export function buildAggregateSummary(
  blocks: readonly ChatBlock[],
  isActive: boolean = false,
): WorkGroupAggregateSummary | undefined {
  if (blocks.length === 0) return undefined;
  const settledBlocks = blocks.filter(
    (b) =>
      !(
        b.kind === "tool_call" &&
        (b.status === "running" || (b.status as string) === "pending")
      ),
  );
  if (settledBlocks.length === 0) return undefined;
  const steps = settledBlocks.map(toTranscriptStep);
  const counts = computeExplorationCounts(steps);
  const tools =
    counts.directories +
    counts.files +
    counts.searches +
    counts.web +
    counts.mcpTools +
    counts.commands +
    counts.edits;
  if (tools === 0) return undefined;
  // While active, omit `steps` so a single completed shell command renders as
  // "Ran 1 command" (rolling cleanly into "2 commands") instead of echoing a
  // long shell snippet above the live line.
  const summary = buildStepGroupSummary(
    counts,
    false,
    isActive ? undefined : steps,
  );
  if (summary.detailParts.length === 0) return undefined;
  return { action: summary.action, detailParts: summary.detailParts };
}
