import * as React from "react";
import { ChevronRight } from "lucide-react";
import { useShellStore, type BackgroundTask, type TaskBlock } from "@ton618/core";
import {
  MarkerDivider,
  SubagentStatusIndicator,
  SubagentTaskCard,
  cn,
  type SubagentTaskStatus,
} from "@ton618/ui";
import {
  getSubagentDisplayName,
  getTaskDurationMs,
  isTaskActive,
  parseTimeMs,
} from "./transcript-model";

export interface SubagentGroupProps {
  threadId: string;
  tasks: readonly TaskBlock[];
  /** The owning turn is still running (drives the "Waiting for" divider). */
  isActiveTurn: boolean;
  /** The owning turn was cancelled/failed: stale "running" tasks show as stopped. */
  turnSettledAbnormally?: boolean;
}

function effectiveStatus(
  task: BackgroundTask,
  turnSettledAbnormally: boolean,
): SubagentTaskStatus {
  if (turnSettledAbnormally && isTaskActive(task)) return "stopped";
  return task.status;
}

function subagentActivityText(
  task: BackgroundTask,
  status: SubagentTaskStatus,
): string | undefined {
  if (status === "running" || status === "waiting") {
    const live = task.liveActivity?.trim();
    return live && live !== "Thinking" ? live : undefined;
  }
  if (status === "error") return task.error?.split("\n")[0]?.slice(0, 120) || undefined;
  return undefined;
}

/**
 * `SubagentTaskCard` rows grouped under a "Created ⠿ Subagent 1, ⠿ Subagent 2"
 * summary line, plus a live "Waiting for N subagents" divider while active.
 */
export function SubagentGroup({
  threadId,
  tasks,
  isActiveTurn,
  turnSettledAbnormally = false,
}: SubagentGroupProps): React.JSX.Element | null {
  const rightPanel = useShellStore((s) => s.rightPanel);
  const openRightPanel = useShellStore((s) => s.openRightPanel);

  const entries = React.useMemo(
    () =>
      tasks.map((block, index) => ({
        block,
        name: getSubagentDisplayName(block.task, index),
        status: effectiveStatus(block.task, turnSettledAbnormally),
      })),
    [tasks, turnSettledAbnormally],
  );
  const runningCount = entries.filter(
    (e) => e.status === "running" || e.status === "waiting",
  ).length;

  const [open, setOpen] = React.useState<boolean>(true);

  if (entries.length === 0) return null;

  const selectedTaskId =
    rightPanel?.kind === "subagent" && rightPanel.threadId === threadId
      ? rightPanel.taskId
      : null;

  const openTask = (taskId: string) =>
    openRightPanel({ kind: "subagent", threadId, taskId });

  return (
    <div data-slot="subagent-group" className="flex flex-col">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((prev) => !prev)}
        data-slot="subagent-group-header"
        className="group/step flex min-h-6 w-fit max-w-full cursor-pointer items-center gap-1.5 py-0.5 text-left text-[13px] leading-[18px] outline-none select-none"
      >
        <span className="shrink-0 font-medium text-muted-foreground-1">
          Created
        </span>
        <span className="flex min-w-0 items-center gap-0 truncate text-muted-foreground-2">
          {entries.map((entry, index) => (
            <React.Fragment key={entry.block.id}>
              {index > 0 && <span className="whitespace-pre">, </span>}
              <span className="inline-flex min-w-0 items-center gap-1">
                <span className="inline-flex size-3 shrink-0 items-center justify-center">
                  <SubagentStatusIndicator status={entry.status} size={10} />
                </span>
                <span className="truncate">{entry.name}</span>
              </span>
            </React.Fragment>
          ))}
        </span>
        <ChevronRight
          aria-hidden="true"
          className="glass-collapsible-chevron size-3.5 shrink-0 text-muted-foreground-2"
        />
      </button>

      <div
        className={cn(
          "grid transition-[grid-template-rows,opacity] duration-200 ease-out",
          open ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0",
        )}
      >
        <div className="min-h-0 overflow-hidden">
          <div className="flex flex-col gap-2 pt-2 pb-1">
            {entries.map((entry) => {
              const task = entry.block.task;
              return (
                <SubagentTaskCard
                  key={entry.block.id}
                  title={entry.name}
                  role={task.role}
                  model={task.model}
                  status={entry.status}
                  liveActivity={subagentActivityText(task, entry.status)}
                  startedAtMs={parseTimeMs(task.startedAt)}
                  durationMs={getTaskDurationMs(task)}
                  selected={selectedTaskId === task.taskId}
                  onClick={() => openTask(task.taskId)}
                />
              );
            })}
          </div>
        </div>
      </div>

      {isActiveTurn && runningCount > 0 && (
        <MarkerDivider
          live
          className="mt-1.5"
          label={`Waiting for ${runningCount} ${runningCount === 1 ? "subagent" : "subagents"}`}
        />
      )}
    </div>
  );
}
