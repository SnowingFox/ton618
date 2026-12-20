import * as React from "react";
import { ChevronRight, Cloud, CornerDownRight, RotateCcw } from "lucide-react";
import {
  useResumeTask,
  useShellStore,
  useThreadPRs,
  type BackgroundTask,
  type PullRequestInfo,
  type TaskBlock,
  type ToolCallBlock,
} from "@ton618/core";
import { Pressable,
  SubagentStatsInline,
  SubagentStatusIndicator,
  SubagentTaskCard,
  TextShimmer,
  cn,
  formatCompactTokens,
  toast,
  formatDuration,
  useKeysAtMount,
  type SubagentTaskStats,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { PullRequestBadge } from "../git/pr-badge";
import { useChatRoom } from "../workstreams/chat-presentation";
import {
  extractPullRequestRefsFromTask,
  resolvePullRequestRefs,
} from "../git/pr-refs";
import {
  computeSubagentStats,
  countSubagentDescendants,
  deriveSubagentLiveLine,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskPrompt,
  hasActiveSubagentDescendant,
  isTaskActive,
  parseTimeMs,
} from "./transcript-model";
import { getSubagentPaneActions } from "./subagent-view-model";
import { useThreadReadOnly } from "./thread-read-only";

export interface SubagentGroupProps {
  threadId: string;
  tasks: readonly TaskBlock[];
  /** Paired Agent/Task tool calls keyed by task id (carries prompt/model fallback). */
  toolCallsByTaskId?: Readonly<Record<string, ToolCallBlock>>;
  /** Subagents launched by one of `tasks`, keyed by the parent's block id. */
  childrenByParent?: Readonly<Record<string, readonly TaskBlock[]>>;
  /** The owning turn was cancelled/failed: stale "running" tasks show as stopped. */
  turnSettledAbnormally?: boolean;
  /** The thread (and its subagents) runs on a cloud machine. */
  isCloud?: boolean;
}

function isRemoteIsolationCall(call: ToolCallBlock | undefined): boolean {
  if (!call?.input || typeof call.input !== "object") return false;
  const iso = (call.input as Record<string, unknown>).isolation;
  return typeof iso === "string" && iso.toLowerCase() === "remote";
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
  if (stats.tokens) parts.push(`${formatCompactTokens(stats.tokens)} tokens`);
  if (durationMs !== undefined) parts.push(formatDuration(durationMs));
  return parts.length > 0 ? `${name}: ${parts.join(" · ")}` : name;
}

/**
 * Indented one-line row for a subagent launched by another subagent — renders
 * recursively to support subagent-of-subagent trees (`1.1`, `1.2`, `1.1.1`, …).
 */
export function SubagentChildRow({
  block,
  index,
  status,
  nowMs,
  selected,
  selectedTaskId,
  onOpen,
  childrenByParent,
  turnSettledAbnormally = false,
  depth = 0,
  numberPath,
  repoPRs,
  isCloud = false,
}: {
  block: TaskBlock;
  index: number;
  status: SubagentTaskStatus;
  nowMs: number;
  selected?: boolean;
  selectedTaskId?: string | null;
  onOpen: (taskId: string) => void;
  childrenByParent?: Readonly<Record<string, readonly TaskBlock[]>>;
  turnSettledAbnormally?: boolean;
  depth?: number;
  /** Hierarchical index like `1.1` / `1.2` / `1.1.1`. */
  numberPath?: string;
  repoPRs?: readonly PullRequestInfo[];
  isCloud?: boolean;
}): React.JSX.Element {
  const task = block.task;
  const running = status === "running" || status === "waiting";
  const name = getSubagentDisplayName(task, index);
  const grandchildren = childrenByParent?.[block.id] ?? [];
  const descendantCount = countSubagentDescendants(block.id, childrenByParent);
  const stats = computeSubagentStats(task, descendantCount);
  const { text } = subagentActivityText(task, status, nowMs, parseTimeMs(block.updatedAt));
  const startedMs = parseTimeMs(task.startedAt);
  const durationMs = running
    ? startedMs !== undefined
      ? Math.max(0, nowMs - startedMs)
      : undefined
    : getTaskDurationMs(task);
  const prs = React.useMemo(
    () => resolvePullRequestRefs(extractPullRequestRefsFromTask(task), repoPRs),
    [task, repoPRs],
  );
  const isSelected = selected ?? (selectedTaskId != null && selectedTaskId === task.taskId);

  return (
    <div data-slot="subagent-child-node" data-depth={depth} className="flex flex-col">
      <div
        role="button"
        tabIndex={0}
        data-slot="subagent-child-row"
        data-status={status}
        onClick={() => onOpen(task.taskId)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onOpen(task.taskId);
          }
        }}
        title={statsTitle(name, stats, durationMs)}
        style={depth > 0 ? { paddingLeft: depth * 16 + 4 } : undefined}
        className={cn(
          "group/child flex h-7 w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-md pr-1 pl-1 text-left text-[12.5px] outline-none transition-colors hover:bg-secondary/70 focus-visible:bg-secondary/70",
          isSelected && "bg-secondary/80",
        )}
      >
        <CornerDownRight aria-hidden="true" className="size-3 shrink-0 text-muted-foreground-3" />
        <span className="flex size-3.5 shrink-0 items-center justify-center">
          <SubagentStatusIndicator status={status} size={11} />
        </span>
        {numberPath && (
          <span className="shrink-0 font-mono text-[11px] text-muted-foreground-3 tabular-nums">
            {numberPath}
          </span>
        )}
        <span className="max-w-[45%] shrink-0 truncate font-medium text-foreground">{name}</span>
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
        {prs.length > 0 && (
          <span className="inline-flex shrink-0 items-center gap-1">
            {prs.slice(0, 2).map((pr) => (
              <PullRequestBadge key={pr.url} pr={pr} />
            ))}
          </span>
        )}
        <span className="min-w-0 flex-1 truncate text-muted-foreground-3">
          {running && text ? (
            <TextShimmer tone="tertiary" className="min-w-0 truncate">
              {text}
            </TextShimmer>
          ) : (
            (task.subagentType ?? task.role)
          )}
        </span>
        <SubagentStatsInline
          stats={stats}
          className="hidden text-[12px] text-muted-foreground-3 @[440px]/subagent-card:inline-flex"
        />
        {durationMs !== undefined && (
          <span className="shrink-0 text-[12px] text-muted-foreground-3 tabular-nums">
            {formatDuration(durationMs)}
          </span>
        )}
      </div>
      {grandchildren.length > 0 &&
        grandchildren.map((grandchild, grandIdx) => (
          <SubagentChildRow
            key={grandchild.id}
            block={grandchild}
            index={grandIdx}
            status={effectiveStatus(grandchild.task, turnSettledAbnormally)}
            nowMs={nowMs}
            selectedTaskId={selectedTaskId}
            onOpen={onOpen}
            childrenByParent={childrenByParent}
            turnSettledAbnormally={turnSettledAbnormally}
            depth={depth + 1}
            numberPath={numberPath ? `${numberPath}.${grandIdx + 1}` : undefined}
            repoPRs={repoPRs}
            isCloud={isCloud}
          />
        ))}
    </div>
  );
}

