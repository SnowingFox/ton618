import * as React from "react";
import { Square, SquareTerminal } from "lucide-react";
import { useShellStore, useStopTask, type TaskBlock } from "@ton618/core";
import {
  ActivitySpinner,
  DurationRoll,
  SubagentTaskCard,
  TextShimmer,
  formatShortShellCommand,
  toast,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { SubagentChildRow, subagentActivityText, useLiveClock } from "./subagent-group";
import {
  computeSubagentStats,
  formatWaitingLabel,
  getShellOutputTail,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskFamily,
  parseTimeMs,
  type RunningTail,
  type ThreadTaskEntry,
} from "./transcript-model";

export interface RunningTailBlockProps {
  threadId: string;
  tail: RunningTail;
  /** Every task in the thread (children of the tail's subagents are found here). */
  allTasks: readonly ThreadTaskEntry[];
  /** The main agent is producing output right now ("Working…" instead of "Waiting…"). */
  mainAgentStreaming: boolean;
}

function ShellTailRow({
  threadId,
  entry,
  nowMs,
}: {
  threadId: string;
  entry: ThreadTaskEntry;
  nowMs: number;
}): React.JSX.Element {
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const stopTask = useStopTask();
  const task = entry.task;
  const command =
    task.title && task.title !== task.command
      ? task.title
      : (formatShortShellCommand(task.command || task.title, 64) ?? task.title);
  const tail = getShellOutputTail(task, 1);
  const startedMs = parseTimeMs(task.startedAt);
  return (
    <div
      data-slot="running-tail-shell"
      className="group/shell flex h-8 min-w-0 items-center gap-2 rounded-lg border-[0.5px] border-[var(--card-hairline)] bg-card px-2.5 text-[12px] shadow-[var(--sh-card)]"
    >
      <button
        type="button"
        onClick={() => openRightPanel({ kind: "tasks", threadId, tab: "shell" })}
        className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left outline-none"
      >
        <SquareTerminal className="size-3.5 shrink-0 text-muted-foreground-2" />
        <span className="max-w-[45%] shrink-0 truncate font-mono text-[11.5px] text-foreground">
          {command}
        </span>
        {tail && (
          <span className="min-w-0 truncate font-mono text-[11px] text-muted-foreground-2">
            {tail}
          </span>
        )}
      </button>
      {startedMs !== undefined && (
        <span className="shrink-0 text-[11.5px] text-muted-foreground-2 tabular-nums">
          <DurationRoll ms={Math.max(0, nowMs - startedMs)} align="end" />
        </span>
      )}
      <button
        type="button"
        aria-label="Stop"
        title="Stop"
        disabled={stopTask.isPending}
        onClick={() =>
          stopTask.mutate(
            { threadId, taskId: task.taskId },
            { onError: (err) => toast.error(err.message) },
          )
        }
        className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-0 outline-none transition-[opacity,background-color] group-hover/shell:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 disabled:opacity-50"
      >
        <Square className="size-2.5 fill-current" />
      </button>
    </div>
  );
}

/**
 * Live status of background work, always at the bottom of the newest turn:
 * "Waiting for 2 subagents · 14m 46s" while the main agent is idle (while it
 * works, the turn's own "Working for …" header above carries the live state
 * and this block only labels its rows), followed by the running subagent
 * cards and shell rows, wherever they were launched.
 */
export function RunningTailBlock({
  threadId,
  tail,
  allTasks,
  mainAgentStreaming,
}: RunningTailBlockProps): React.JSX.Element {
  const rightPanel = useShellStore((s) => s.rightPanel);
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const nowMs = useLiveClock(true);
  const selectedTaskId =
    rightPanel?.kind === "subagent" && rightPanel.threadId === threadId
      ? rightPanel.taskId
      : null;
  const openTask = (taskId: string) =>
    openRightPanel({ kind: "subagent", threadId, taskId });

  const childrenOf = React.useCallback(
    (blockId: string) =>
      allTasks.filter(
        (e) => e.parentBlockId === blockId && getTaskFamily(e.task) === "subagent",
      ),
    [allTasks],
  );

  const waitingLabel = formatWaitingLabel(tail.subagents, tail.shells);
  const elapsedMs = tail.sinceMs !== undefined ? Math.max(0, nowMs - tail.sinceMs) : undefined;

  return (
    <div data-slot="running-tail" className="flex flex-col gap-1.5">
      {mainAgentStreaming ? (
        // The turn's own "Working for …" header sits just above; label the rows quietly
        <div
          data-slot="running-tail-header"
          data-state="working"
          className="flex min-h-6 items-center gap-1.5 text-[12px] leading-[18px] text-muted-foreground-2"
        >
          <span>Running in background</span>
          <span aria-hidden="true">·</span>
          <span className="tabular-nums">{waitingLabel.replace(/^Waiting for /, "")}</span>
        </div>
      ) : (
        <div
          data-slot="running-tail-header"
          data-state="waiting"
          className="flex min-h-6 items-center gap-1.5 text-[12.5px] leading-[18px]"
        >
          <ActivitySpinner size={12} label={waitingLabel} className="text-muted-foreground-1" />
          <TextShimmer tone="primary" className="font-medium">
            {waitingLabel}
          </TextShimmer>
          {elapsedMs !== undefined && (
            <span className="inline-flex items-baseline gap-1 text-muted-foreground-2 tabular-nums">
              <span aria-hidden="true">·</span>
              <DurationRoll ms={elapsedMs} />
            </span>
          )}
        </div>
      )}

      {tail.entries.map((entry, index) => {
        const task = entry.task;
        if (getTaskFamily(task) !== "subagent") {
          return (
            <ShellTailRow key={entry.blockId} threadId={threadId} entry={entry} nowMs={nowMs} />
          );
        }
        const status = task.status as SubagentTaskStatus;
        const children = childrenOf(entry.blockId);
        const activity = subagentActivityText(task, status, nowMs);
        return (
          <SubagentTaskCard
            key={entry.blockId}
            title={getSubagentDisplayName(task, index)}
            role={task.subagentType ?? task.role}
            model={task.model}
            status={status}
            liveActivity={activity.text}
            idleLabel={activity.idleLabel}
            startedAtMs={parseTimeMs(task.startedAt)}
            durationMs={getTaskDurationMs(task)}
            stats={computeSubagentStats(task, children.length)}
            selected={selectedTaskId === task.taskId}
            onClick={() => openTask(task.taskId)}
            className="glass-rise-in"
          >
            {children.length > 0
              ? children.map((child, childIndex) => (
                  <SubagentChildRow
                    key={child.blockId}
                    block={
                      {
                        kind: "task",
                        id: child.blockId,
                        turnId: child.turnId,
                        seq: child.seq,
                        task: child.task,
                      } satisfies TaskBlock
                    }
                    index={childIndex}
                    status={child.task.status as SubagentTaskStatus}
                    nowMs={nowMs}
                    selected={selectedTaskId === child.task.taskId}
                    onOpen={openTask}
                  />
                ))
              : undefined}
          </SubagentTaskCard>
        );
      })}
    </div>
  );
}
