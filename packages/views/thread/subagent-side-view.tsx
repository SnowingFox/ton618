import * as React from "react";
import {
  ArrowDown,
  Check,
  ChevronDown,
  ChevronLeft,
  Copy,
  List,
  Maximize2,
  Minimize2,
  Plus,
  Square,
  X,
  XCircle,
} from "lucide-react";
import {
  usePlatform,
  useStopTask,
  type QuestionBlock,
  type ThreadStreamState,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  ErrorBoundary,
  MarkerDivider,
  SideSheet,
  DurationRoll,
  SideSheetBody,
  SideSheetClose,
  StreamingMarkdown,
  SubagentStatusIndicator,
  TextRoll,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  formatCompactTokens,
  formatWorkDuration,
  getSubagentStatusText,
  toast,
  useTaskElapsed,
  type SideSheetPresentation,
  type SubagentTaskStatus,
} from "@ton618/ui";
import { QuestionTray } from "./question-tray";
import {
  collectThreadTasks,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskPrompt,
  getTaskResultText,
  isAsyncAgentLaunchCall,
  isTaskActive,
  parseSubagentReport,
  parseTimeMs,
  taskStepsToBlocks,
  type ThreadTaskEntry,
} from "./transcript-model";
import { TranscriptStepList } from "./transcript-steps";

export interface SubagentSideViewProps {
  threadId: string;
  taskId: string;
  threadTitle?: string;
  harness?: string;
  activeQuestion?: QuestionBlock | null;
  stream: ThreadStreamState | undefined;
  onSelectTask?: (taskId: string) => void;
  onClose: () => void;
  onOpenDiff?: (filePath?: string) => void;
  /** Docked beside the transcript, over it (tablets), or full screen (phones). */
  presentation?: SideSheetPresentation;
}

type ActivePaneTab = { kind: "overview" } | { kind: "task"; taskId: string };