/** Quiet "Retry" / "Resume" text action on a failed or interrupted card. */
export function SubagentResumeAction({
  threadId,
  task,
  status,
}: {
  threadId: string;
  task: BackgroundTask;
  status: SubagentTaskStatus;
}): React.JSX.Element | null {
  const resumeTask = useResumeTask();
  const readOnly = useThreadReadOnly();
  const label = status === "error" ? "Retry" : "Resume";
  if (readOnly) return null;
  return (
    <Pressable
      type="button"
      data-slot="subagent-resume-inline"
      disabled={resumeTask.isPending}
      onClick={() =>
        resumeTask.mutate(
          { threadId, taskId: task.taskId },
          {
            onSuccess: () => toast.success(status === "error" ? "Retrying subagent" : "Resuming subagent"),
            onError: (err) => toast.error(err.message),
          },
        )
      }
      className="inline-flex h-[18px] cursor-pointer items-center gap-1 rounded-sm px-1 text-[12px] text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:text-foreground disabled:cursor-default disabled:opacity-50"
    >
      <RotateCcw className="size-3" />
      <span>{resumeTask.isPending ? `${label}…` : label}</span>
    </Pressable>
  );
}

/**
 * `SubagentTaskCard` rows grouped under a "Created ⠿ Subagent 1, ⠿ Subagent 2"
 * summary line. Subagents stay in the turn that launched them; children
 * (subagents a subagent launched) nest inside their parent's card.
 */
