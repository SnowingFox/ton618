import * as React from "react";
import { Cloud, Square } from "lucide-react";
import {
  useStopTask,
  type PullRequestInfo,
  type TaskBlock,
  type ThreadStreamState,
} from "@ton618/core";
import {
  ModelName,
  Pressable,
  SubagentStatsInline,
  SubagentStatusIndicator,
  TextShimmer,
  cn,
  formatDuration,
  getSubagentStatusText,
  toast,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { getHarnessLabel } from "../common/format";
import { PullRequestBadge } from "../git/pr-badge";
import {
  extractPullRequestRefsFromTask,
  resolvePullRequestRefs,
} from "../git/pr-refs";
import { SubagentChildRow, subagentActivityText, useLiveClock } from "./subagent-group";
import {
  describePaneTab,
  entryToTaskBlock,
  getSubagentChildren,
} from "./subagent-view-model";
import { useThreadReadOnly } from "./thread-read-only";
import {
  computeSubagentStats,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskModel,
  getTaskResultText,
  isTaskActive,
  parseTimeMs,
  type ThreadTaskEntry,
} from "./transcript-model";

export const SECONDARY_BUTTON_CLASS =
  "inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border border-border-2 bg-button px-2 text-[11.5px] font-medium text-foreground shadow-plate outline-none transition-colors hover:bg-button-hover focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-45";

export function formatDayTimestamp(iso: string | undefined): string {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  const date = new Date(ms);
  const now = new Date();
  const timeStr = date.toLocaleTimeString([], {
    hour: "numeric",
    minute: "2-digit",
  });
  const sameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate();
  if (sameDay) return `Today, ${timeStr}`;
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (
    date.getFullYear() === yesterday.getFullYear() &&
    date.getMonth() === yesterday.getMonth() &&
    date.getDate() === yesterday.getDate()
  ) {
    return `Yesterday, ${timeStr}`;
  }
  const dateStr = date.toLocaleDateString([], {
    month: "short",
    day: "numeric",
  });
  return `${dateStr}, ${timeStr}`;
}

export function formatShortTime(iso: string | undefined): string {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  return new Date(ms).toLocaleTimeString([], {
    hour: "numeric",
    minute: "2-digit",
  });
}

export function resolveTaskStatus(
  entry: ThreadTaskEntry,
  stream: ThreadStreamState | undefined,
): SubagentTaskStatus {
  const turn = stream?.turnsById[entry.turnId];
  const turnSettledAbnormally =
    Boolean(turn) &&
    stream?.activeTurnId !== turn?.id &&
    (turn?.status === "cancelled" || turn?.status === "failed");
  if (turnSettledAbnormally && isTaskActive(entry.task)) {
    return "stopped";
  }
  return entry.task.status;
}

export function useStopSubagent(threadId: string) {
  const stopTask = useStopTask();
  const stop = React.useCallback(
    (taskId: string) =>
      stopTask.mutate(
        { threadId, taskId },
        {
          onSuccess: () => toast.success("Stopping subagent"),
          onError: (err) => toast.error(err.message),
        },
      ),
    [stopTask, threadId],
  );
  return { stop, pending: stopTask.isPending };
}

/** Build a parentBlockId → TaskBlock[] adjacency map for recursive child trees. */
export function buildChildrenByParentMap(
  entries: readonly ThreadTaskEntry[],
): Record<string, TaskBlock[]> {
  const map: Record<string, TaskBlock[]> = {};
  for (const item of entries) {
    if (!item.parentBlockId) continue;
    (map[item.parentBlockId] ??= []).push(entryToTaskBlock(item));
  }
  return map;
}

/** Flatten subagent entries in hierarchical tree order (parent followed by descendants). */
export function flattenSubagentTree(
  entries: readonly ThreadTaskEntry[],
): Array<{ entry: ThreadTaskEntry; depth: number; numberPath: string }> {
  const byParent = new Map<string, ThreadTaskEntry[]>();
  const roots: ThreadTaskEntry[] = [];
  const blockIds = new Set(entries.map((e) => e.blockId));
  for (const item of entries) {
    if (item.parentBlockId && blockIds.has(item.parentBlockId)) {
      const list = byParent.get(item.parentBlockId) ?? [];
      list.push(item);
      byParent.set(item.parentBlockId, list);
    } else {
      roots.push(item);
    }
  }
  const out: Array<{ entry: ThreadTaskEntry; depth: number; numberPath: string }> = [];
  const visited = new Set<string>();
  const visit = (item: ThreadTaskEntry, depth: number, numberPath: string) => {
    if (visited.has(item.blockId)) return;
    visited.add(item.blockId);
    out.push({ entry: item, depth, numberPath });
    const kids = byParent.get(item.blockId) ?? [];
    kids.forEach((child, idx) => visit(child, depth + 1, `${numberPath}.${idx + 1}`));
  };
  roots.forEach((root, idx) => visit(root, 0, String(idx + 1)));
  return out;
}

/** Overview tab listing every top-level subagent; children & grandchildren nest recursively under their parent. */
export function SubagentOverview({
  threadId,
  harness,
  entries,
  stream,
  repoPRs,
  isCloud = false,
  onOpenTask,
}: {
  threadId: string;
  harness?: string;
  entries: readonly ThreadTaskEntry[];
  stream: ThreadStreamState | undefined;
  repoPRs?: readonly PullRequestInfo[];
  isCloud?: boolean;
  onOpenTask: (taskId: string) => void;
}): React.JSX.Element {
  const { stop, pending } = useStopSubagent(threadId);
  const readOnly = useThreadReadOnly();
  const topLevel = React.useMemo(
    () => entries.filter((entry) => !entry.parentBlockId),
    [entries],
  );
  const childrenByParent = React.useMemo(
    () => buildChildrenByParentMap(entries),
    [entries],
  );
  const anyRunning = entries.some((entry) => isTaskActive(entry.task));
  const nowMs = useLiveClock(anyRunning);

  if (entries.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center px-6 py-12 text-center">
        <p className="text-[13px] font-medium text-foreground">No subagents yet</p>
        <p className="mt-1 text-[12px] text-muted-foreground-2">
          Subagents launched during this thread will appear here.
        </p>
      </div>
    );
  }

  return (
    <div data-slot="subagent-overview" className="flex flex-col gap-1.5 px-3 py-3">
      <div className="flex items-center justify-between px-1 pb-0.5">
        <span className="text-[11.5px] font-medium text-muted-foreground-2 tabular-nums">
          Subagents ({entries.length})
        </span>
      </div>
      {topLevel.map((entry, idx) => {
        const status = resolveTaskStatus(entry, stream);
        const running = status === "running" || status === "waiting";
        const name = getSubagentDisplayName(entry.task, idx);
        const children = getSubagentChildren(entries, entry);
        const stats = computeSubagentStats(entry.task, children.length);
        const startedMs = parseTimeMs(entry.task.startedAt);
        const duration = running
          ? startedMs !== undefined
            ? Math.max(0, nowMs - startedMs)
            : undefined
          : getTaskDurationMs(entry.task);
        const isSynthesized = entry.blockId.startsWith("synth-");
        const activity = subagentActivityText(entry.task, status, nowMs);
        const subtitle = running
          ? activity.text
          : entry.task.error?.trim().split("\n")[0] ||
            getTaskResultText(entry.task)?.trim().split("\n")[0] ||
            getSubagentStatusText(status);

        return (
          <div
            key={entry.blockId}
            data-slot="subagent-overview-card"
            className="group/ov flex flex-col rounded-[10px] border-[0.5px] border-border-1/85 bg-secondary/[0.18] px-3 py-2.5 transition-colors hover:border-border-2 hover:bg-secondary/40"
          >
            <div className="flex items-start gap-2.5">
              <div
                role="button"
                tabIndex={0}
                onClick={() => onOpenTask(entry.task.taskId)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    onOpenTask(entry.task.taskId);
                  }
                }}
                title={describePaneTab(name, entry.task)}
                className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5 text-left outline-none"
              >
                <span className="mt-[3px] flex size-4 shrink-0 items-center justify-center">
                  <SubagentStatusIndicator status={status} />
                </span>
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="flex min-w-0 items-baseline justify-between gap-2">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate text-[13px] font-medium text-foreground">
                        {name}
                      </span>
                      {isCloud && (
                        <span
                          data-slot="subagent-cloud-icon"
                          title="Running on cloud"
                          aria-label="Running on cloud"
                          className="inline-flex shrink-0 items-center text-muted-foreground-3"
                        >
                          <Cloud aria-hidden="true" className="size-3" />
                        </span>
                      )}
                    </span>
                    <span className="flex shrink-0 items-center gap-1.5 text-[11.5px] text-muted-foreground-3 tabular-nums">
                      <SubagentStatsInline
                        stats={stats}
                        trailingSeparator={duration !== undefined}
                      />
                      {duration !== undefined && <span>{formatDuration(duration)}</span>}
                    </span>
                  </span>
                  {(() => {
                    const owningTurn = stream?.turnsById[entry.turnId];
                    const h = entry.task.harness || owningTurn?.harness || harness;
                    const m = getTaskModel(entry.toolCall, entry.task, owningTurn?.modelKey);
                    const parts = [
                      entry.task.subagentType ?? entry.task.role,
                      h ? getHarnessLabel(h) : undefined,
                    ].filter(Boolean);
                    const prs = resolvePullRequestRefs(
                      extractPullRequestRefsFromTask(entry.task, entry.toolCall),
                      repoPRs,
                    );
                    if (parts.length === 0 && !m && prs.length === 0) return null;
                    return (
                      <span className="flex min-w-0 flex-wrap items-center gap-1.5 text-[11.5px] text-muted-foreground-3">
                        {parts.length > 0 && (
                          <span className="truncate">{parts.join(" · ")}</span>
                        )}
                        {m && (
                          <>
                            {parts.length > 0 && <span aria-hidden="true">·</span>}
                            <ModelName name={m} size={11} />
                          </>
                        )}
                        {prs.length > 0 && (
                          <>
                            {(parts.length > 0 || m) && <span aria-hidden="true">·</span>}
                            {prs.slice(0, 2).map((pr) => (
                              <PullRequestBadge key={pr.url} pr={pr} />
                            ))}
                          </>
                        )}
                      </span>
                    );
                  })()}
                  {subtitle && (
                    <span
                      className={cn(
                        "truncate text-[12px]",
                        status === "error" ? "text-destructive" : "text-muted-foreground-2",
                      )}
                    >
                      {running ? <TextShimmer tone="tertiary">{subtitle}</TextShimmer> : subtitle}
                    </span>
                  )}
                </span>
              </div>
              {running && !isSynthesized && !readOnly && (
                <Pressable
                  type="button"
                  aria-label={`Stop ${name}`}
                  title="Stop subagent"
                  disabled={pending}
                  onClick={(e) => {
                    e.stopPropagation();
                    stop(entry.task.taskId);
                  }}
                  className="mt-0.5 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground disabled:opacity-45"
                >
                  <Square className="size-2.5 fill-current" />
                </Pressable>
              )}
            </div>
            {children.length > 0 && (
              <div className="mt-2 -mb-1 flex flex-col border-t-[0.5px] border-border-1 pt-1 pl-5">
                {children.map((child, childIndex) => (
                  <SubagentChildRow
                    key={child.blockId}
                    block={entryToTaskBlock(child)}
                    index={childIndex}
                    status={resolveTaskStatus(child, stream)}
                    nowMs={nowMs}
                    onOpen={onOpenTask}
                    childrenByParent={childrenByParent}
                    depth={0}
                    numberPath={`${idx + 1}.${childIndex + 1}`}
                    repoPRs={repoPRs}
                    isCloud={isCloud}
                  />
                ))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
