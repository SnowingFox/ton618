import * as React from "react";
import { ArrowDown, ChevronDown, CornerDownRight, XCircle } from "lucide-react";
import {
  usePlatform,
  useResumeTask,
  type PullRequestInfo,
  type QuestionBlock,
  type ThreadStreamState,
} from "@ton618/core";
import {
  DurationRoll,
  MarkerDivider,
  Pressable,
  SideSheetBody,
  TextShimmer,
  cn,
  toast,
  useKeysAtMount,
  useTaskElapsed,
} from "@ton618/ui";
import { getHarnessLabel } from "../common/format";
import {
  extractPullRequestRefsFromTask,
  resolvePullRequestRefs,
} from "../git/pr-refs";
import { QuestionTray } from "./question-tray";
import {
  SubagentMessageBubble,
  SubagentPromptCard,
  SubagentResultCard,
} from "./subagent-conversation-cards";
import { SubagentConversationHeader } from "./subagent-conversation-header";
import { SubagentChildRow, subagentActivityText, useLiveClock } from "./subagent-group";
import {
  buildChildrenByParentMap,
  formatDayTimestamp,
  formatShortTime,
  resolveTaskStatus,
  useStopSubagent,
} from "./subagent-pane-overview";
import {
  buildSubagentTimeline,
  collectSubagentMessages,
  entryToTaskBlock,
  findStepChildEntry,
  getHiddenTimelineCount,
  getLiveStepRunKey,
  getStepCallId,
  getSubagentChildren,
  getSubagentPaneActions,
} from "./subagent-view-model";
import { useThreadReadOnly } from "./thread-read-only";
import {
  computeSubagentStats,
  describeSubagentPaneStatus,
  getSubagentDisplayName,
  getTaskDurationMs,
  getTaskModel,
  getTaskPrompt,
  getTaskResultText,
  isAsyncAgentLaunchCall,
  parseTimeMs,
  taskStepsToBlocks,
  type ThreadTaskEntry,
} from "./transcript-model";
import { TranscriptStepList } from "./transcript-steps";

/** Conversation view for a single subagent tab. */
export function SubagentConversation({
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
  const [earlierExpanded, setEarlierExpanded] = React.useState(false);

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
      <SubagentConversationHeader
        name={name}
        task={task}
        status={status}
        isCloud={isCloud}
        readOnly={readOnly}
        canStop={actions.canStop}
        stopPending={stopPending}
        onStop={() => stop(task.taskId)}
        canResume={actions.canResume}
        resumePending={resumeTask.isPending}
        onResume={handleResume}
        liveStatus={liveStatus}
        interrupted={interrupted}
        elapsedMs={elapsedMs}
        stats={stats}
        harnessLabel={harnessLabel}
        resolvedModel={resolvedModel}
        subagentPRs={subagentPRs}
        stale={stale}
      />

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
            {prompt && <SubagentPromptCard prompt={prompt} shortTime={shortTime} />}

            {(elapsedMs !== undefined || timeline.length > 0 || running) && (
              <MarkerDivider label={workedLabel} live={running} />
            )}

            {hiddenCount > 0 && (
              <Pressable
                type="button"
                onClick={() => setEarlierExpanded(true)}
                className="inline-flex h-6 w-fit cursor-pointer items-center gap-1 rounded-md px-1.5 text-[12px] text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
              >
                <ChevronDown className="size-3" />
                <span className="tabular-nums">
                  Show {hiddenCount} earlier {hiddenCount === 1 ? "item" : "items"}
                </span>
              </Pressable>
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
                  <div
                    key={item.key}
                    data-slot="subagent-step-child"
                    className={cn("-mx-1", enter)}
                  >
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
              <SubagentResultCard
                finalResponse={finalResponse}
                completedAt={task.completedAt}
                animateRiseIn={watchedLiveRef.current}
                onUrlClick={handleUrlClick}
                onFileClick={(path) => onOpenDiff?.(path)}
              />
            )}

            {interrupted && (
              <p className="rounded-lg border-[0.5px] border-border-1 bg-card px-3 py-2 text-[12.5px] text-muted-foreground-1">
                Interrupted when the session restarted.
                {actions.canResume ? " Resume continues it where it stopped." : ""}
              </p>
            )}

            {!running &&
              timeline.length === 0 &&
              !finalResponse &&
              !task.error &&
              !interrupted && (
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
      </div>

      {/* Floating "↓ Scroll to end" pill */}
      <div
        className={cn(
          "pointer-events-none absolute inset-x-0 bottom-3 z-10 flex justify-center transition-opacity duration-150",
          showScrollEnd ? "opacity-100" : "opacity-0",
        )}
      >
        <Pressable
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
        </Pressable>
      </div>
    </div>
  );
}