export function SubagentGroup({
  threadId,
  tasks,
  toolCallsByTaskId,
  childrenByParent,
  turnSettledAbnormally = false,
  isCloud = false,
}: SubagentGroupProps): React.JSX.Element | null {
  const chatRoom = useChatRoom();
  const rightPanel = useShellStore((s) => s.rightPanel);
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const prsQuery = useThreadPRs(threadId);
  const repoPRs = prsQuery.data?.pullRequests;

  const entries = React.useMemo(
    () =>
      tasks.map((block, index) => ({
        block,
        index,
        name: getSubagentDisplayName(block.task, index),
        status: effectiveStatus(block.task, turnSettledAbnormally),
        children: childrenByParent?.[block.id] ?? [],
        descendantCount: countSubagentDescendants(block.id, childrenByParent),
      })),
    [tasks, turnSettledAbnormally, childrenByParent],
  );
  const totalCount = entries.reduce((sum, e) => sum + 1 + e.descendantCount, 0);
  const hasNested = totalCount > entries.length;
  const anyRunning = entries.some(
    (e) =>
      e.status === "running" ||
      e.status === "waiting" ||
      hasActiveSubagentDescendant(e.block.id, childrenByParent, turnSettledAbnormally),
  );
  const compact = Boolean(chatRoom && anyRunning);
  const nowMs = useLiveClock(anyRunning);
  const keysAtMount = useKeysAtMount(entries.map((e) => e.block.id));

  const [open, setOpen] = React.useState<boolean>(true);

  if (entries.length === 0) return null;

  const selectedTaskId =
    rightPanel?.kind === "subagent" && rightPanel.threadId === threadId
      ? rightPanel.taskId
      : null;

  const openTask = (taskId: string) =>
    openRightPanel({ kind: "subagent", threadId, taskId });

  if (chatRoom && !anyRunning) return null;

  if (compact) {
    const activeEntries = entries.filter(
      (entry) =>
        entry.status === "running" ||
        entry.status === "waiting" ||
        hasActiveSubagentDescendant(
          entry.block.id,
          childrenByParent,
          turnSettledAbnormally,
        ),
    );
    const label =
      activeEntries.length > 0
        ? `${activeEntries.length} running`
        : `${entries.length} crew`;
    return (
      <div
        data-slot="chat-crew-activity"
        className="flex min-h-7 min-w-0 items-center gap-1.5 px-0.5 py-0.5 text-[13px] leading-5 text-muted-foreground-1"
      >
        <TextShimmer tone="secondary" className="shrink-0 font-medium leading-5">
          {label}
        </TextShimmer>
        <span className="flex min-w-0 items-center gap-1 overflow-hidden">
          {activeEntries.slice(0, 3).map((entry) => (
            <Pressable
              key={entry.block.id}
              type="button"
              onClick={() => openTask(entry.block.task.taskId)}
              aria-label={`Open ${entry.name}`}
              className="inline-flex min-w-0 items-center gap-1 rounded-sm px-1 text-caption leading-4 text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground"
            >
              <SubagentStatusIndicator status={entry.status} size={10} />
              <span className="max-w-32 truncate">{entry.name}</span>
            </Pressable>
          ))}
          {activeEntries.length > 3 && (
            <span className="shrink-0 text-caption text-muted-foreground-3">
              +{activeEntries.length - 3}
            </span>
          )}
        </span>
        <ChevronRight
          aria-hidden="true"
          className="size-3 shrink-0 text-muted-foreground-3"
        />
      </div>
    );
  }

  const headerTitle = entries
    .map((e) => {
      const stats = computeSubagentStats(e.block.task, e.descendantCount);
      return statsTitle(e.name, stats, getTaskDurationMs(e.block.task));
    })
    .join("\n");

  return (
    <div data-slot="subagent-group" className="flex flex-col">
      <Pressable
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((prev) => !prev)}
        data-slot="subagent-group-header"
        title={headerTitle}
        className="group/step flex min-h-6 w-fit max-w-full cursor-pointer items-center gap-1.5 py-0.5 text-left text-[13px] leading-[18px] outline-none select-none"
      >
        <span className="shrink-0 font-medium text-muted-foreground-1">
          Created{hasNested ? ` ${totalCount}` : ""}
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
      </Pressable>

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
              const stats = computeSubagentStats(task, entry.descendantCount);
              const activity = subagentActivityText(
                task,
                entry.status,
                nowMs,
                parseTimeMs(entry.block.updatedAt),
              );
              const running = entry.status === "running" || entry.status === "waiting";
              const canResume =
                entry.status !== "completed" &&
                getSubagentPaneActions(task, {
                  synthesized: entry.block.id.startsWith("synth-"),
                  running,
                }).canResume;
              const pairedCall =
                toolCallsByTaskId?.[task.taskId] ??
                (task.callId ? toolCallsByTaskId?.[task.callId] : undefined);
              const prompt = getTaskPrompt(pairedCall, task);
              const prs = resolvePullRequestRefs(
                extractPullRequestRefsFromTask(task, pairedCall),
                repoPRs,
              );
              const parentNum = String(entry.index + 1);
              return (
                <SubagentTaskCard
                  key={entry.block.id}
                  title={entry.name}
                  role={task.subagentType ?? task.role}
                  prompt={prompt}
                  status={entry.status}
                  liveActivity={activity.text}
                  idleLabel={activity.idleLabel}
                  interrupted={Boolean(task.interrupted) && !isTaskActive(task)}
                  startedAtMs={parseTimeMs(task.startedAt)}
                  durationMs={getTaskDurationMs(task)}
                  stats={stats}
                  selected={selectedTaskId === task.taskId}
                  onClick={() => openTask(task.taskId)}
                  cloud={isCloud || isRemoteIsolationCall(pairedCall)}
                  metaTrailing={
                    prs.length > 0 ? (
                      <>
                        {prs.slice(0, 2).map((pr) => (
                          <PullRequestBadge key={pr.url} pr={pr} />
                        ))}
                      </>
                    ) : undefined
                  }
                  action={
                    canResume ? (
                      <SubagentResumeAction threadId={threadId} task={task} status={entry.status} />
                    ) : undefined
                  }
                  className={
                    running && !keysAtMount.has(entry.block.id) ? "glass-rise-in" : undefined
                  }
                >
                  {entry.children.length > 0
                    ? entry.children.map((child, childIndex) => (
                        <SubagentChildRow
                          key={child.id}
                          block={child}
                          index={childIndex}
                          status={effectiveStatus(child.task, turnSettledAbnormally)}
                          nowMs={nowMs}
                          selectedTaskId={selectedTaskId}
                          onOpen={openTask}
                          childrenByParent={childrenByParent}
                          turnSettledAbnormally={turnSettledAbnormally}
                          depth={0}
                          numberPath={`${parentNum}.${childIndex + 1}`}
                          repoPRs={repoPRs}
                          isCloud={isCloud}
                        />
                      ))
                    : undefined}
                </SubagentTaskCard>
              );
            })}
          </div>
        </div>
      </div>
    </div>
  );
}
