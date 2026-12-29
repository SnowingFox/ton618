import * as React from "react";
import { useShellStore, type ChatBlock } from "@ton618/core";
import { CollapsibleStep, Pressable } from "@ton618/ui";
import { getSubagentDisplayName, getTaskFamily, isSubagentToolCall, isTaskActive, synthesizeSubagentTask } from "./transcript-model";

/** The subagent that a step started, or undefined for any other step. */
export function subagentOfStep(block: ChatBlock) {
  if (block.kind === "tool_call") return isSubagentToolCall(block) ? synthesizeSubagentTask(block).task : undefined;
  return block.kind === "task" && getTaskFamily(block.task) === "subagent" ? block.task : undefined;
}

/** A subagent in the trace of a chat turn. The chat has no card for it (TON-620), so the row opens what it did. */
export function SubagentStepRow({ threadId, task }: {
  threadId: string;
  task: NonNullable<ReturnType<typeof subagentOfStep>>;
}): React.JSX.Element {
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const running = isTaskActive(task);
  return (
    <Pressable
      type="button"
      data-slot="subagent-step-row"
      onClick={() => openRightPanel({ kind: "subagent", threadId, taskId: task.taskId })}
      className="block w-full cursor-pointer rounded-sm text-left outline-none focus-visible:[&_[data-slot=collapsible-step-action]]:text-foreground"
    >
      <CollapsibleStep action={running ? "Running subagent" : "Ran subagent"} details={getSubagentDisplayName(task)} loading={running} tone="tertiary" collapsible={false} />
    </Pressable>
  );
}
