import * as React from "react";
import {
  ArrowDown,
  Check,
  ChevronDown,
  ChevronLeft,
  Cloud,
  Copy,
  CornerDownRight,
  List,
  Maximize2,
  Minimize2,
  Play,
  Plus,
  Square,
  X,
  XCircle,
} from "lucide-react";
import {
  usePlatform,
  useResumeTask,
  useStopTask,
  useThreadPRs,
  type PullRequestInfo,
  type QuestionBlock,
  type SubagentMessage,
  type TaskBlock,
  type ThreadStreamState,
} from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  ErrorBoundary,
  IconButton,
  MarkerDivider,
  SideSheet,
  DurationRoll,
  SideSheetBody,
  SideSheetClose,
  StreamingMarkdown,
  SubagentStatsInline,
  SubagentStatusIndicator,
  TextRoll,
  TextShimmer,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  formatCompactTokens,
  formatDuration,
  getSubagentStatusText,
  toast,
  useKeysAtMount,
  useTaskElapsed,
  type SideSheetPresentation,
  type SubagentTaskStatus,
  ModelName,
} from "@ton618/ui";
import { getHarnessLabel } from "../common/format";
import { PullRequestBadge } from "../git/pr-badge";
import {
  extractPullRequestRefsFromTask,
  resolvePullRequestRefs,
} from "../git/pr-refs";
import { QuestionTray } from "./question-tray";
import { SubagentChildRow, subagentActivityText, useLiveClock } from "./subagent-group";
import {
  buildSubagentTimeline,
  collapseSubagentLineages,
  collectSubagentMessages,
  describePaneTab,
  entryToTaskBlock,
  findStepChildEntry,
  getPromptPreview,
  getStepCallId,
  getHiddenTimelineCount,
  getLiveStepRunKey,
  getSubagentChildren,
  getSubagentPaneActions,
  resolvePaneEntry,
} from "./subagent-view-model";
import {
  collectThreadTasks,
  computeSubagentStats,
  describeSubagentPaneStatus,
  SUBAGENT_PANE_STATUS_LABELS,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskModel,
  getTaskPrompt,
  getTaskResultText,
  getTaskTokens,
  isAsyncAgentLaunchCall,
  isTaskActive,
  parseTimeMs,
  taskStepsToBlocks,
  type ThreadTaskEntry,
} from "./transcript-model";
import { TranscriptStepList } from "./transcript-steps";
import { useThreadReadOnly } from "./thread-read-only";

