import * as React from "react";
import { createPortal } from "react-dom";
import {
  AlertCircle,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronUp,
  Copy,
  CornerDownRight,
  MessageCircleQuestion,
  RotateCcw,
  Square,
  SquareTerminal,
  Trash2,
  X,
} from "lucide-react";
import {
  usePlatform,
  useShellStore,
  useStopTask,
  type BackgroundTask,
} from "@ton618/core";
import {
  DotGridLoader,
  DurationRoll,
  StreamingMarkdown,
  SubagentStatusIndicator,
  TextShimmer,
  usePresence,
  cn,
  copyText,
  formatShortShellCommand,
  formatWorkDuration,
  toast,
  useTaskElapsed,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import {
  isBtwEntryExpanded,
  type BtwEntry,
  type BtwPillState,
} from "./btw-model";
import {
  getShellOutputTail,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskExitCode,
  getTaskFamily,
  deriveSubagentLiveLine,
  isMonitorTask,
  isTaskActive,
  parseTimeMs,
  type ThreadTaskEntry,
} from "./transcript-model";

export type ActivityTab = "all" | "working" | "shell" | "btw";

export interface ActivitySummary {
  subagents: ThreadTaskEntry[];
  shells: ThreadTaskEntry[];
  /** Subagents launched by a listed subagent, keyed by the parent's block id. */
  childrenByParent: Record<string, ThreadTaskEntry[]>;
  activeSubagents: number;
  activeShells: number;
  runningCount: number;
  waitingCount: number;
}

const RECENT_LIMIT = 6;

function pickVisible(entries: ThreadTaskEntry[]): ThreadTaskEntry[] {
  const active = entries.filter((e) => isTaskActive(e.task));
  const finished = entries.filter((e) => !isTaskActive(e.task));
  const lastTurnId = finished[finished.length - 1]?.turnId;
  const recent = finished
    .filter((e) => e.turnId === lastTurnId)
    .slice(-RECENT_LIMIT)
    .reverse();
  return [...active, ...recent];
}

/** Running/recent background work for the tray, split into subagents vs shells. */
export function summarizeActivity(tasks: readonly ThreadTaskEntry[]): ActivitySummary {
  const subagents: ThreadTaskEntry[] = [];
  const shells: ThreadTaskEntry[] = [];
  const nestedSubagents: ThreadTaskEntry[] = [];
  for (const entry of tasks) {
    // Jobs a subagent ran belong to its side view; only surface them here
    // while they're still running (so they can be seen and stopped).
    if (entry.nestedForeground) continue;
    const isSubagent = getTaskFamily(entry.task) === "subagent";
    // Subagents a subagent launched nest under their parent's row
    if (entry.parentBlockId && isSubagent) {
      nestedSubagents.push(entry);
      continue;
    }
    if (entry.parentBlockId && !isTaskActive(entry.task)) continue;
    if (isSubagent) subagents.push(entry);
    else shells.push(entry);
  }
  const visibleSubagents = pickVisible(subagents);
  const childrenByParent: Record<string, ThreadTaskEntry[]> = {};
  for (const child of nestedSubagents) {
    const parentId = child.parentBlockId!;
    if (!visibleSubagents.some((e) => e.blockId === parentId)) {
      // Parent not listed: keep a running child reachable on its own
      if (isTaskActive(child.task)) visibleSubagents.push(child);
      continue;
    }
    (childrenByParent[parentId] ??= []).push(child);
  }
  const activeAll = [...subagents, ...nestedSubagents, ...shells].filter((e) =>
    isTaskActive(e.task),
  );
  return {
    subagents: visibleSubagents,
    shells: pickVisible(shells),
    childrenByParent,
    activeSubagents: [...subagents, ...nestedSubagents].filter((e) => isTaskActive(e.task))
      .length,
    activeShells: shells.filter((e) => isTaskActive(e.task)).length,
    runningCount: activeAll.filter((e) => e.task.status === "running").length,
    waitingCount: activeAll.filter((e) => e.task.status === "waiting").length,
  };
}

/** Shared dock pill geometry (`h-7 rounded-[var(--radius-card)] bg-card shadow-[var(--sh-card)]`). */
export const DOCK_PILL_CLASS =
  "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[var(--radius-card)] border-[0.5px] border-[var(--card-hairline)] bg-card px-2.5 text-[12px] whitespace-nowrap text-muted-foreground-1 shadow-[var(--sh-card)] outline-none transition-colors hover:text-foreground focus-visible:text-foreground";

export interface ActivityPillsProps {
  summary: ActivitySummary;
  /** Which part of `/btw` the pill should mention (pending or unseen answers). */
  btw?: BtwPillState;
  tab: ActivityTab | null;
  onTabChange: (tab: ActivityTab | null) => void;
}

/**
 * Unified collapsed activity pill (`⠿ 2 running, 1 waiting ^`).
 * The `/btw` part shows only while a side question is pending or its answer
 * is new; past answers live in the panel's `/btw` tab.
 * Hides while the unified ActivityPanel is open so no pill floats between cards.
 */
export function ActivityPills({
  summary,
  btw,
  tab,
  onTabChange,
}: ActivityPillsProps): React.JSX.Element | null {
  const pendingBtw = btw?.pending ?? 0;
  const unseenBtw = btw?.unseen ?? 0;
  const runningTasks = summary.runningCount;
  const hasRunning = runningTasks + pendingBtw > 0;
  const waiting = summary.waitingCount;
  const hasAnything = hasRunning || waiting > 0 || unseenBtw > 0;

  const parts: string[] = [];
  if (runningTasks > 0) parts.push(`${runningTasks} running`);
  if (waiting > 0) parts.push(`${waiting} waiting`);
  if (pendingBtw > 0) parts.push(pendingBtw === 1 ? "/btw answering" : `${pendingBtw} /btw answering`);
  else if (unseenBtw > 0) parts.push(unseenBtw === 1 ? "/btw answered" : `${unseenBtw} /btw answered`);
  const label = parts.join(", ");

  const defaultTab: ActivityTab =
    runningTasks === 0 && waiting === 0 && pendingBtw + unseenBtw > 0 ? "btw" : "all";
  const icon: "running" | "btw" | "dot" = hasRunning
    ? "running"
    : unseenBtw > 0 && waiting === 0
      ? "btw"
      : "dot";

  // Hide the collapsed pill while the expanded drawer is open (it fades out
  // when work ends, keeping its last label for the exit). Never bounce in on
  // initial mount (e.g. switching into a thread that already has running work).
  const shown = hasAnything && tab === null ? { label, icon, defaultTab } : null;
  const shownAtMountRef = React.useRef(Boolean(shown));
  const presence = usePresence(shown, tab === null ? undefined : 0);
  if (!presence.value) return null;
  const view = presence.value;

  return (
    <button
      type="button"
      data-slot="activity-pill"
      aria-expanded={false}
      aria-hidden={presence.leaving || undefined}
      tabIndex={presence.leaving ? -1 : undefined}
      onClick={() => onTabChange(view.defaultTab)}
      className={cn(
        DOCK_PILL_CLASS,
        "gap-2",
        presence.leaving
          ? "glass-sink-out"
          : !shownAtMountRef.current && "glass-rise-in",
      )}
    >
      <span className="flex min-w-0 items-center gap-1.5 overflow-hidden">
        {view.icon === "running" ? (
          <DotGridLoader
            shape="sweep_3x3"
            size={10}
            label="Running"
            className="text-muted-foreground-1"
          />
        ) : view.icon === "btw" ? (
          <MessageCircleQuestion className="size-3.5 shrink-0 text-muted-foreground-2" />
        ) : (
          <span
            aria-hidden="true"
            className="size-1.5 shrink-0 rounded-full bg-muted-foreground-2"
          />
        )}
        <span className="min-w-0 truncate font-normal text-foreground/90 tabular-nums">
          {view.label}
        </span>
      </span>
      <ChevronUp className="size-3.5 shrink-0 text-muted-foreground-2" />
    </button>
  );
}

function SectionLabel({ children }: { children: React.ReactNode }): React.JSX.Element {
  return (
    <span className="px-2 pt-1.5 pb-0.5 text-[11.5px] font-normal text-muted-foreground-2">
      {children}
    </span>
  );
}

function ElapsedLabel({ task }: { task: BackgroundTask }): React.JSX.Element | null {
  const elapsed = useTaskElapsed(
    isTaskActive(task),
    parseTimeMs(task.startedAt),
    getTaskDurationMs(task),
  );
  if (elapsed === undefined) return null;
  return <DurationRoll ms={elapsed} align="end" />;
}

function SubagentRow({
  threadId,
  entry,
  index,
  nested = false,
}: {
  threadId: string;
  entry: ThreadTaskEntry;
  index: number;
  nested?: boolean;
}): React.JSX.Element {
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const task = entry.task;
  const status = task.status as SubagentTaskStatus;
  const active = isTaskActive(task);
  const meta = [task.subagentType ?? task.role, task.model].filter((p): p is string =>
    Boolean(p?.trim()),
  );

  return (
    <button
      type="button"
      data-slot="activity-subagent-row"
      data-nested={nested || undefined}
      onClick={() => openRightPanel({ kind: "subagent", threadId, taskId: task.taskId })}
      className={cn(
        "flex h-7 w-full min-w-0 shrink-0 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-[13px] outline-none transition-colors hover:bg-popover-hover focus-visible:bg-popover-hover",
        nested && "pl-6",
      )}
    >
      {nested && (
        <CornerDownRight aria-hidden="true" className="-ml-3.5 size-3 shrink-0 text-muted-foreground-3" />
      )}
      <span className="flex size-3.5 shrink-0 items-center justify-center">
        <SubagentStatusIndicator status={status} size={11} />
      </span>
      <span className="mask-fade-r min-w-[35%] flex-1 overflow-hidden font-medium whitespace-nowrap text-foreground">
        {getSubagentDisplayName(task, index)}
      </span>
      {active && (
        <span className="hidden max-w-[32%] min-w-0 truncate text-[12px] text-muted-foreground-2 sm:inline">
          <TextShimmer tone="tertiary">{deriveSubagentLiveLine(task).text}</TextShimmer>
        </span>
      )}
      {!active && (
        <span
          className={cn(
            "shrink-0 text-[12px]",
            status === "error" ? "text-destructive" : "text-muted-foreground-3",
          )}
        >
          {status === "error" ? "Failed" : status === "stopped" ? "Stopped" : "Done"}
        </span>
      )}
      {meta.length > 0 && (
        <span className="hidden shrink-0 truncate text-[12px] text-muted-foreground-3 md:inline">
          {meta.join(" · ")}
        </span>
      )}
      <span className="shrink-0 text-[12px] text-muted-foreground-3 tabular-nums">
        <ElapsedLabel task={task} />
      </span>
    </button>
  );
}

function shellStatusText(task: BackgroundTask): string {
  switch (task.status) {
    case "running":
      return isMonitorTask(task) ? "Monitoring" : "Running";
    case "waiting":
      return "Waiting";
    case "completed": {
      const code = getTaskExitCode(task);
      return typeof code === "number" && code !== 0 ? `Exited ${code}` : "Exited";
    }
    case "error": {
      const code = getTaskExitCode(task);
      return typeof code === "number" ? `Failed (${code})` : "Failed";
    }
    case "stopped":
      return "Stopped";
  }
}

function ShellRow({
  threadId,
  entry,
}: {
  threadId: string;
  entry: ThreadTaskEntry;
}): React.JSX.Element {
  const stopTask = useStopTask();
  const task = entry.task;
  const active = isTaskActive(task);
  const command = task.command?.trim() || task.title;
  const title =
    task.title && task.title !== command
      ? task.title
      : (formatShortShellCommand(command, 64) ?? command);
  const tail = getShellOutputTail(task, 5);

  const handleStop = () =>
    stopTask.mutate(
      { threadId, taskId: task.taskId },
      { onError: (err) => toast.error(err.message) },
    );

  return (
    <div
      data-slot="activity-shell-row"
      data-status={task.status}
      className="group/shell-row flex flex-col rounded-md px-2 py-0.5 transition-colors hover:bg-popover-hover/60"
    >
      <div className="flex h-7 min-w-0 items-center gap-2 text-[13px]">
        <span className="flex size-3.5 shrink-0 items-center justify-center text-muted-foreground-2">
          {active ? (
            <DotGridLoader
              shape="sweep_3x3"
              size={11}
              label="Running"
              className={cn(
                "text-muted-foreground-1",
                task.status === "waiting" && "opacity-50",
              )}
            />
          ) : (
            <SquareTerminal className="size-3.5" />
          )}
        </span>
        <span className="mask-fade-r min-w-0 flex-1 overflow-hidden font-medium whitespace-nowrap text-foreground">
          {title}
        </span>
        {title !== command && (
          <span className="hidden max-w-[35%] min-w-0 truncate font-mono text-[11.5px] text-muted-foreground-3 sm:inline">
            {command}
          </span>
        )}
        <span className="flex shrink-0 items-center gap-1 text-[12px] text-muted-foreground-3 tabular-nums">
          <span className={task.status === "error" ? "text-destructive" : undefined}>
            {shellStatusText(task)}
          </span>
          <span aria-hidden="true">·</span>
          <ElapsedLabel task={task} />
        </span>
        {active && (
          <button
            type="button"
            onClick={handleStop}
            disabled={stopTask.isPending}
            aria-label="Stop"
            title="Stop"
            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary disabled:opacity-50"
          >
            <Square className="size-2.5 fill-current" />
          </button>
        )}
      </div>
      {tail ? (
        <pre
          data-slot="activity-shell-tail"
          style={{ fontFamily: "var(--font-terminal)" }}
          className={cn(
            "mb-1 ml-5.5 max-h-[76px] overflow-hidden border-l border-border-1/75 pl-2.5 text-[11.5px] leading-4 whitespace-pre-wrap break-all text-muted-foreground-2",
            tail.split("\n").length >= 4 && "glass-output-tail-mask",
          )}
        >
          {tail}
        </pre>
      ) : null}
    </div>
  );
}

function BtwRow({
  entry,
  expanded,
  onToggle,
  onDismiss,
  onRetry,
}: {
  entry: BtwEntry;
  /** Answer shown under the question; folded rows show only the question line. */
  expanded: boolean;
  onToggle: (id: string, next: boolean) => void;
  onDismiss?: (id: string) => void;
  onRetry?: (entry: BtwEntry) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const [copied, setCopied] = React.useState(false);
  const handleUrlClick = (url: string) => void platform.openExternal(url);
  const ageLabel = formatRelativeTimeAgo(entry.createdAt);

  const handleCopy = async () => {
    if (!entry.answer) return;
    if (await copyText(entry.answer)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    }
  };

  const iconButton =
    "inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 outline-none transition-[opacity,background-color,color] group-hover/btw:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100";

  // Question on top; the loading line, answer or error sits underneath it. Older
  // entries fold to the question line; tapping it opens or folds the answer.
  const canFold = entry.status !== "pending";
  return (
    <div
      data-slot="btw-entry"
      data-status={entry.status}
      data-expanded={expanded || undefined}
      className={cn(
        "group/btw flex flex-col px-2.5 transition-[padding] duration-150",
        expanded ? "gap-2 py-2.5" : "py-1.5",
      )}
    >
      <div className="flex items-start gap-1.5">
        <button
          type="button"
          disabled={!canFold}
          aria-expanded={canFold ? expanded : undefined}
          onClick={() => onToggle(entry.id, !expanded)}
          className="flex min-w-0 flex-1 cursor-pointer items-start gap-1.5 rounded-sm text-left outline-none disabled:cursor-default focus-visible:ring-1 focus-visible:ring-ring/40"
        >
          <span className="shrink-0 text-[13px] leading-[1.45] font-medium text-token-btw decoration-[1.5px] underline-offset-[3px] hover:underline">
            /btw
          </span>
          <span
            className={cn(
              "min-w-0 flex-1 text-[13px] leading-[1.45] font-medium text-foreground",
              expanded ? "break-words" : "truncate",
            )}
          >
            {entry.question}
          </span>
        </button>
        <div className="flex shrink-0 items-center gap-1">
          {!expanded && entry.status === "error" && (
            <AlertCircle aria-label="Failed" className="size-3 text-destructive" />
          )}
          {!expanded && entry.status === "done" && (
            <Check aria-label="Answered" className="size-3 text-muted-foreground-3" />
          )}
          {ageLabel && (
            <span className="text-[11px] text-muted-foreground-3 tabular-nums">
              {ageLabel}
            </span>
          )}
          {entry.status === "done" && entry.answer && (
            <button
              type="button"
              aria-label="Copy answer"
              title="Copy answer"
              onClick={() => void handleCopy()}
              className={iconButton}
            >
              {copied ? <Check className="size-3 text-success" /> : <Copy className="size-3" />}
            </button>
          )}
          {onDismiss && (
            <button
              type="button"
              aria-label="Dismiss side question"
              title="Dismiss"
              onClick={() => onDismiss(entry.id)}
              className={iconButton}
            >
              <X className="size-3" />
            </button>
          )}
        </div>
      </div>

      {entry.status === "pending" && (
        <div className="ml-1 flex items-center gap-2 border-l-2 border-border-2 pl-3 text-[12.5px]">
          <DotGridLoader
            shape="sweep_3x3"
            size={9}
            label="Answering"
            className="text-muted-foreground-2"
          />
          <TextShimmer tone="primary" className="font-medium">
            Answering side question…
          </TextShimmer>
        </div>
      )}

      {expanded && entry.status === "done" && entry.answer && (
        <div className="glass-rise-in ml-1 flex flex-col gap-1.5 border-l-2 border-border-2 pl-3">
          <StreamingMarkdown
            content={entry.answer}
            isStreaming={false}
            mode="full"
            onUrlClick={handleUrlClick}
            className="text-[13px] leading-[1.65] text-foreground"
          />
          {(entry.model || entry.durationMs !== undefined) && (
            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground-3 tabular-nums">
              {entry.model && <span className="truncate font-mono">{entry.model}</span>}
              {entry.model && entry.durationMs !== undefined && (
                <span aria-hidden="true">·</span>
              )}
              {entry.durationMs !== undefined && (
                <span>{formatWorkDuration(entry.durationMs)}</span>
              )}
            </div>
          )}
        </div>
      )}

      {expanded && entry.status === "error" && (
        <div className="glass-rise-in ml-1 flex items-center justify-between gap-2 rounded-md border-[0.5px] border-destructive/25 px-2.5 py-1.5 text-[12px] text-destructive">
          <span className="flex min-w-0 items-center gap-1.5">
            <AlertCircle className="size-3.5 shrink-0" />
            <span className="truncate">
              {entry.error || "Couldn't answer side question"}
            </span>
          </span>
          {onRetry && (
            <button
              type="button"
              onClick={() => onRetry(entry)}
              className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-[11.5px] font-medium text-foreground transition-colors hover:bg-secondary"
            >
              <RotateCcw className="size-3" />
              <span>Retry</span>
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/** Per-entry expand state: collapsed by default, the just-asked answer opens once. */
export interface ActivityPanelProps {
  threadId: string;
  summary: ActivitySummary;
  btwEntries?: readonly BtwEntry[];
  tab: ActivityTab;
  onTabChange: (tab: ActivityTab | null) => void;
  onDismissBtw?: (id: string) => void;
  onClearBtw?: () => void;
  onRetryBtw?: (entry: BtwEntry) => void;
  /** Phones: open as a full-screen page (back button) instead of an inline panel. */
  fullscreen?: boolean;
}

/**
 * Unified activity drawer: shows Running (subagents + shells), Waiting,
 * Side questions (`/btw`), and Recent all together in one hairline-shadowed
 * card with optional slim filter tabs and a full-width bottom collapse bar.
 */
export function ActivityPanel({
  threadId,
  summary,
  btwEntries = [],
  tab,
  onTabChange,
  onDismissBtw,
  onClearBtw,
  onRetryBtw,
  fullscreen = false,
}: ActivityPanelProps): React.JSX.Element {
  const panelRef = React.useRef<HTMLDivElement>(null);
  const bodyRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      if (!fullscreen && !panelRef.current?.contains(document.activeElement)) return;
      event.preventDefault();
      onTabChange(null);
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [onTabChange, fullscreen]);

  const latestBtwKey =
    btwEntries.length > 0
      ? `${btwEntries.length}:${btwEntries[btwEntries.length - 1]?.id}:${btwEntries[btwEntries.length - 1]?.status}`
      : "";

  // Keep latest /btw response visible when switching to /btw or when an answer lands
  React.useEffect(() => {
    if (btwEntries.length === 0) return;
    if (tab !== "btw" && tab !== "all") return;
    const raf = window.requestAnimationFrame(() => {
      const el = bodyRef.current;
      if (el) el.scrollTop = el.scrollHeight;
    });
    return () => window.cancelAnimationFrame(raf);
  }, [latestBtwKey, tab, btwEntries.length]);

  const hasSubagents = summary.subagents.length > 0;
  const hasShells = summary.shells.length > 0;
  const hasBtw = btwEntries.length > 0;
  const presentKinds = [hasSubagents, hasShells, hasBtw].filter(Boolean).length;

  const visibleSubagents =
    tab === "all" || tab === "working" ? summary.subagents : [];
  const visibleShells = tab === "all" || tab === "shell" ? summary.shells : [];
  const visibleBtw = tab === "all" || tab === "btw" ? btwEntries : [];
  // Newest /btw stays open, older ones fold; a tap on a row is remembered per entry.
  const newestBtwId = visibleBtw[visibleBtw.length - 1]?.id;
  const [btwToggled, setBtwToggled] = React.useState<Map<string, boolean>>(() => new Map());
  const toggleBtw = React.useCallback((id: string, next: boolean) => {
    setBtwToggled((prev) => new Map(prev).set(id, next));
  }, []);

  const runningEntries = [...visibleSubagents, ...visibleShells].filter(
    (e) => e.task.status === "running",
  );
  const waitingEntries = [...visibleSubagents, ...visibleShells].filter(
    (e) => e.task.status === "waiting",
  );
  const finishedEntries = [...visibleSubagents, ...visibleShells].filter(
    (e) => !isTaskActive(e.task),
  );

  const indexInTurn = (entry: ThreadTaskEntry) =>
    summary.subagents
      .filter((e) => e.turnId === entry.turnId)
      .sort((a, b) => a.seq - b.seq)
      .findIndex((e) => e.blockId === entry.blockId);

  const renderTaskRow = (entry: ThreadTaskEntry) =>
    getTaskFamily(entry.task) === "subagent" ? (
      <React.Fragment key={entry.blockId}>
        <SubagentRow
          threadId={threadId}
          entry={entry}
          index={Math.max(0, indexInTurn(entry))}
        />
        {(summary.childrenByParent[entry.blockId] ?? []).map((child, childIndex) => (
          <SubagentRow
            key={child.blockId}
            threadId={threadId}
            entry={child}
            index={childIndex}
            nested
          />
        ))}
      </React.Fragment>
    ) : (
      <ShellRow key={entry.blockId} threadId={threadId} entry={entry} />
    );

  const tabButton = (value: ActivityTab, label: string, count?: number) => (
    <button
      type="button"
      role="tab"
      aria-selected={tab === value}
      onClick={() => onTabChange(value)}
      className={cn(
        "inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-[11.5px] font-medium outline-none transition-colors",
        tab === value
          ? "bg-secondary text-foreground"
          : "text-muted-foreground-2 hover:text-foreground",
      )}
    >
      <span>{label}</span>
      {count !== undefined && count > 0 && (
        <span className="text-muted-foreground-3 tabular-nums">{count}</span>
      )}
    </button>
  );

  const isEmpty =
    runningEntries.length === 0 &&
    waitingEntries.length === 0 &&
    finishedEntries.length === 0 &&
    visibleBtw.length === 0;

  const panel = (
    <div
      ref={panelRef}
      data-slot="activity-panel"
      data-fullscreen={fullscreen || undefined}
      role={fullscreen ? "dialog" : "region"}
      aria-modal={fullscreen ? true : undefined}
      aria-label="Thread activity"
      className={cn(
        "flex flex-col overflow-hidden text-card-foreground",
        fullscreen
          ? "glass-side-sheet-enter fixed inset-0 z-50 bg-panel pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]"
          : "glass-rise-in rounded-[var(--radius-card)] border-[0.5px] border-[var(--card-hairline)] bg-card shadow-[var(--sh-card)]",
      )}
    >
      {/* Header strip only when full-screen (back button) or multiple kinds exist for quick filtering */}
      {(fullscreen || presentKinds > 1) && (
        <div
          role="tablist"
          className={cn(
            "flex shrink-0 items-center gap-0.5 border-b-[0.5px] border-border-1/70",
            fullscreen ? "min-h-12 px-2 py-1.5" : "px-2 py-1",
          )}
        >
          {fullscreen && (
            <button
              type="button"
              aria-label="Back"
              onClick={() => onTabChange(null)}
              className="mr-1 inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary"
            >
              <ChevronLeft className="size-5" />
            </button>
          )}
          {tabButton("all", "All")}
          {hasSubagents && tabButton("working", "Subagents", summary.activeSubagents || summary.subagents.length)}
          {hasShells && tabButton("shell", "Shell", summary.activeShells || summary.shells.length)}
          {hasBtw && tabButton("btw", "/btw", btwEntries.length)}
          <span className="flex-1" />
          {hasBtw && btwEntries.length > 1 && onClearBtw && (tab === "all" || tab === "btw") && (
            <button
              type="button"
              onClick={onClearBtw}
              title="Clear side questions"
              className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-[11px] text-muted-foreground-3 outline-none transition-colors hover:bg-secondary hover:text-foreground"
            >
              <Trash2 className="size-3" />
              <span>Clear /btw</span>
            </button>
          )}
        </div>
      )}

      <div
        ref={bodyRef}
        className={cn(
          "flex flex-col overflow-y-auto px-1.5 py-1",
          fullscreen ? "min-h-0 flex-1 px-2.5 py-2" : "max-h-[44vh]",
        )}
      >
        {isEmpty ? (
          <p className="px-2 py-3 text-[12.5px] text-muted-foreground-3">
            No active work in this thread.
          </p>
        ) : (
          <>
            {runningEntries.length > 0 && (
              <>
                <SectionLabel>Running</SectionLabel>
                {runningEntries.map(renderTaskRow)}
              </>
            )}
            {waitingEntries.length > 0 && (
              <>
                <SectionLabel>Waiting</SectionLabel>
                {waitingEntries.map(renderTaskRow)}
              </>
            )}
            {visibleBtw.length > 0 && (
              <>
                {tab !== "btw" && (
                  <div className="flex items-center justify-between pr-1">
                    <SectionLabel>Side questions</SectionLabel>
                    {presentKinds <= 1 && visibleBtw.length > 1 && onClearBtw && (
                      <button
                        type="button"
                        onClick={onClearBtw}
                        className="inline-flex h-5 cursor-pointer items-center gap-1 rounded-sm px-1.5 text-[11px] text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                      >
                        <Trash2 className="size-2.5" />
                        <span>Clear</span>
                      </button>
                    )}
                  </div>
                )}
                {tab === "btw" && presentKinds <= 1 && (
                  <div className="flex items-center justify-between border-b-[0.5px] border-border-1/70 px-2.5 py-1.5">
                    <span className="inline-flex items-center gap-1.5 text-[11.5px] font-medium text-muted-foreground-1">
                      <MessageCircleQuestion className="size-3.5 text-muted-foreground-2" />
                      <span>Side questions</span>
                      <span className="font-mono text-[11px] text-muted-foreground-3 tabular-nums">
                        {visibleBtw.length}
                      </span>
                    </span>
                    {visibleBtw.length > 1 && onClearBtw && (
                      <button
                        type="button"
                        onClick={onClearBtw}
                        className="inline-flex h-5 cursor-pointer items-center gap-1 rounded-sm px-1.5 text-[11px] text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                      >
                        <Trash2 className="size-2.5" />
                        <span>Clear</span>
                      </button>
                    )}
                  </div>
                )}
                <div className="flex flex-col">
                  {visibleBtw.map((entry) => (
                    <BtwRow
                      key={entry.id}
                      entry={entry}
                      expanded={isBtwEntryExpanded(entry, btwToggled, newestBtwId)}
                      onToggle={toggleBtw}
                      onDismiss={onDismissBtw}
                      onRetry={onRetryBtw}
                    />
                  ))}
                </div>
              </>
            )}
            {finishedEntries.length > 0 && (
              <>
                <SectionLabel>Recent</SectionLabel>
                {finishedEntries.map(renderTaskRow)}
              </>
            )}
          </>
        )}
      </div>

      {/* Full-width bottom collapse handle */}
      {!fullscreen && (
        <button
          type="button"
          aria-expanded={true}
          aria-label="Collapse activity details"
          onClick={() => onTabChange(null)}
          className="flex h-7 w-full shrink-0 cursor-pointer items-center justify-center border-t-[0.5px] border-border-1/60 text-muted-foreground-2 outline-none transition-colors hover:bg-popover-hover/60 hover:text-foreground focus-visible:text-foreground"
        >
          <ChevronDown className="size-3.5" />
        </button>
      )}
    </div>
  );

  // Full screen escapes the app panel's stacking context (portal to <body>)
  return fullscreen && typeof document !== "undefined"
    ? createPortal(panel, document.body)
    : panel;
}
