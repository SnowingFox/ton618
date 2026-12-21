import * as React from "react";
import { createPortal } from "react-dom";
import {
  ChevronDown,
  ChevronLeft,
  ChevronUp,
  CornerDownRight,
  Square,
  SquareTerminal,
} from "lucide-react";
import {
  formatWaitingUntil,
  hasPendingWakeup,
  type Thread,
  type ThreadWaiting,
  useShellStore,
  useStopTask,
  type BackgroundTask,
} from "@ton618/core";
import {
  Pressable,
  DotGridLoader,
  DurationRoll,
  SubagentStatusIndicator,
  TextShimmer,
  usePresence,
  cn,
  formatShortShellCommand,
  toast,
  useTaskElapsed,
  type SubagentTaskStatus,
  ModelName,
} from "@ton618/ui";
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
import { useNow } from "../machines/use-live-ui";
import { WaitingLine } from "./waiting-line";
import { useThreadReadOnly } from "./thread-read-only";

export type ActivityTab = "all" | "working" | "shell";

export interface ActivitySummary {
  subagents: ThreadTaskEntry[];
  shells: ThreadTaskEntry[];
  /** Subagents launched by a listed subagent, keyed by the parent's block id. */
  childrenByParent: Record<string, ThreadTaskEntry[]>;
  activeSubagents: number;
  activeShells: number;
  runningCount: number;
  waitingCount: number;
  /** A scheduled wake-up is separate from background tasks in the waiting state. */
  wakeup?: ThreadWaiting;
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
export function summarizeActivity(
  tasks: readonly ThreadTaskEntry[],
  thread?: Pick<Thread, "waiting" | "status">,
  now = Date.now(),
): ActivitySummary {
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
    wakeup: hasPendingWakeup(thread, now) ? thread?.waiting : undefined,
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

export function useActivitySummary(tasks: readonly ThreadTaskEntry[], thread?: Thread) {
  const now = useNow(60_000, Boolean(thread?.waiting));
  const waiting = thread?.waiting;
  const status = thread?.status;
  return React.useMemo(
    () => summarizeActivity(tasks, status ? { status, waiting } : undefined, now),
    [tasks, status, waiting, now],
  );
}

export function activityDockState(summary: ActivitySummary, tab: ActivityTab | null) {
  const active = Boolean(summary.runningCount || summary.waitingCount || summary.wakeup);
  const hasRows = active || summary.subagents.length > 0 || summary.shells.length > 0;
  const visible = tab !== null && hasRows;
  return { visible, pill: active && !visible };
}

/** Shared dock pill geometry (`h-7 rounded-[var(--radius-card)] bg-card`, hairline only). */
export const DOCK_PILL_CLASS =
  "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[var(--radius-card)] border-[0.5px] border-[var(--card-hairline)] bg-card px-2.5 text-[12px] whitespace-nowrap text-muted-foreground-1 shadow-[var(--sh-card)] outline-none transition-colors hover:text-foreground focus-visible:text-foreground";

export interface ActivityPillsProps {
  summary: ActivitySummary;
  tab: ActivityTab | null;
  onTabChange: (tab: ActivityTab | null) => void;
}

/**
 * Unified collapsed activity pill (`⠿ 2 running, 1 waiting ^`).
 * Hides while the unified ActivityPanel is open so no pill floats between cards.
 */
export function ActivityPills({
  summary,
  tab,
  onTabChange,
}: ActivityPillsProps): React.JSX.Element | null {
  const runningTasks = summary.runningCount;
  const hasRunning = runningTasks > 0;
  const waiting = summary.waitingCount;
  const { pill } = activityDockState(summary, tab);

  const parts: string[] = [];
  if (runningTasks > 0) parts.push(`${runningTasks} running`);
  if (waiting > 0) parts.push(`${waiting} waiting`);
  const until = summary.wakeup && `Waiting until ${formatWaitingUntil(summary.wakeup.until)}`;
  const label = [parts.join(", "), until].filter(Boolean).join(" · ");
  const icon = hasRunning ? "running" : until ? "wakeup" : "dot";

  // Hide the collapsed pill while the expanded drawer is open (it fades out
  // when work ends, keeping its last label for the exit). Never bounce in on
  // initial mount (e.g. switching into a thread that already has running work).
  const shown = pill ? { label, icon } : null;
  const shownAtMountRef = React.useRef(Boolean(shown));
  const presence = usePresence(shown, tab === null ? undefined : 0);
  if (!presence.value) return null;
  const view = presence.value;

  return (
    <Pressable
      type="button"
      data-slot="activity-pill"
      aria-expanded={false}
      aria-hidden={presence.leaving || undefined}
      tabIndex={presence.leaving ? -1 : undefined}
      disabled={presence.leaving}
      onClick={() => onTabChange("all")}
      className={cn(
        DOCK_PILL_CLASS,
        "max-w-full gap-2 focus-visible:ring-2 focus-visible:ring-ring/40",
        presence.leaving
          ? "glass-sink-out"
          : !shownAtMountRef.current && "glass-rise-in",
      )}
    >
      <span className="flex min-w-0 items-center gap-1.5 overflow-hidden">
        {view.icon === "wakeup" ? (
          <DotGridLoader size={10} intervalMs={420} label="Waiting" className="shrink-0 text-muted-foreground-2" />
        ) : view.icon === "running" ? (
          <DotGridLoader
            shape="sweep_3x3"
            size={10}
            label="Running"
            className="text-muted-foreground-1"
          />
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
    </Pressable>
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
  const role = (task.subagentType ?? task.role)?.trim();
  const model = task.model?.trim();

  return (
    <Pressable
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
      {(role || model) && (
        <span className="hidden min-w-0 shrink-0 items-center gap-1.5 text-[12px] text-muted-foreground-3 md:inline-flex">
          {role && <span className="truncate">{role}</span>}
          {role && model && <span aria-hidden="true">·</span>}
          {model && <ModelName name={model} size={11} />}
        </span>
      )}
      <span className="shrink-0 text-[12px] text-muted-foreground-3 tabular-nums">
        <ElapsedLabel task={task} />
      </span>
    </Pressable>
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
  const readOnly = useThreadReadOnly();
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
        {active && !readOnly && (
          <Pressable
            type="button"
            onClick={handleStop}
            disabled={stopTask.isPending}
            aria-label="Stop"
            title="Stop"
            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary disabled:opacity-50"
          >
            <Square className="size-2.5 fill-current" />
          </Pressable>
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

export interface ActivityPanelProps {
  threadId: string;
  summary: ActivitySummary;
  tab: ActivityTab;
  onTabChange: (tab: ActivityTab | null) => void;
  /** Phones: open as a full-screen page (back button) instead of an inline panel. */
  fullscreen?: boolean;
}

/**
 * Unified activity drawer: shows Running (subagents + shells), Waiting,
 * and Recent all together in one hairline-shadowed
 * card with optional slim filter tabs and a full-width bottom collapse bar.
 */
export function ActivityPanel({
  threadId,
  summary,
  tab,
  onTabChange,
  fullscreen = false,
}: ActivityPanelProps): React.JSX.Element {
  const panelRef = React.useRef<HTMLDivElement>(null);
  const bodyRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    panelRef.current?.focus({ preventScroll: true });
  }, [threadId]);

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

  const hasSubagents = summary.subagents.length > 0;
  const hasShells = summary.shells.length > 0;
  const presentKinds = [hasSubagents, hasShells, summary.wakeup].filter(Boolean).length;
  // A task filter can disappear while the panel stays open for a reminder.
  if ((tab === "shell" && !hasShells) || (tab === "working" && !hasSubagents)) tab = "all";
  const wakeup = tab === "all" ? summary.wakeup : undefined;

  const visibleSubagents =
    tab === "all" || tab === "working" ? summary.subagents : [];
  const visibleShells = tab === "all" || tab === "shell" ? summary.shells : [];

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
    <Pressable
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
    </Pressable>
  );

  const isEmpty =
    !wakeup &&
    runningEntries.length === 0 &&
    waitingEntries.length === 0 &&
    finishedEntries.length === 0;

  const panel = (
    <div
      ref={panelRef}
      data-slot="activity-panel"
      tabIndex={-1}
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
          className={cn(
            "flex shrink-0 items-center gap-0.5 border-b-[0.5px] border-border-1/70",
            fullscreen ? "min-h-12 px-2 py-1.5" : "px-2 py-1",
          )}
        >
          {fullscreen && (
            <Pressable
              type="button"
              aria-label="Back"
              onClick={() => onTabChange(null)}
              className="mr-1 inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary"
            >
              <ChevronLeft className="size-5" />
            </Pressable>
          )}
          {presentKinds > 1 ? (
            <div role="tablist" aria-label="Activity filters" className="flex items-center gap-0.5">
              {tabButton("all", "All")}
              {hasSubagents && tabButton("working", "Subagents", summary.activeSubagents || summary.subagents.length)}
              {hasShells && tabButton("shell", "Shell", summary.activeShells || summary.shells.length)}
            </div>
          ) : (
            <span className="text-label font-medium">Activity</span>
          )}
        </div>
      )}

      <div
        ref={bodyRef}
        className={cn(
          "flex flex-col overflow-y-auto px-1.5 py-1",
          fullscreen ? "min-h-0 flex-1 px-2.5 py-2" : "max-h-[40vh]",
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
            {(wakeup || waitingEntries.length > 0) && (
              <>
                <SectionLabel>Waiting</SectionLabel>
                {wakeup && <WaitingLine threadId={threadId} waiting={wakeup} />}
                {waitingEntries.map(renderTaskRow)}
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
        <Pressable
          type="button"
          aria-expanded={true}
          aria-label="Collapse activity details"
          onClick={() => onTabChange(null)}
          className="flex h-7 w-full shrink-0 cursor-pointer items-center justify-center border-t-[0.5px] border-border-1/60 text-muted-foreground-2 outline-none transition-colors hover:bg-popover-hover/60 hover:text-foreground focus-visible:text-foreground"
        >
          <ChevronDown className="size-3.5" />
        </Pressable>
      )}
    </div>
  );

  // Full screen escapes the app panel's stacking context (portal to <body>)
  return fullscreen && typeof document !== "undefined"
    ? createPortal(panel, document.body)
    : panel;
}
