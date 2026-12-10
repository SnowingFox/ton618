import * as React from "react";
import { ChevronRight, CornerDownRight } from "lucide-react";
import { useShellStore, type BackgroundTask, type TaskBlock } from "@ton618/core";
import {
  SubagentStatsInline,
  SubagentStatusIndicator,
  SubagentTaskCard,
  TextShimmer,
  cn,
  formatCompactTokens,
  formatDuration,
  type SubagentTaskStats,
  type SubagentTaskStatus,
} from "@ton618/ui";
import {
  computeSubagentStats,
  deriveSubagentLiveLine,
  getSubagentDisplayName,
  getTaskDurationMs,
  isTaskActive,
  parseTimeMs,
} from "./transcript-model";

export interface SubagentGroupProps {
  threadId: string;
  tasks: readonly TaskBlock[];
  /** Subagents launched by one of `tasks`, keyed by the parent's block id. */
  childrenByParent?: Readonly<Record<string, readonly TaskBlock[]>>;
  /** The owning turn was cancelled/failed: stale "running" tasks show as stopped. */
  turnSettledAbnormally?: boolean;
  /**
   * Block ids of tasks that are still running and render live at the bottom of
   * the newest turn; here they only keep their name in the header.
   */
  continuedBelow?: ReadonlySet<string>;
}

function effectiveStatus(
  task: BackgroundTask,
  turnSettledAbnormally: boolean,
): SubagentTaskStatus {
  if (turnSettledAbnormally && isTaskActive(task)) return "stopped";
  return task.status;
}

/** Re-render once a second while any of the tasks is running (live line + idle label). */
export function useLiveClock(active: boolean): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
  return now;
}

export function subagentActivityText(
  task: BackgroundTask,
  status: SubagentTaskStatus,
  nowMs: number,
  lastEventMs?: number,
): { text?: string; idleLabel?: string } {
  if (status === "running" || status === "waiting") {
    const line = deriveSubagentLiveLine(task, nowMs, lastEventMs);
    return {
      text: line.text,
      idleLabel:
        line.idleMs !== undefined ? `updated ${formatDuration(line.idleMs)} ago` : undefined,
    };
  }
  if (status === "error") {
    return { text: task.error?.split("\n")[0]?.slice(0, 120) || undefined };
  }
  return {};
}

function statsTitle(name: string, stats: SubagentTaskStats, durationMs?: number): string {
  const parts: string[] = [];
  if (stats.files) {
    parts.push(
      `${stats.files} ${stats.files === 1 ? "file" : "files"} +${stats.additions ?? 0} −${stats.deletions ?? 0}`,
    );
  }
  if (stats.tokens) parts.push(`${formatCompactTokens(stats.tokens)} tokens`);
  if (durationMs !== undefined) parts.push(formatDuration(durationMs));
  return parts.length > 0 ? `${name}: ${parts.join(" · ")}` : name;
}

/** Indented one-line row for a subagent launched by another subagent. */
export function SubagentChildRow({
  block,
  index,
  status,
  nowMs,
  selected,
  onOpen,
}: {
  block: TaskBlock;
  index: number;
  status: SubagentTaskStatus;
  nowMs: number;
  selected?: boolean;
  onOpen: (taskId: string) => void;
}): React.JSX.Element {
  const task = block.task;
  const running = status === "running" || status === "waiting";
  const name = getSubagentDisplayName(task, index);
  const stats = computeSubagentStats(task);
  const { text } = subagentActivityText(task, status, nowMs, parseTimeMs(block.updatedAt));
  const startedMs = parseTimeMs(task.startedAt);
  const durationMs = running
    ? startedMs !== undefined
      ? Math.max(0, nowMs - startedMs)
      : undefined
    : getTaskDurationMs(task);

  return (
    <button
      type="button"
      data-slot="subagent-child-row"
      data-status={status}
      onClick={() => onOpen(task.taskId)}
      title={statsTitle(name, stats, durationMs)}
      className={cn(
        "group/child flex h-7 w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md pr-2.5 pl-1 text-left text-[12px] outline-none transition-colors hover:bg-secondary/55 focus-visible:bg-secondary/55",
        selected && "bg-secondary/70",
      )}
    >
      <CornerDownRight aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-3" />
      <span className="flex size-3.5 shrink-0 items-center justify-center">
        <SubagentStatusIndicator status={status} size={11} />
      </span>
      <span className="max-w-[45%] shrink-0 truncate font-medium text-foreground">{name}</span>
      <span className="min-w-0 flex-1 truncate text-muted-foreground-2">
        {running && text ? (
          <TextShimmer tone="primary" className="min-w-0 truncate">
            {text}
          </TextShimmer>
        ) : (
          (task.subagentType ?? task.role)
        )}
      </span>
      <SubagentStatsInline
        stats={stats}
        className="hidden text-[11.5px] text-muted-foreground-2 sm:inline-flex"
      />
      {durationMs !== undefined && (
        <span className="shrink-0 text-[11.5px] text-muted-foreground-2 tabular-nums">
          {formatDuration(durationMs)}
        </span>
      )}
    </button>
  );
}