function formatDayTimestamp(iso: string | undefined): string {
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

function formatShortTime(iso: string | undefined): string {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  return new Date(ms).toLocaleTimeString([], {
    hour: "numeric",
    minute: "2-digit",
  });
}

function resolveTaskStatus(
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

/** Overview tab listing every subagent in the thread. */
function SubagentOverview({
  threadId,
  entries,
  stream,
  onOpenTask,
}: {
  threadId: string;
  entries: readonly ThreadTaskEntry[];
  stream: ThreadStreamState | undefined;
  onOpenTask: (taskId: string) => void;
}): React.JSX.Element {
  const stopTask = useStopTask();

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
      <div className="flex items-center justify-between px-1 pb-1">
        <span className="text-[11.5px] font-medium text-muted-foreground-2">
          Subagents ({entries.length})
        </span>
      </div>
      {entries.map((entry, idx) => {
        const status = resolveTaskStatus(entry, stream);
        const running = status === "running" || status === "waiting";
        const name = getSubagentDisplayName(entry.task, idx);
        const duration = getTaskDurationMs(entry.task);
        const report = parseSubagentReport(entry.task.output);
        const tokens = report?.tokens;
        const isSynthesized = entry.blockId.startsWith("synth-");
        const subtitle = running
          ? entry.task.liveActivity?.trim() || getSubagentStatusText(status)
          : entry.task.error?.trim() ||
            getTaskResultText(entry.task)?.trim().split("\n")[0] ||
            getSubagentStatusText(status);

        return (
          <div
            key={entry.blockId}
            className="group/ov flex items-start gap-2.5 rounded-[10px] border-[0.5px] border-border-1 bg-secondary/35 px-3 py-2.5 transition-colors hover:border-border-2 hover:bg-secondary/65"
          >
            <button
              type="button"
              onClick={() => onOpenTask(entry.task.taskId)}
              className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5 text-left outline-none"
            >
              <span className="mt-[3px] flex size-4 shrink-0 items-center justify-center">
                <SubagentStatusIndicator status={status} />
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <div className="flex min-w-0 items-baseline justify-between gap-2">
                  <span
                    className={cn(
                      "truncate text-[13px] font-medium text-foreground",
                      running && "italic",
                    )}
                  >
                    {name}
                  </span>
                  <span className="flex shrink-0 items-center gap-1.5 text-[11.5px] text-muted-foreground-3 tabular-nums">
                    {tokens !== undefined && tokens > 0 && (
                      <span>{formatCompactTokens(tokens)}</span>
                    )}
                    {duration !== undefined && (
                      <span>{formatWorkDuration(duration)}</span>
                    )}
                  </span>
                </div>
                {(entry.task.role || entry.task.model) && (
                  <span className="truncate text-[11.5px] text-muted-foreground-3">
                    {[entry.task.role, entry.task.model].filter(Boolean).join(" · ")}
                  </span>
                )}
                {subtitle && (
                  <span
                    className={cn(
                      "truncate text-[12px]",
                      status === "error"
                        ? "text-destructive"
                        : "text-muted-foreground-2",
                    )}
                  >
                    {subtitle}
                  </span>
                )}
              </div>
            </button>
            {running && !isSynthesized && (
              <button
                type="button"
                aria-label={`Stop ${name}`}
                title="Stop subagent"
                disabled={stopTask.isPending}
                onClick={(e) => {
                  e.stopPropagation();
                  stopTask.mutate(
                    { threadId, taskId: entry.task.taskId },
                    {
                      onSuccess: () => toast.success("Stopping subagent"),
                      onError: (err) => toast.error(err.message),
                    },
                  );
                }}
                className="mt-0.5 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground disabled:opacity-45"
              >
                <Square className="size-2.5 fill-current" />
              </button>
            )}
          </div>
        );
      })}
    </div>
  );
}

/** Conversation view for a single subagent tab. */
function SubagentConversation({
  threadId,
  threadTitle,
  harness,
  activeQuestion,
  entry,
  index,
  stream,
  onOpenDiff,
}: {
  threadId: string;
  threadTitle?: string;
  harness?: string;
  activeQuestion?: QuestionBlock | null;
  entry: ThreadTaskEntry;
  index: number;
  stream: ThreadStreamState | undefined;
  onOpenDiff?: (filePath?: string) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const stopTask = useStopTask();
  const bodyRef = React.useRef<HTMLDivElement>(null);
  const pinnedRef = React.useRef(true);
  const [showScrollEnd, setShowScrollEnd] = React.useState(false);
  const [promptExpanded, setPromptExpanded] = React.useState(false);
  const [stepsExpanded, setStepsExpanded] = React.useState(false);
  const [copiedPrompt, setCopiedPrompt] = React.useState(false);
  const [copiedResult, setCopiedResult] = React.useState(false);

  const task = entry.task;
  const status = resolveTaskStatus(entry, stream);
  const running = status === "running" || status === "waiting";
  const elapsedMs = useTaskElapsed(
    running,
    parseTimeMs(task.startedAt),
    getTaskDurationMs(task),
  );

  const stepBlocks = React.useMemo(
    () => taskStepsToBlocks(task, entry.turnId),
    [task, entry.turnId],
  );
  const prompt = getTaskPrompt(entry.toolCall)?.trim() ?? "";
  const longPrompt = prompt.length > 260 || prompt.split("\n").length > 5;
  const output = getTaskResultText(task)?.trim() ?? "";

  const { workStepBlocks, finalStepText } = React.useMemo(() => {
    const last = stepBlocks[stepBlocks.length - 1];
    const lastText = last && last.kind === "text" ? last.content.trim() : "";
    if (!running && lastText && (!output || lastText === output)) {
      return {
        workStepBlocks: stepBlocks.slice(0, -1),
        finalStepText: lastText,
      };
    }
    return { workStepBlocks: stepBlocks, finalStepText: "" };
  }, [stepBlocks, running, output]);

  const failedSteps = React.useMemo(
    () =>
      workStepBlocks.filter(
        (b) =>
          (b.kind === "tool_call" && (b.status === "error" || b.status === "denied")) ||
          b.kind === "error",
      ).length,
    [workStepBlocks],
  );

  const finalResponse = output || finalStepText;
  const isSynthesized = entry.blockId.startsWith("synth-");
  const launchedInBackground =
    isSynthesized && isAsyncAgentLaunchCall(entry.toolCall);

  const dayStamp = formatDayTimestamp(task.startedAt);
  const shortTime = formatShortTime(task.startedAt);
  const name = getSubagentDisplayName(task, index);

  const handleUrlClick = React.useCallback(
    (url: string) => void platform.openExternal(url),
    [platform],
  );

  const handleScroll = React.useCallback(() => {
    const el = bodyRef.current;
    if (!el) return;
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight;
    const pinned = dist < 60;
    pinnedRef.current = pinned;
    setShowScrollEnd(!pinned && el.scrollHeight > el.clientHeight + 80);
  }, []);

  const scrollToEnd = React.useCallback((behavior: ScrollBehavior = "smooth") => {
    const el = bodyRef.current;
    if (!el) return;
    el.scrollTo({ top: el.scrollHeight, behavior });
    pinnedRef.current = true;
    setShowScrollEnd(false);
  }, []);

  // Follow the live tail while pinned
  React.useEffect(() => {
    if (!running || !pinnedRef.current) return;
    const raf = window.requestAnimationFrame(() => {
      const el = bodyRef.current;
      if (el) el.scrollTop = el.scrollHeight;
    });
    return () => window.cancelAnimationFrame(raf);
  }, [running, stepBlocks, task.liveActivity, output]);

  const handleCopyPrompt = async () => {
    if (!prompt) return;
    if (await copyText(prompt)) {
      setCopiedPrompt(true);
      window.setTimeout(() => setCopiedPrompt(false), 1600);
    }
  };

  const handleCopyResult = async () => {
    if (!finalResponse) return;
    if (await copyText(finalResponse)) {
      setCopiedResult(true);
      window.setTimeout(() => setCopiedResult(false), 1600);
    }
  };

  const handleStop = () => {
    stopTask.mutate(
      { threadId, taskId: task.taskId },
      {
        onSuccess: () => toast.success("Stopping subagent"),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const showQuestionInline =
    activeQuestion && activeQuestion.turnId === entry.turnId;

  const workedLabel = (
    <span className="inline-flex items-baseline gap-1.5">
      <span className="inline-flex items-baseline whitespace-pre">
        <span>{running ? "Working" : "Worked"}</span>
        {elapsedMs !== undefined && (
          <>
            <span>{" for "}</span>
            <DurationRoll ms={elapsedMs} />
          </>
        )}
      </span>
      {failedSteps > 0 && (
        <span className="inline-flex items-center gap-1 text-destructive">
          <span>, {failedSteps} failed</span>
          <XCircle className="size-3" />
        </span>
      )}
    </span>
  );

  return (
    <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
      {/* Quiet sub-meta bar when running or with role/model */}
      {(task.role || task.model || (running && !isSynthesized)) && (
        <div className="flex shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1/70 px-4 py-1.5 text-[12px] text-muted-foreground-2">
          <div className="flex min-w-0 items-center gap-1.5 truncate">
            <SubagentStatusIndicator status={status} />
            <span className="truncate font-medium text-foreground">{name}</span>
            {(task.role || task.model) && (
              <span className="truncate text-muted-foreground-3">
                · {[task.role, task.model].filter(Boolean).join(" · ")}
              </span>
            )}
          </div>
          {running && !isSynthesized && (
            <button
              type="button"
              onClick={handleStop}
              disabled={stopTask.isPending}
              data-slot="subagent-stop"
              className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border border-border-2 bg-button px-2 text-[11.5px] font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover disabled:opacity-45"
            >
              <Square className="size-2.5 fill-current" />
              <span>{stopTask.isPending ? "Stopping…" : "Stop"}</span>
            </button>
          )}
        </div>
      )}

      <SideSheetBody
        ref={bodyRef}
        onScroll={handleScroll}
        className="px-4 pt-4 pb-12"
      >
        <div className="mx-auto flex w-full max-w-[640px] flex-col gap-3">
          {/* Centered day timestamp */}
          {dayStamp && (
            <div className="py-1 text-center text-[11.5px] font-medium text-muted-foreground-3 tabular-nums">
              {dayStamp}
            </div>
          )}

          {/* Right-aligned parent prompt bubble */}
          {prompt && (
            <div className="group/subprompt flex flex-col items-end">
              <div className="mb-1 flex items-center gap-1.5 pr-1 text-[11.5px] text-muted-foreground-3">
                <span className="max-w-[220px] truncate font-medium text-muted-foreground-2">
                  {threadTitle || "Parent thread"}
                </span>
                {shortTime && <span className="tabular-nums">{shortTime}</span>}
              </div>
              <div className="relative w-full max-w-[92%] overflow-hidden rounded-2xl bg-secondary/75 px-4 py-3 text-[13.5px] leading-[1.6] text-foreground">
                <div
                  className={cn(
                    "whitespace-pre-wrap break-words",
                    longPrompt &&
                      !promptExpanded &&
                      "max-h-[120px] overflow-hidden [mask-image:linear-gradient(to_bottom,black_55%,transparent_100%)]",
                  )}
                >
                  {prompt}
                </div>
                {longPrompt && (
                  <button
                    type="button"
                    onClick={() => setPromptExpanded((v) => !v)}
                    className="mt-1 inline-flex cursor-pointer items-center gap-1 text-[11.5px] font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
                  >
                    <span>{promptExpanded ? "Show less" : "Show full prompt"}</span>
                    <ChevronDown
                      className={cn(
                        "size-3 transition-transform duration-150",
                        promptExpanded && "rotate-180",
                      )}
                    />
                  </button>
                )}
              </div>
              {/* Reserved-height action row below bubble (zero layout shift) */}
              <div className="mt-1 flex h-6 items-center gap-0.5 opacity-0 transition-opacity duration-150 group-hover/subprompt:opacity-100 focus-within:opacity-100">
                <button
                  type="button"
                  onClick={handleCopyPrompt}
                  aria-label="Copy prompt"
                  title="Copy prompt"
                  className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  {copiedPrompt ? (
                    <Check className="size-[13px]" />
                  ) : (
                    <Copy className="size-[13px]" />
                  )}
                </button>
              </div>
            </div>
          )}

          {/* Centered "Worked for Xs" divider (click to toggle recorded steps) */}
          {(elapsedMs !== undefined || workStepBlocks.length > 0 || running) && (
            <div className="flex flex-col gap-2 py-1">
              {workStepBlocks.length > 0 ? (
                <button
                  type="button"
                  onClick={() => setStepsExpanded((v) => !v)}
                  className="group/div w-full cursor-pointer text-left outline-none"
                  title={
                    stepsExpanded
                      ? "Hide steps"
                      : `Show ${workStepBlocks.length} steps`
                  }
                >
                  <MarkerDivider
                    label={
                      <span className="inline-flex items-center gap-1">
                        {workedLabel}
                        <span className="text-muted-foreground-3">
                          · {workStepBlocks.length}{" "}
                          {workStepBlocks.length === 1 ? "step" : "steps"}
                        </span>
                        <ChevronDown
                          className={cn(
                            "size-3 text-muted-foreground-3 transition-transform duration-150",
                            stepsExpanded && "rotate-180",
                          )}
                        />
                      </span>
                    }
                    live={running}
                  />
                </button>
              ) : (
                <MarkerDivider label={workedLabel} live={running} />
              )}

              {workStepBlocks.length > 0 &&
                (stepsExpanded || running || !finalResponse) && (
                  <div className="px-1">
                    <TranscriptStepList
                      threadId={threadId}
                      turnActive={running}
                      blocks={workStepBlocks}
                      onOpenDiff={onOpenDiff}
                      onUrlClick={handleUrlClick}
                      onFileClick={(path) => onOpenDiff?.(path)}
                    />
                  </div>
                )}
            </div>
          )}

          {/* Live tail status while running */}
          {running && (
            <div className="flex h-5 items-center px-1">
              <TextRoll
                text={task.liveActivity?.trim() || "Working on task…"}
                shimmer
                shimmerTone="secondary"
                className="min-w-0 text-[13px]"
              />
            </div>
          )}

          {/* Final subagent markdown response */}
          {!running && finalResponse && (
            <div data-slot="subagent-result" className="group/subres flex flex-col gap-1 px-1">
              <StreamingMarkdown
                content={finalResponse}
                isStreaming={false}
                mode="full"
                onUrlClick={handleUrlClick}
                onFileClick={(path) => onOpenDiff?.(path)}
                className="text-[13.5px] leading-[1.68] text-foreground"
              />
              <div className="flex h-6 items-center gap-1 pt-0.5 text-[11.5px] text-muted-foreground-3">
                <button
                  type="button"
                  onClick={handleCopyResult}
                  aria-label="Copy subagent response"
                  title="Copy response"
                  className="inline-flex size-6 -ml-1 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  {copiedResult ? (
                    <Check className="size-[13px]" />
                  ) : (
                    <Copy className="size-[13px]" />
                  )}
                </button>
                {shortTime && <span className="tabular-nums">{shortTime}</span>}
              </div>
            </div>
          )}

          {!running && workStepBlocks.length === 0 && !finalResponse && !task.error && (
            <p className="py-6 text-center text-[12.5px] text-muted-foreground-3">
              {launchedInBackground
                ? "Ran in the background. Its result went straight to the main agent, and its steps weren't recorded."
                : isSynthesized
                  ? "Step details weren't recorded for this subagent."
                  : "No steps recorded."}
            </p>
          )}

          {task.error && status === "error" && (
            <p className="rounded-lg bg-destructive-soft/35 px-3 py-2 text-[12.5px] whitespace-pre-wrap break-words text-destructive">
              {task.error}
            </p>
          )}

          {showQuestionInline && activeQuestion && (
            <QuestionTray
              threadId={threadId}
              block={activeQuestion}
              harness={harness}
              variant="inline"
              className="mt-2"
            />
          )}
        </div>
      </SideSheetBody>

      {/* Floating "↓ Scroll to end" pill */}
      <div
        className={cn(
          "pointer-events-none absolute inset-x-0 bottom-3 z-10 flex justify-center transition-opacity duration-150",
          showScrollEnd ? "opacity-100" : "opacity-0",
        )}
      >
        <button
          type="button"
          tabIndex={showScrollEnd ? 0 : -1}
          onClick={() => scrollToEnd("smooth")}
          className={cn(
            "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/95 px-3 text-[12px] font-medium text-foreground shadow-plate backdrop-blur-xs transition-colors hover:bg-card-hover",
            showScrollEnd ? "pointer-events-auto" : "pointer-events-none",
          )}
        >
          <ArrowDown className="size-3.5 text-muted-foreground-2" />
          <span>Scroll to end</span>
        </button>
      </div>
    </div>
  );
}

/**
 * Two-pane subagent inspector:
 * - Header tab strip: `≡ Overview` + opened subagent tabs (italic while running) + `+`
 * - Right-aligned token total + maximize toggle + close
 * - Full conversation rendering inside each subagent tab + Overview directory
 */
export function SubagentSideView({
  threadId,
  taskId,
  threadTitle,
  harness,
  activeQuestion,
  stream,
  onSelectTask,
  onClose,
  onOpenDiff,
  presentation = "docked",
}: SubagentSideViewProps): React.JSX.Element {
  const allSubagents = React.useMemo(
    () =>
      collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"),
    [stream],
  );

  const [openTabIds, setOpenTabIds] = React.useState<string[]>(() =>
    taskId ? [taskId] : [],
  );
  const [activeTab, setActiveTab] = React.useState<ActivePaneTab>(() =>
    taskId ? { kind: "task", taskId } : { kind: "overview" },
  );
  const [expanded, setExpanded] = React.useState(false);

  // Sync whenever the caller selects a subagent card from the transcript
  React.useEffect(() => {
    if (!taskId) return;
    setOpenTabIds((prev) => (prev.includes(taskId) ? prev : [...prev, taskId]));
    setActiveTab({ kind: "task", taskId });
  }, [taskId]);

  const entryById = React.useMemo(() => {
    const map = new Map<string, { entry: ThreadTaskEntry; index: number }>();
    allSubagents.forEach((entry, index) =>
      map.set(entry.task.taskId, { entry, index }),
    );
    return map;
  }, [allSubagents]);

  // Aggregate tokens across opened/active subagent (or all subagents on Overview)
  const headerTokens = React.useMemo(() => {
    if (activeTab.kind === "task") {
      const hit = entryById.get(activeTab.taskId);
      return hit ? (parseSubagentReport(hit.entry.task.output)?.tokens ?? 0) : 0;
    }
    return allSubagents.reduce(
      (sum, e) => sum + (parseSubagentReport(e.task.output)?.tokens ?? 0),
      0,
    );
  }, [activeTab, entryById, allSubagents]);

  const openTaskTab = React.useCallback(
    (id: string) => {
      setOpenTabIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
      setActiveTab({ kind: "task", taskId: id });
      onSelectTask?.(id);
    },
    [onSelectTask],
  );

  const closeTaskTab = (id: string) => {
    setOpenTabIds((prev) => {
      const next = prev.filter((item) => item !== id);
      if (activeTab.kind === "task" && activeTab.taskId === id) {
        const fallback = next[next.length - 1];
        setActiveTab(
          fallback ? { kind: "task", taskId: fallback } : { kind: "overview" },
        );
      }
      return next;
    });
  };

  const activeEntryInfo =
    activeTab.kind === "task" ? entryById.get(activeTab.taskId) : undefined;
  const closedSubagents = allSubagents.filter(
    (e) => !openTabIds.includes(e.task.taskId),
  );
  const isFullscreen = presentation === "fullscreen";

  return (
    <SideSheet
      onClose={onClose}
      presentation={presentation}
      defaultWidth={520}
      label="Subagents"
      data-slot="subagent-side-view"
      className={cn(
        presentation === "docked" && expanded && "!w-[min(760px,58%)] !max-w-[58%]",
      )}
    >
      <ErrorBoundary
        resetKeys={[
          threadId,
          activeTab.kind === "task" ? activeTab.taskId : "overview",
        ]}
        title="Couldn't show this subagent"
        description="Something went wrong rendering its transcript."
      >
        {/* Two-pane tab header: ≡ Overview | Subagent tabs | + ... tokens | maximize | close */}
        <div
          data-slot="subagent-tab-bar"
          className="flex h-11 shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 px-2"
        >
          {isFullscreen && (
            <button
              type="button"
              onClick={onClose}
              aria-label="Back to thread"
              className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground"
            >
              <ChevronLeft className="size-4" />
            </button>
          )}

          <div
            role="tablist"
            aria-label="Subagent tabs"
            className="no-scrollbar flex min-w-0 flex-1 items-center gap-1 overflow-x-auto"
          >
            <button
              type="button"
              role="tab"
              aria-selected={activeTab.kind === "overview"}
              onClick={() => setActiveTab({ kind: "overview" })}
              className={cn(
                "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-[12px] font-medium outline-none transition-colors",
                activeTab.kind === "overview"
                  ? "bg-secondary text-foreground"
                  : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
              )}
            >
              <List className="size-3.5 shrink-0" />
              <span>Overview</span>
            </button>

            {openTabIds.map((id) => {
              const info = entryById.get(id);
              const label = info
                ? getSubagentDisplayName(info.entry.task, info.index)
                : "Subagent";
              const status = info
                ? resolveTaskStatus(info.entry, stream)
                : "completed";
              const running = status === "running" || status === "waiting";
              const selected =
                activeTab.kind === "task" && activeTab.taskId === id;

              return (
                <div
                  key={id}
                  role="tab"
                  aria-selected={selected}
                  className={cn(
                    "group/subtab flex h-7 max-w-[168px] shrink-0 items-center gap-1 rounded-md pl-2 pr-1 text-[12px] font-medium transition-colors",
                    selected
                      ? "bg-secondary text-foreground"
                      : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                  )}
                >
                  <button
                    type="button"
                    onClick={() => openTaskTab(id)}
                    title={label}
                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 outline-none"
                  >
                    <SubagentStatusIndicator status={status} />
                    <span className={cn("truncate", running && "italic")}>
                      {label}
                    </span>
                  </button>
                  <button
                    type="button"
                    aria-label={`Close ${label} tab`}
                    onClick={(e) => {
                      e.stopPropagation();
                      closeTaskTab(id);
                    }}
                    className={cn(
                      "inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary-hover hover:text-foreground",
                      selected
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/subtab:opacity-100",
                    )}
                  >
                    <X className="size-2.5" />
                  </button>
                </div>
              );
            })}

            {allSubagents.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <button
                      type="button"
                      aria-label="Open subagent tab"
                      title="Open subagent tab"
                      className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground"
                    />
                  }
                >
                  <Plus className="size-3.5" />
                </DropdownMenuTrigger>
                <DropdownMenuContent side="bottom" align="start" className="w-60">
                  {(closedSubagents.length > 0 ? closedSubagents : allSubagents).map(
                    (entry) => {
                      const info = entryById.get(entry.task.taskId);
                      const label = getSubagentDisplayName(
                        entry.task,
                        info?.index ?? 0,
                      );
                      const status = resolveTaskStatus(entry, stream);
                      return (
                        <DropdownMenuItem
                          key={entry.blockId}
                          onClick={() => openTaskTab(entry.task.taskId)}
                        >
                          <SubagentStatusIndicator status={status} />
                          <span className="truncate">{label}</span>
                        </DropdownMenuItem>
                      );
                    },
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>

          <div className="flex shrink-0 items-center gap-1 pl-1">
            {headerTokens > 0 && (
              <span className="hidden px-1 text-[11.5px] font-medium text-muted-foreground-3 tabular-nums sm:inline">
                {formatCompactTokens(headerTokens)}
              </span>
            )}
            {presentation === "docked" && (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      onClick={() => setExpanded((v) => !v)}
                      aria-label={expanded ? "Restore pane width" : "Expand pane"}
                      className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
                    />
                  }
                >
                  {expanded ? (
                    <Minimize2 className="size-3.5" />
                  ) : (
                    <Maximize2 className="size-3.5" />
                  )}
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  {expanded ? "Restore width" : "Expand pane"}
                </TooltipContent>
              </Tooltip>
            )}
            <SideSheetClose />
          </div>
        </div>

        {/* Active tab content */}
        {activeTab.kind === "overview" ? (
          <SideSheetBody className="px-0 py-0">
            <SubagentOverview
              threadId={threadId}
              entries={allSubagents}
              stream={stream}
              onOpenTask={openTaskTab}
            />
          </SideSheetBody>
        ) : activeEntryInfo ? (
          <SubagentConversation
            key={activeEntryInfo.entry.task.taskId}
            threadId={threadId}
            threadTitle={threadTitle}
            harness={harness}
            activeQuestion={activeQuestion}
            entry={activeEntryInfo.entry}
            index={activeEntryInfo.index}
            stream={stream}
            onOpenDiff={onOpenDiff}
          />
        ) : (
          <SideSheetBody>
            <p className="py-10 text-center text-[13px] text-muted-foreground-2">
              This subagent is no longer part of the thread.
            </p>
            <div className="flex justify-center">
              <button
                type="button"
                onClick={() => setActiveTab({ kind: "overview" })}
                className="h-7 cursor-pointer rounded-md px-2.5 text-[12px] text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
              >
                Back to Overview
              </button>
            </div>
          </SideSheetBody>
        )}
      </ErrorBoundary>
    </SideSheet>
  );
}
