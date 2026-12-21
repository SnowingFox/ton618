import type {
  BackgroundTask,
  FleetThreadStatus,
  Thread,
  ThreadDetail,
  ToolCallBlock,
} from "@ton618/core";
import { formatModelDisplayName } from "../thread/thread-metrics";
import {
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskFamily,
  getTaskModel,
  isPhantomSubagentTask,
  isTaskActive,
  partitionTurnBlocks,
} from "../thread/transcript-model";
import { inferModelBrand, shortId } from "./entity-chip-styles";

/** Issue links and integration summaries may only carry a thread identity. */
export type ThreadReference =
  | FleetThreadStatus
  | (Pick<Thread, "id"> &
      Partial<
        Pick<
          Thread,
          "title" | "code" | "status" | "isCaptain" | "captainKind" | "modelKey" | "harness"
        >
      >);

export function getThreadId(thread: ThreadReference): string {
  return "threadId" in thread ? thread.threadId : thread.id;
}

export function getThreadIsCaptain(thread: ThreadReference): boolean {
  return "isCaptain" in thread ? Boolean(thread.isCaptain) : false;
}

export function getThreadCaptainKind(thread: ThreadReference): string | undefined {
  return "captainKind" in thread ? thread.captainKind : undefined;
}

export function getThreadCode(
  thread: ThreadReference,
  codeLabel?: string,
): string {
  if (codeLabel?.trim()) return codeLabel.trim();
  if (thread.code?.trim()) return thread.code.trim();
  return shortId(getThreadId(thread));
}

export interface SubagentSummaryRow {
  id: string;
  /** 1-based discovery ordinal preserved across active-first sorting. */
  index: number;
  title: string;
  model?: string;
  modelBrand: string;
  durationMs?: number;
  status: BackgroundTask["status"];
}

/** Sort active subagents first while keeping spawn order within each bucket. */
export function sortSubagentSummaries(
  rows: readonly SubagentSummaryRow[],
): SubagentSummaryRow[] {
  return [...rows].sort((a, b) => {
    const aActive = isTaskActive({ status: a.status } as BackgroundTask) ? 0 : 1;
    const bActive = isTaskActive({ status: b.status } as BackgroundTask) ? 0 : 1;
    if (aActive !== bActive) return aActive - bActive;
    return a.index - b.index;
  });
}

export function extractSubagentSummaries(
  detail: ThreadDetail | undefined,
): SubagentSummaryRow[] {
  if (!detail) return [];
  const settle = {
    turnActive: Boolean(detail.liveActive),
    turnStatus: detail.liveActive ? "running" : "completed",
  };
  const partition = partitionTurnBlocks(detail.blocks ?? [], settle);
  const seenTaskKeys = new Set<string>();
  const visitedBlockIds = new Set<string>();
  const rows: SubagentSummaryRow[] = [];
  const fallbackModel = detail.thread?.modelKey;
  const fallbackHarness = detail.thread?.harness;

  const pushTask = (task: BackgroundTask, toolCall?: ToolCallBlock) => {
    const key = task.taskId || `${task.title}:${task.startedAt}`;
    if (seenTaskKeys.has(key)) return;
    seenTaskKeys.add(key);
    const rawModel =
      task.model?.trim() || getTaskModel(toolCall, task, fallbackModel);
    const modelLabel = rawModel?.trim()
      ? formatModelDisplayName(rawModel)
      : undefined;
    rows.push({
      id: key,
      index: rows.length + 1,
      title: getSubagentDisplayName(task),
      model: modelLabel,
      modelBrand: inferModelBrand(rawModel, fallbackHarness),
      durationMs: getTaskDurationMs(task),
      status: task.status,
    });
  };

  const walkBlock = (blockId: string) => {
    const children = partition.subagentChildren[blockId];
    if (!children) return;
    for (const child of children) {
      if (visitedBlockIds.has(child.id)) continue;
      visitedBlockIds.add(child.id);
      const childCallId = child.task.callId ?? child.task.taskId;
      const childToolCall =
        partition.subagentToolCalls[childCallId] ??
        partition.subagentToolCalls[child.task.taskId];
      pushTask(child.task, childToolCall);
      walkBlock(child.id);
    }
  };

  for (const block of partition.subagentTasks) {
    if (visitedBlockIds.has(block.id)) continue;
    visitedBlockIds.add(block.id);
    const callId = block.task.callId ?? block.task.taskId;
    const toolCall =
      partition.subagentToolCalls[callId] ??
      partition.subagentToolCalls[block.task.taskId];
    pushTask(block.task, toolCall);
    walkBlock(block.id);
  }

  // The server only sends the top-level `tasks` list on request; the task blocks carry
  // the same tasks.
  const listedTasks =
    detail.tasks ??
    (detail.blocks ?? []).flatMap((block) =>
      block.kind === "task" ? [block.task] : [],
    );
  for (const task of listedTasks) {
    if (getTaskFamily(task) !== "subagent") continue;
    if (isPhantomSubagentTask(task)) continue;
    pushTask(task);
  }

  return sortSubagentSummaries(rows);
}
