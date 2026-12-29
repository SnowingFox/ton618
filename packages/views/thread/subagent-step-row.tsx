import * as React from "react";
import { useShellStore, type BackgroundTask, type ChatBlock } from "@ton618/core";
import { CollapsibleStep, Pressable } from "@ton618/ui";
import { getSubagentDisplayName, getTaskFamily, isTaskActive } from "./transcript-model";

/** The subagent that a step is, or undefined for any other step. */
export function subagentOfStep(block: ChatBlock): BackgroundTask | undefined {
  return block.kind === "task" && getTaskFamily(block.task) === "subagent" ? block.task : undefined;
}

/** A subagent in the trace of a chat turn. The chat has no card for it (TON-620), so the row opens what it did. */
export function SubagentStepRow({ threadId, task }: { threadId: string; task: BackgroundTask }): React.JSX.Element {
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const running = isTaskActive(task);
  const failed = task.status === "error";
  return (
    <Pressable
      type="button"
      data-slot="subagent-step-row"
      onClick={() => openRightPanel({ kind: "subagent", threadId, taskId: task.taskId })}
      className="block w-full cursor-pointer rounded-sm text-left outline-none focus-visible:[&_[data-slot=collapsible-step-action]]:text-foreground"
    >
      <CollapsibleStep
        action={running ? "Running subagent" : "Ran subagent"}
        details={getSubagentDisplayName(task)}
        loading={running}
        tone="tertiary"
        collapsible={false}
        trailing={
          failed || task.status === "stopped" ? (
            <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground-2">
              {failed && <span className="size-1.5 rounded-full bg-destructive/80" />}
              <span>{failed ? "error" : "stopped"}</span>
            </span>
          ) : undefined
        }
      />
    </Pressable>
  );
}