export interface SubagentSideViewProps {
  threadId: string;
  taskId: string;
  /** @deprecated No longer shown; kept so callers need not change. */
  threadTitle?: string;
  harness?: string;
  activeQuestion?: QuestionBlock | null;
  stream: ThreadStreamState | undefined;
  onSelectTask?: (taskId: string) => void;
  onClose: () => void;
  onOpenDiff?: (filePath?: string) => void;
  /** Docked beside the transcript, over it (tablets), or full screen (phones). */
  presentation?: SideSheetPresentation;
  /** The thread runs on a cloud machine. */
  isCloud?: boolean;
  /** Embedded inside WorkspacePanel: omits the redundant outer SideSheet and subagent tab bar. */
  embedded?: boolean;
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

function useStopSubagent(threadId: string) {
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

/** Widest live status label: sizes the header's status slot so nothing after it shifts. */
const PANE_STATUS_SIZER = SUBAGENT_PANE_STATUS_LABELS.reduce((widest, label) =>
  label.length > widest.length ? label : widest,
);

const SECONDARY_BUTTON_CLASS =
  "inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border border-border-2 bg-button px-2 text-[11.5px] font-medium text-foreground shadow-plate outline-none transition-colors hover:bg-button-hover focus-visible:ring-1 focus-visible:ring-ring/40 disabled:cursor-default disabled:opacity-45";

/** Build a parentBlockId → TaskBlock[] adjacency map for recursive child trees. */
function buildChildrenByParentMap(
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
function flattenSubagentTree(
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
function SubagentOverview({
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
                      <SubagentStatsInline stats={stats} trailingSeparator={duration !== undefined} />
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
                <IconButton
                  type="button" label={`Stop ${name}`} size="icon-xs"
                  title="Stop subagent"
                  disabled={pending}
                  onClick={(e) => {
                    e.stopPropagation();
                    stop(entry.task.taskId);
                  }}
                  className="mt-0.5 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground disabled:opacity-45"
                >
                  <Square className="size-2.5 fill-current" />
                </IconButton>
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

/** A message sent to (right) or by (left) the subagent, inline in its timeline. */
function SubagentMessageBubble({
  message,
  onUrlClick,
}: {
  message: SubagentMessage;
  onUrlClick: (url: string) => void;
}): React.JSX.Element {
  const incoming = message.direction === "to_subagent";
  const label = incoming
    ? message.kind === "prompt"
      ? "Prompt"
      : "Message from main agent"
    : message.kind === "notification"
      ? "Notification"
      : message.kind === "result"
        ? "Reported back"
        : "Message to main agent";
  const time = formatShortTime(message.ts);
  return (
    <div
      data-slot="subagent-message"
      data-direction={message.direction}
      className={cn("flex flex-col gap-1", incoming ? "items-end" : "items-start")}
    >
      <span className="flex items-center gap-1.5 px-1 text-[11px] text-muted-foreground-3">
        <span className="font-medium text-muted-foreground-2">{label}</span>
        {time && <span className="tabular-nums">{time}</span>}
      </span>
      <div
        className={cn(
          "max-w-[88%] rounded-xl px-3 py-2 text-[12.5px] leading-[1.55] text-foreground",
          incoming ? "bg-secondary/75" : "border-[0.5px] border-border-1 bg-card",
        )}
      >
        <StreamingMarkdown
          content={message.text}
          isStreaming={false}
          mode="full"
          onUrlClick={onUrlClick}
          className="text-[12.5px] leading-[1.55]"
        />
      </div>
    </div>
  );
}

/** Conversation view for a single subagent tab. */
function SubagentConversation({
  threadId,
  harness,
  activeQuestion,
  entry,
  allEntries,
  index,
  stream,
  stale,
  repoPRs,
  isCloud = false,
  onOpenTask,
  onOpenDiff,
}: {
  threadId: string;
  harness?: string;
  activeQuestion?: QuestionBlock | null;
  entry: ThreadTaskEntry;
  allEntries: readonly ThreadTaskEntry[];
  index: number;
  stream: ThreadStreamState | undefined;
  /** The stream no longer lists this task (shown from the last known copy). */
  stale: boolean;
  repoPRs?: readonly PullRequestInfo[];
  isCloud?: boolean;
  onOpenTask: (taskId: string) => void;
  onOpenDiff?: (filePath?: string) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const { stop, pending: stopPending } = useStopSubagent(threadId);
  const readOnly = useThreadReadOnly();
  const resumeTask = useResumeTask();
  const bodyRef = React.useRef<HTMLDivElement>(null);
  const contentRef = React.useRef<HTMLDivElement>(null);
  const pinnedRef = React.useRef(true);
  const [showScrollEnd, setShowScrollEnd] = React.useState(false);
  const [promptExpanded, setPromptExpanded] = React.useState(false);
  const [earlierExpanded, setEarlierExpanded] = React.useState(false);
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
  const nowMs = useLiveClock(running);

  const children = React.useMemo(
    () => getSubagentChildren(allEntries, entry),
    [allEntries, entry],
  );
  const stats = React.useMemo(
    () => computeSubagentStats(task, children.length),
    [task, children.length],
  );
  const stepBlocks = React.useMemo(
    () => taskStepsToBlocks(task, entry.turnId),
    [task, entry.turnId],
  );
  const prompt = getTaskPrompt(entry.toolCall, task)?.trim() ?? "";
  const promptPreview = getPromptPreview(prompt);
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

  const messages = React.useMemo(
    () => collectSubagentMessages(entry, stream),
    [entry, stream],
  );

  // Steps and messages in time order; launch steps become child rows
  const timeline = React.useMemo(
    () =>
      buildSubagentTimeline(workStepBlocks, messages, {
        prompt,
        result: finalResponse,
        childForStep: (block) => {
          const callId = getStepCallId(block);
          if (!callId) return undefined;
          const child = findStepChildEntry(allEntries, callId);
          return child && child.blockId !== entry.blockId ? child : undefined;
        },
      }),
    [workStepBlocks, messages, prompt, finalResponse, allEntries, entry.blockId],
  );
  // Children the steps don't mention (explicit parentTaskId) get their own section
  const linkedChildIds = React.useMemo(
    () =>
      new Set(
        timeline.flatMap((item) => (item.kind === "child" ? [item.child.blockId] : [])),
      ),
    [timeline],
  );
  const unlinkedChildren = children.filter((child) => !linkedChildIds.has(child.blockId));

  // A long log opened after it settled folds to its newest items; one watched
  // live keeps every step when the subagent finishes (nothing vanishes)
  const watchedLiveRef = React.useRef(running);
  if (running) watchedLiveRef.current = true;
  const hiddenCount = getHiddenTimelineCount({
    running,
    watchedLive: watchedLiveRef.current,
    expanded: earlierExpanded,
    itemCount: timeline.length,
    hasResult: Boolean(finalResponse),
  });
  const visibleTimeline = hiddenCount > 0 ? timeline.slice(hiddenCount) : timeline;
  const liveRunKey = getLiveStepRunKey(timeline, running);
  // Items that arrive while the pane is open fade in; those on first paint don't
  const keysAtMount = useKeysAtMount(timeline.map((item) => item.key));

  const isSynthesized = entry.blockId.startsWith("synth-");
  const launchedInBackground =
    isSynthesized && isAsyncAgentLaunchCall(entry.toolCall);
  const actions = getSubagentPaneActions(task, { synthesized: isSynthesized, running });
  const interrupted = Boolean(task.interrupted) && !running;

  const hasInFlightStep = React.useMemo(
    () =>
      workStepBlocks.some(
        (b) =>
          (b.kind === "tool_call" && b.status === "running") ||
          ((b.kind === "text" || b.kind === "thinking") && Boolean(b.streaming)),
      ),
    [workStepBlocks],
  );
  const liveActivityFallback =
    running && !hasInFlightStep
      ? subagentActivityText(task, status, nowMs, parseTimeMs(entry.updatedAt))
      : undefined;

  const firstPromptMsg = messages.find(
    (m) => m.kind === "prompt" && m.direction === "to_subagent" && m.ts,
  );
  const promptTimestamp = firstPromptMsg?.ts ?? task.startedAt;
  const dayStamp = formatDayTimestamp(promptTimestamp);
  const shortTime = formatShortTime(promptTimestamp);
  const name = getSubagentDisplayName(task, index);
  const owningTurn = stream?.turnsById[entry.turnId];
  const resolvedModel = getTaskModel(entry.toolCall, task, owningTurn?.modelKey);
  const resolvedHarness = task.harness || owningTurn?.harness || harness;
  const meta = [task.subagentType ?? task.role, resolvedModel].filter(
    (part): part is string => Boolean(part?.trim()),
  );
  const harnessLabel = resolvedHarness ? getHarnessLabel(resolvedHarness) : undefined;
  const liveStatus = running
    ? describeSubagentPaneStatus(task, status, nowMs, parseTimeMs(entry.updatedAt))
    : undefined;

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

  // Follow the live tail unless the reader scrolled up
  React.useEffect(() => {
    if (!running || !pinnedRef.current) return;
    const raf = window.requestAnimationFrame(() => {
      const el = bodyRef.current;
      if (el) el.scrollTop = el.scrollHeight;
    });
    return () => window.cancelAnimationFrame(raf);
  }, [running, timeline, output]);

  // Rows fold and open with height transitions, so the content keeps growing after
  // the render that caused it: stay on the newest step through the whole animation
  React.useEffect(() => {
    const el = bodyRef.current;
    const content = contentRef.current;
    if (!running || !el || !content || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      if (pinnedRef.current) el.scrollTop = el.scrollHeight;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, [running]);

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

  const handleResume = () => {
    resumeTask.mutate(
      { threadId, taskId: task.taskId },
      {
        onSuccess: () => toast.success("Resuming subagent"),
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

  const childrenByParent = React.useMemo(
    () => buildChildrenByParentMap(allEntries),
    [allEntries],
  );
  const subagentPRs = React.useMemo(
    () =>
      resolvePullRequestRefs(
        extractPullRequestRefsFromTask(task, entry.toolCall),
        repoPRs,
      ),
    [task, entry.toolCall, repoPRs],
  );

  const renderChild = (child: ThreadTaskEntry, key: string, childIndex = 0) => (
    <SubagentChildRow
      key={key}
      block={entryToTaskBlock(child)}
      index={childIndex}
      status={resolveTaskStatus(child, stream)}
      nowMs={nowMs}
      onOpen={onOpenTask}
      childrenByParent={childrenByParent}
      depth={0}
      repoPRs={repoPRs}
      isCloud={isCloud}
    />
  );

  return (
    <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
      {/* Header: title · type · model, then stats and a compact Stop / Resume */}
      <div
        data-slot="subagent-pane-header"
        className="relative z-10 flex shrink-0 flex-col gap-0.5 bg-panel px-4 pt-1.5 pb-2 text-[12px] text-muted-foreground-2"
      >
        <div className="flex min-w-0 items-center gap-1.5">
          <SubagentStatusIndicator status={status} />
          <span
            className="min-w-0 truncate font-medium text-foreground"
            title={describePaneTab(name, task)}
          >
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
          {task.subagentType || task.role ? (
            <span className="shrink-0 text-muted-foreground-3">
              · {task.subagentType ?? task.role}
            </span>
          ) : null}
          <span className="flex-1" />
          {actions.canStop && !readOnly && (
            <Button
              type="button" variant="secondary" size="xs"
              onClick={() => stop(task.taskId)}
              disabled={stopPending}
              data-slot="subagent-stop"
              className={SECONDARY_BUTTON_CLASS}
            >
              <Square className="size-2.5 fill-current" />
              <span>{stopPending ? "Stopping…" : "Stop"}</span>
            </Button>
          )}
          {actions.canResume && !readOnly && (
            <Button
              type="button" variant="secondary" size="xs"
              onClick={handleResume}
              disabled={resumeTask.isPending}
              data-slot="subagent-resume"
              className={SECONDARY_BUTTON_CLASS}
            >
              <Play className="size-2.5 fill-current" />
              <span>{resumeTask.isPending ? "Resuming…" : "Resume"}</span>
            </Button>
          )}
        </div>
        <div className="flex h-[18px] min-w-0 items-center gap-1.5 pl-[18px] text-[11.5px] text-muted-foreground-3 tabular-nums">
          {liveStatus ? (
            // What kind of step it is on; the step itself is one row in the list below.
            // A fixed-width slot (widest verb) so a change never shifts what follows.
            <span
              data-slot="subagent-pane-status"
              title={
                liveStatus.quietMs !== undefined
                  ? `No new activity for ${formatDuration(liveStatus.quietMs)}`
                  : undefined
              }
              className="inline-grid shrink-0 font-medium text-muted-foreground-2"
            >
              <span aria-hidden="true" className="invisible col-start-1 row-start-1 whitespace-pre">
                {PANE_STATUS_SIZER}
              </span>
              <TextRoll
                text={liveStatus.label}
                shimmer
                shimmerTone="tertiary"
                minHoldMs={1200}
                fadeRight={false}
                className="col-start-1 row-start-1 h-[18px] text-[11.5px] leading-[18px]"
              />
            </span>
          ) : (
            <span
              className={cn(
                "shrink-0",
                status === "error" && "text-destructive",
                interrupted && "text-foreground/80",
              )}
            >
              {interrupted ? "Interrupted" : getSubagentStatusText(status)}
            </span>
          )}
          {elapsedMs !== undefined && (
            <>
              <span aria-hidden="true">·</span>
              <DurationRoll ms={elapsedMs} />
            </>
          )}
          {/* shrink-0: a nowrap stats row allowed to shrink spills over the next item */}
          <SubagentStatsInline stats={stats} leadingSeparator className="shrink-0" />
          {harnessLabel && <span className="shrink-0">· {harnessLabel}</span>}
          {resolvedModel && (
            <>
              <span aria-hidden="true" className="shrink-0">·</span>
              <ModelName name={resolvedModel} size={11} nameClassName="font-mono text-[11px]" />
            </>
          )}
          {subagentPRs.length > 0 && (
            <>
              <span aria-hidden="true">·</span>
              {subagentPRs.slice(0, 2).map((pr) => (
                <PullRequestBadge key={pr.url} pr={pr} />
              ))}
            </>
          )}
          {stale && <span className="shrink-0 text-muted-foreground-3">· not in the live stream</span>}
        </div>
      </div>

      <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
        {/* Soft scroll fade directly under the subagent header — no hard clipping line */}
        <div
          aria-hidden="true"
          data-slot="subagent-body-top-fade"
          className="pointer-events-none absolute inset-x-0 top-0 z-10 h-8 bg-gradient-to-b from-panel from-15% via-panel/70 via-55% to-transparent"
        />
        <SideSheetBody
          ref={bodyRef}
          onScroll={handleScroll}
          className="px-4 pt-5 pb-12"
        >
        <div ref={contentRef} className="mx-auto flex w-full max-w-[640px] flex-col gap-3">
          {dayStamp && (
            <div className="py-1 text-center text-[11.5px] font-medium text-muted-foreground-3 tabular-nums">
              {dayStamp}
            </div>
          )}

          {/* Prompt: first lines, expandable */}
          {prompt && (
            <div data-slot="subagent-prompt" className="group/subprompt flex flex-col gap-1">
              <div className="flex items-center gap-1.5 text-[11.5px] text-muted-foreground-3">
                <span className="font-medium text-muted-foreground-2">Prompt</span>
                {shortTime && <span className="tabular-nums">{shortTime}</span>}
                <span className="flex-1" />
                <IconButton
                  type="button"
                  onClick={handleCopyPrompt} label="Copy prompt" size="icon-xs"
                  title="Copy prompt"
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 opacity-0 transition-[opacity,color] group-hover/subprompt:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
                >
                  {copiedPrompt ? <Check className="size-3" /> : <Copy className="size-3" />}
                </IconButton>
              </div>
              <div className="rounded-2xl bg-secondary/75 px-4 py-3 text-[13.5px] leading-[1.6] text-foreground">
                <div className="whitespace-pre-wrap break-words">
                  {promptExpanded ? prompt : promptPreview.preview}
                </div>
                {promptPreview.truncated && (
                  <Button
                    type="button" variant="ghost" size="xs"
                    onClick={() => setPromptExpanded((v) => !v)}
                    aria-expanded={promptExpanded}
                    className="mt-1 inline-flex cursor-pointer items-center gap-1 text-[11.5px] font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
                  >
                    <span>{promptExpanded ? "Show less" : "Show full prompt"}</span>
                    <ChevronDown
                      className={cn(
                        "size-3 transition-transform duration-150",
                        promptExpanded && "rotate-180",
                      )}
                    />
                  </Button>
                )}
              </div>
            </div>
          )}

          {(elapsedMs !== undefined || timeline.length > 0 || running) && (
            <MarkerDivider label={workedLabel} live={running} />
          )}

          {hiddenCount > 0 && (
            <Button
              type="button" variant="ghost" size="xs"
              onClick={() => setEarlierExpanded(true)}
              className="inline-flex h-6 w-fit cursor-pointer items-center gap-1 rounded-md px-1.5 text-[12px] text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
            >
              <ChevronDown className="size-3" />
              <span className="tabular-nums">
                Show {hiddenCount} earlier {hiddenCount === 1 ? "item" : "items"}
              </span>
            </Button>
          )}

          {/* Step log, messages and child subagents in time order */}
          {visibleTimeline.map((item) => {
            const enter = !keysAtMount.has(item.key) && "sd-block-in";
            if (item.kind === "message") {
              return (
                <div key={item.key} className={cn(enter || undefined)}>
                  <SubagentMessageBubble message={item.message} onUrlClick={handleUrlClick} />
                </div>
              );
            }
            if (item.kind === "child") {
              return (
                <div key={item.key} data-slot="subagent-step-child" className={cn("-mx-1", enter)}>
                  {renderChild(item.child, item.key)}
                </div>
              );
            }
            // The in-flight step is one row inside this list ("Running …"), the same
            // as on the thread page; no separate live row repeats it below.
            return (
              <div key={item.key} className={cn("px-1", enter)}>
                <TranscriptStepList
                  threadId={threadId}
                  turnActive={running}
                  liveTail={item.key === liveRunKey}
                  blocks={item.blocks}
                  onOpenDiff={onOpenDiff}
                  onUrlClick={handleUrlClick}
                  onFileClick={(path) => onOpenDiff?.(path)}
                />
              </div>
            );
          })}

          {liveActivityFallback?.text && (
            <div
              data-slot="subagent-live-fallback"
              className="flex min-w-0 items-baseline gap-1.5 px-1 text-[13px] leading-5"
            >
              <TextShimmer tone="secondary" className="min-w-0 truncate">
                {liveActivityFallback.text}
              </TextShimmer>
              {liveActivityFallback.idleLabel && (
                <span className="shrink-0 text-[11.5px] text-muted-foreground-3 tabular-nums">
                  {liveActivityFallback.idleLabel}
                </span>
              )}
            </div>
          )}

          {unlinkedChildren.length > 0 && (
            <div data-slot="subagent-pane-children" className="flex flex-col gap-0.5">
              <span className="flex items-center gap-1 px-1 text-[11.5px] font-medium text-muted-foreground-2">
                <CornerDownRight className="size-3" />
                Subagents
              </span>
              <div className="-mx-1 flex flex-col">
                {unlinkedChildren.map((child) => renderChild(child, child.blockId))}
              </div>
            </div>
          )}

          {/* Final subagent markdown response */}
          {!running && finalResponse && (
            <div
              data-slot="subagent-result"
              className={cn(
                "group/subres flex flex-col gap-1",
                watchedLiveRef.current && "glass-rise-in",
              )}
            >
              <span className="px-1 text-[11.5px] font-medium text-muted-foreground-2">Result</span>
              <div className="px-1">
                <StreamingMarkdown
                  content={finalResponse}
                  isStreaming={false}
                  mode="full"
                  onUrlClick={handleUrlClick}
                  onFileClick={(path) => onOpenDiff?.(path)}
                  className="text-[13px] leading-[1.62] text-foreground"
                />
              </div>
              <div className="flex h-6 items-center gap-1 px-1 text-[11.5px] text-muted-foreground-3">
                <IconButton
                  type="button"
                  onClick={handleCopyResult} label="Copy subagent response" size="icon-xs"
                  title="Copy response"
                  className="-ml-1 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  {copiedResult ? (
                    <Check className="size-[13px]" />
                  ) : (
                    <Copy className="size-[13px]" />
                  )}
                </IconButton>
                {formatShortTime(task.completedAt) && (
                  <span className="tabular-nums">{formatShortTime(task.completedAt)}</span>
                )}
              </div>
            </div>
          )}

          {interrupted && (
            <p className="rounded-lg border-[0.5px] border-border-1 bg-card px-3 py-2 text-[12.5px] text-muted-foreground-1">
              Interrupted when the session restarted.
              {actions.canResume ? " Resume continues it where it stopped." : ""}
            </p>
          )}

          {!running && timeline.length === 0 && !finalResponse && !task.error && !interrupted && (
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
              harness={harness} variant="inline"
              className="mt-2"
            />
          )}
        </div>
      </SideSheetBody>
      </div>

      {/* Floating "↓ Scroll to end" pill */}
      <div
        className={cn(
          "pointer-events-none absolute inset-x-0 bottom-3 z-10 flex justify-center transition-opacity duration-150",
          showScrollEnd ? "opacity-100" : "opacity-0",
        )}
      >
          <Button
          type="button" variant="secondary" size="sm"
          tabIndex={showScrollEnd ? 0 : -1}
          onClick={() => scrollToEnd("smooth")}
          className={cn(
            "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/95 px-3 text-[12px] font-medium text-foreground shadow-plate backdrop-blur-xs transition-colors hover:bg-card-hover",
            showScrollEnd ? "pointer-events-auto" : "pointer-events-none",
          )}
        >
          <ArrowDown className="size-3.5 text-muted-foreground-2" />
          <span>Scroll to end</span>
        </Button>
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
  harness,
  activeQuestion,
  stream,
  onSelectTask,
  onClose,
  onOpenDiff,
  presentation = "docked",
  isCloud = false,
  embedded = false,
}: SubagentSideViewProps): React.JSX.Element {
  const prsQuery = useThreadPRs(threadId);
  const repoPRs = prsQuery.data?.pullRequests;
  const allSubagents = React.useMemo(
    () =>
      collapseSubagentLineages(
        collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"),
      ),
    [stream],
  );
  const treeSubagents = React.useMemo(
    () => flattenSubagentTree(allSubagents),
    [allSubagents],
  );

  const [openTabIds, setOpenTabIds] = React.useState<string[]>(() =>
    taskId ? [taskId] : [],
  );
  const [activeTab, setActiveTab] = React.useState<ActivePaneTab>(() =>
    taskId ? { kind: "task", taskId } : { kind: "overview" },
  );
  const [expanded, setExpanded] = React.useState(false);

  const indexByBlockId = React.useMemo(() => {
    const map = new Map<string, number>();
    allSubagents.forEach((entry, index) => map.set(entry.blockId, index));
    return map;
  }, [allSubagents]);

  // Tabs resolve through every id a task is known by (tool call id, native id,
  // twin aliases, or resumed runs of the same agent), from any turn. A task the
  // stream drops for a moment keeps its last known copy instead of vanishing.
  const lastKnownRef = React.useRef(new Map<string, ThreadTaskEntry>());
  const resolveTab = React.useCallback(
    (id: string) => {
      const hit = resolvePaneEntry(allSubagents, id, lastKnownRef.current);
      if (hit && !hit.stale) lastKnownRef.current.set(id, hit.entry);
      return hit
        ? { ...hit, index: indexByBlockId.get(hit.entry.blockId) ?? 0 }
        : null;
    },
    [allSubagents, indexByBlockId],
  );

  const resolveTabRef = React.useRef(resolveTab);
  resolveTabRef.current = resolveTab;
  const openTabIdsRef = React.useRef(openTabIds);
  openTabIdsRef.current = openTabIds;

  const findOpenLineageTab = React.useCallback((id: string): string | undefined => {
    const prev = openTabIdsRef.current;
    if (prev.includes(id)) return id;
    const incomingBlockId = resolveTabRef.current(id)?.entry.blockId;
    if (!incomingBlockId) return undefined;
    return prev.find(
      (existingId) => resolveTabRef.current(existingId)?.entry.blockId === incomingBlockId,
    );
  }, []);

  // Sync whenever the caller selects a subagent card from the transcript; if a
  // tab for the same logical subagent (e.g. pre-resume run) is already open,
  // focus it instead of creating a duplicate tab.
  React.useEffect(() => {
    if (!taskId) return;
    const existing = findOpenLineageTab(taskId);
    if (existing) {
      setActiveTab({ kind: "task", taskId: existing });
      return;
    }
    setOpenTabIds((prev) => (prev.includes(taskId) ? prev : [...prev, taskId]));
    setActiveTab({ kind: "task", taskId });
  }, [taskId, findOpenLineageTab]);

  // Tokens for the open subagent (or all of them on Overview)
  const headerTokens = React.useMemo(() => {
    if (activeTab.kind === "task") {
      const hit = resolveTab(activeTab.taskId);
      return hit ? (getTaskTokens(hit.entry.task) ?? 0) : 0;
    }
    return allSubagents.reduce((sum, e) => sum + (getTaskTokens(e.task) ?? 0), 0);
  }, [activeTab, resolveTab, allSubagents]);

  const openTaskTab = React.useCallback(
    (id: string) => {
      const existing = findOpenLineageTab(id);
      if (existing) {
        setActiveTab({ kind: "task", taskId: existing });
        onSelectTask?.(id);
        return;
      }
      setOpenTabIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
      setActiveTab({ kind: "task", taskId: id });
      onSelectTask?.(id);
    },
    [onSelectTask, findOpenLineageTab],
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
    activeTab.kind === "task" ? resolveTab(activeTab.taskId) : null;
  const openBlockIds = new Set(
    openTabIds.flatMap((id) => {
      const hit = resolveTab(id);
      return hit ? [hit.entry.blockId] : [];
    }),
  );
  const closedSubagents = allSubagents.filter((e) => !openBlockIds.has(e.blockId));
  const isFullscreen = presentation === "fullscreen";

  const innerContent = (
    <ErrorBoundary
      resetKeys={[
        threadId,
        activeTab.kind === "task" ? activeTab.taskId : "overview",
      ]}
      title="Couldn't show this subagent"
      description="Something went wrong rendering its transcript."
    >
      {/* Two-pane tab header (omitted when embedded inside WorkspacePanel's own tab bar) */}
      {!embedded && (
        <div
          data-slot="subagent-tab-bar"
          className="relative z-10 flex h-11 shrink-0 items-center gap-1 bg-panel px-2"
        >
          {isFullscreen && (
            <IconButton
              type="button"
              onClick={onClose} label="Back to thread" size="icon-sm"
              className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground"
            >
              <ChevronLeft className="size-4" />
            </IconButton>
          )}

          <div
            role="tablist"
            aria-label="Subagent tabs"
            className="no-scrollbar flex min-w-0 flex-1 items-center gap-1 overflow-x-auto"
          >
            <Button
              type="button" variant="ghost" shape="square"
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
            </Button>

            {openTabIds.map((id) => {
              const info = resolveTab(id);
              const label = info
                ? getSubagentDisplayName(info.entry.task, info.index)
                : "Subagent";
              const status = info
                ? resolveTaskStatus(info.entry, stream)
                : "completed";
              const selected =
                activeTab.kind === "task" && activeTab.taskId === id;
              const tooltip = info ? describePaneTab(label, info.entry.task) : label;

              return (
                <div
                  key={id}
                  role="tab"
                  aria-selected={selected}
                  data-status={status}
                  className={cn(
                    "group/subtab relative flex h-7 max-w-[180px] shrink-0 items-center gap-1 rounded-md pl-2 pr-1 text-[12px] font-medium transition-colors",
                    selected
                      ? "bg-secondary text-foreground shadow-[inset_0_0_0_0.5px_var(--border-2)]"
                      : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                  )}
                >
                  <Button
                    type="button" variant="ghost" shape="square"
                    onClick={() => openTaskTab(id)}
                    title={tooltip}
                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 outline-none"
                  >
                    <SubagentStatusIndicator status={status} size={11} />
                    <span className="truncate">{label}</span>
                  </Button>
                  <IconButton
                    type="button" label={`Close ${label} tab`} size="icon-xs"
                    onClick={(e) => {
                      e.stopPropagation();
                      closeTaskTab(id);
                    }}
                    className={cn(
                      "inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary-hover hover:text-foreground",
                      selected
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/subtab:opacity-100 focus-visible:opacity-100",
                    )}
                  >
                    <X className="size-2.5" />
                  </IconButton>
                </div>
              );
            })}

            {allSubagents.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <IconButton
                      type="button" label="Open subagent tab" size="icon-xs"
                      title="Open subagent tab"
                      className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground"
                    />
                  }
                >
                  <Plus className="size-3.5" />
                </DropdownMenuTrigger>
                <DropdownMenuContent side="bottom" align="start" className="w-60">
                  {(closedSubagents.length > 0
                    ? treeSubagents.filter((node) => !openBlockIds.has(node.entry.blockId))
                    : treeSubagents
                  ).map(({ entry, depth, numberPath }) => {
                    const label = getSubagentDisplayName(
                      entry.task,
                      indexByBlockId.get(entry.blockId) ?? 0,
                    );
                    const status = resolveTaskStatus(entry, stream);
                    return (
                      <DropdownMenuItem
                        key={entry.blockId}
                        onClick={() => openTaskTab(entry.task.taskId)}
                        style={depth > 0 ? { paddingLeft: 8 + depth * 12 } : undefined}
                      >
                        <SubagentStatusIndicator status={status} />
                        <span className="truncate" title={describePaneTab(label, entry.task)}>
                          {depth > 0 ? `↳ ${numberPath} ${label}` : label}
                        </span>
                      </DropdownMenuItem>
                    );
                  })}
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
                    <IconButton
                      type="button"
                      onClick={() => setExpanded((v) => !v)} label={expanded ? "Restore pane width" : "Expand pane"} size="icon-sm"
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
      )}

      {/* Active tab content */}
        {activeTab.kind === "overview" ? (
          <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
            <div
              aria-hidden="true"
              data-slot="subagent-overview-top-fade"
              className="pointer-events-none absolute inset-x-0 top-0 z-10 h-7 bg-gradient-to-b from-panel from-15% via-panel/70 via-55% to-transparent"
            />
            <SideSheetBody className="px-0 pt-2 pb-0">
              <SubagentOverview
                threadId={threadId}
                harness={harness}
                entries={allSubagents}
                stream={stream}
                repoPRs={repoPRs}
                isCloud={isCloud}
                onOpenTask={openTaskTab}
              />
            </SideSheetBody>
          </div>
        ) : activeEntryInfo ? (
          <SubagentConversation
            // The tab id is stable; the block id changes when a synthesized entry
            // is replaced by its real task block, which would remount the pane
            key={activeTab.kind === "task" ? activeTab.taskId : activeEntryInfo.entry.blockId}
            threadId={threadId}
            harness={harness}
            activeQuestion={activeQuestion}
            entry={activeEntryInfo.entry}
            allEntries={allSubagents}
            index={activeEntryInfo.index}
            stream={stream}
            stale={activeEntryInfo.stale}
            repoPRs={repoPRs}
            isCloud={isCloud}
            onOpenTask={openTaskTab}
            onOpenDiff={onOpenDiff}
          />
        ) : (
          <SideSheetBody>
            <p className="py-10 text-center text-[13px] text-muted-foreground-2">
              This subagent isn't in the loaded thread.
            </p>
            <div className="flex justify-center">
              <Button
                type="button" variant="ghost" size="xs"
                onClick={() => setActiveTab({ kind: "overview" })}
                className="h-7 cursor-pointer rounded-md px-2.5 text-[12px] text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
              >
                Back to Overview
              </Button>
            </div>
          </SideSheetBody>
        )}
    </ErrorBoundary>
  );

  if (embedded) {
    return (
      <div
        data-slot="subagent-side-view"
        className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel pt-1.5"
      >
        {innerContent}
      </div>
    );
  }

  return (
    <SideSheet
      onClose={onClose}
      presentation={presentation}
      defaultWidth={520} label="Subagents"
      data-slot="subagent-side-view"
      className={cn(
        presentation === "docked" && expanded && "!w-[min(760px,58%)] !max-w-[58%]",
      )}
    >
      {innerContent}
    </SideSheet>
  );
}