/**
 * `SubagentTaskCard` rows grouped under a compact "Created A, B ⌄" summary line.
 * Children (subagents a subagent launched) nest inside their parent's card.
 * Tasks still running render live at the bottom of the newest turn instead;
 * here they only keep their name in the header ("running below").
 */
export function SubagentGroup({
  threadId,
  tasks,
  childrenByParent,
  turnSettledAbnormally = false,
  continuedBelow,
}: SubagentGroupProps): React.JSX.Element | null {
  const rightPanel = useShellStore((s) => s.rightPanel);
  const openRightPanel = useShellStore((s) => s.openRightPanel);

  const entries = React.useMemo(
    () =>
      tasks.map((block, index) => ({
        block,
        name: getSubagentDisplayName(block.task, index),
        status: effectiveStatus(block.task, turnSettledAbnormally),
        children: childrenByParent?.[block.id] ?? [],
      })),
    [tasks, turnSettledAbnormally, childrenByParent],
  );
  const visibleEntries = entries.filter((e) => !continuedBelow?.has(e.block.id));
  const runningBelow = entries.length - visibleEntries.length;
  const anyRunning = visibleEntries.some(
    (e) =>
      e.status === "running" ||
      e.status === "waiting" ||
      e.children.some((c) => isTaskActive(c.task)),
  );
  const nowMs = useLiveClock(anyRunning);

  const [open, setOpen] = React.useState<boolean>(true);

  if (entries.length === 0) return null;

  const selectedTaskId =
    rightPanel?.kind === "subagent" && rightPanel.threadId === threadId
      ? rightPanel.taskId
      : null;

  const openTask = (taskId: string) =>
    openRightPanel({ kind: "subagent", threadId, taskId });

  const headerTitle = entries
    .map((e) => {
      const stats = computeSubagentStats(e.block.task, e.children.length);
      return statsTitle(e.name, stats, getTaskDurationMs(e.block.task));
    })
    .join("\n");

  return (
    <div data-slot="subagent-group" className="flex flex-col">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((prev) => !prev)}
        data-slot="subagent-group-header"
        title={headerTitle}
        className="group/step flex min-h-6 w-fit max-w-full cursor-pointer items-center gap-1.5 py-0.5 text-left text-[12.5px] leading-[18px] outline-none select-none"
      >
        <span className="shrink-0 font-medium text-muted-foreground-1">Created</span>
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
        {visibleEntries.length > 0 && (
          <ChevronRight
            aria-hidden="true"
            className="glass-collapsible-chevron size-3.5 shrink-0 text-muted-foreground-2"
          />
        )}
        {runningBelow > 0 && (
          <span
            data-slot="subagent-running-below"
            className="shrink-0 text-[12px] text-muted-foreground-3"
          >
            · running below
          </span>
        )}
      </button>

      {visibleEntries.length > 0 && (
      <div
        className={cn(
          "grid transition-[grid-template-rows,opacity] duration-200 ease-out",
          open ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0",
        )}
      >
        <div className="min-h-0 overflow-hidden">
          <div className="flex flex-col gap-1.5 pt-1.5 pb-1">
            {visibleEntries.map((entry) => {
              const task = entry.block.task;
              const stats = computeSubagentStats(task, entry.children.length);
              const activity = subagentActivityText(
                task,
                entry.status,
                nowMs,
                parseTimeMs(entry.block.updatedAt),
              );
              return (
                <SubagentTaskCard
                  key={entry.block.id}
                  title={entry.name}
                  role={task.subagentType ?? task.role}
                  model={task.model}
                  status={entry.status}
                  liveActivity={activity.text}
                  idleLabel={activity.idleLabel}
                  interrupted={Boolean(task.interrupted) && !isTaskActive(task)}
                  startedAtMs={parseTimeMs(task.startedAt)}
                  durationMs={getTaskDurationMs(task)}
                  stats={stats}
                  selected={selectedTaskId === task.taskId}
                  onClick={() => openTask(task.taskId)}
                >
                  {entry.children.length > 0
                    ? entry.children.map((child, childIndex) => (
                        <SubagentChildRow
                          key={child.id}
                          block={child}
                          index={childIndex}
                          status={effectiveStatus(child.task, turnSettledAbnormally)}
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
        </div>
      </div>
      )}
    </div>
  );
}
