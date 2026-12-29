import * as React from "react";
import { ArrowRight, List, Square } from "lucide-react";
import {
  useShellStore,
  useThreadStreamStore,
  type BackgroundTask,
  type ChatBlock,
  type DiffFileSummary,
  type TaskBlock,
  type ToolCallBlock,
} from "@ton618/core";
import { Pressable,
  CollapsibleStep,
  DotGridLoader,
  EditToolView,
  StepGroupSummary,
  ThinkingLine,
  cn,
  findLiveStepGroupId,
  formatShortShellCommand,
  groupTranscriptSteps,
  useKeysAtMount,
  type ProjectedTranscriptItem,
  type StepStatus,
  type TranscriptStep,
} from "@ton618/ui";
import { ResolvedApprovalPill } from "./approval-card";
import { ResolvedPlanPill } from "./plan-tray";
import { ResolvedQuestionPill } from "./question-tray";
import { ShellStepRow } from "./shell-step-row";
import { presentToolCall } from "./tool-presentation";
import {
  describePeerToolCall,
  findTaskByRef,
  getSubagentDisplayName,
  getTaskExitCode,
  isAsyncAgentLaunchCall,
  isMonitorTask,
  isSubagentToolCall,
  isTaskActive,
  normalizeToolInput,
  stringifyToolOutput,
} from "./transcript-model";
import { useChatRoom } from "../workstreams/chat-presentation";
import { StepText } from "./step-text";
import { SubagentStepRow, subagentOfStep } from "./subagent-step-row";

export interface BlockStep extends TranscriptStep {
  block: ChatBlock;
}

function getStringField(
  obj: Record<string, unknown> | undefined,
  keys: readonly string[],
): string | undefined {
  if (!obj) return undefined;
  for (const key of keys) {
    const val = obj[key];
    if (typeof val === "string" && val.trim().length > 0) {
      return val;
    }
  }
  return undefined;
}

function extractToolSummary(block: ToolCallBlock): string | undefined {
  return getStringField(normalizeToolInput(block.input), [
    "file_path",
    "filePath",
    "path",
    "pattern",
    "query",
    "url",
    "command",
    "cmd",
    "description",
  ]);
}

export function formatCompactToolAction(block: ToolCallBlock): {
  action: string;
  detail?: string;
} {
  const isRunning = block.status === "running";
  const lower = block.toolName.toLowerCase();
  const rawSummary = extractToolSummary(block);

  if (block.category === "read") {
    if (
      lower === "ls" ||
      lower === "list_dir" ||
      lower === "list_directory" ||
      lower === "glob"
    ) {
      return { action: isRunning ? "Listing" : "Listed", detail: rawSummary };
    }
    const shortPath = rawSummary
      ? rawSummary.split("/").slice(-2).join("/")
      : undefined;
    return { action: isRunning ? "Reading" : "Read", detail: shortPath };
  }

  if (block.category === "search") {
    return {
      action: isRunning ? "Searching" : "Searched",
      detail: rawSummary ? `"${rawSummary}"` : undefined,
    };
  }

  if (block.category === "web") {
    return { action: isRunning ? "Fetching" : "Fetched", detail: rawSummary };
  }

  if (block.category === "mcp") {
    const cleanName = block.toolName
      .replace(/^mcp__(?:[^_]+__)?/i, "")
      .replace(/^mcp_/i, "");
    return {
      action: isRunning ? `Calling ${cleanName}` : cleanName,
      detail: rawSummary,
    };
  }

  if (block.category === "subagent") {
    return {
      action: isRunning ? "Running subagent" : "Ran subagent",
      detail: rawSummary,
    };
  }

  if (block.category === "shell") {
    const input = normalizeToolInput(block.input);
    const cmd =
      getStringField(input, ["command", "cmd", "script", "description"]) ??
      block.toolName;
    return {
      action: isRunning ? "Running" : "Ran",
      detail: formatShortShellCommand(cmd, 56) ?? cmd,
    };
  }

  return { action: block.toolName, detail: rawSummary };
}

function mapToolCategoryForGrouping(
  block: ToolCallBlock,
): TranscriptStep["toolCategory"] {
  switch (block.category) {
    case "edit":
      return "edit";
    case "shell":
      return "shell";
    case "mcp":
      return "mcp";
    case "subagent":
      return "subagent";
    case "search":
      return "search";
    case "web":
      return "web";
    case "other":
      return "other";
    case "read":
    default:
      // Let classifyExplorationTool distinguish file vs directory from toolName
      return undefined;
  }
}

// Blocks are immutable, so their step projection is cached by identity: settled rows then keep
// equal props and memoized rows skip re-rendering while a turn streams (TON-147).
const stepCache = new WeakMap<ChatBlock, BlockStep>();

export function toTranscriptStep(block: ChatBlock): BlockStep {
  const cached = stepCache.get(block);
  if (cached) return cached;
  const step = buildTranscriptStep(block);
  stepCache.set(block, step);
  return step;
}

function buildTranscriptStep(block: ChatBlock): BlockStep {
  switch (block.kind) {
    case "thinking":
      return {
        id: block.id,
        kind: "thinking",
        title: block.title,
        content: block.content,
        durationMs: block.durationMs,
        status: block.streaming ? "running" : "completed",
        block,
      };
    case "tool_call": {
      const status: StepStatus =
        block.status === "denied" ? "error" : block.status;
      return {
        id: block.id,
        kind: "tool_call",
        toolName: block.toolName,
        // Agent-to-agent tools stay out of "Ran N commands" groups (own line each)
        toolCategory: describePeerToolCall(block) ? "other" : mapToolCategoryForGrouping(block),
        title: extractToolSummary(block),
        content: block.error ?? stringifyToolOutput(block.output),
        status,
        block,
      };
    }
    case "task":
      if (subagentOfStep(block)) {
        return { id: block.id, kind: "tool_call", toolName: "Task", toolCategory: "subagent", title: block.task.title, status: block.task.status === "error" ? "error" : "completed", block };
      }
      // Background shells / monitors count as commands. Launching them is done,
      // so they never keep the surrounding group shimmering; the row shows live state.
      return {
        id: block.id,
        kind: "tool_call",
        toolName: "Bash",
        toolCategory: "shell",
        // A monitor's command is an internal watch script; its description reads better
        title: isMonitorTask(block.task)
          ? block.task.title || block.task.command
          : block.task.command || block.task.title,
        status: "completed",
        block,
      };
    case "text":
      return {
        id: block.id,
        kind: "text",
        content: block.content,
        status: block.streaming ? "running" : "completed",
        block,
      };
    case "diff":
      return { id: block.id, kind: "diff", status: "completed", block };
    case "plan":
      return { id: block.id, kind: "plan", title: block.title, block };
    case "approval":
      return { id: block.id, kind: "approval", title: block.toolName, block };
    case "question":
      return { id: block.id, kind: "question", block };
    case "steer":
      return {
        id: block.id,
        kind: "text",
        content: block.steerText || block.text,
        status: "completed",
        block,
      };
    case "error":
      return {
        id: block.id,
        kind: "error",
        content: block.message,
        status: "error",
        block,
      };
  }
}

export function extractEditInfo(block: ToolCallBlock): {
  filePath: string;
  diffText?: string;
  additions?: number;
  deletions?: number;
} {
  const input = normalizeToolInput(block.input);
  const filePath =
    getStringField(input, ["file_path", "filePath", "path"]) ?? "Modified file";

  if (typeof block.diff === "string") {
    return { filePath, diffText: block.diff };
  }
  if (Array.isArray(block.diff) && block.diff.length > 0) {
    const first = block.diff[0] as DiffFileSummary;
    return {
      filePath: first.path || filePath,
      diffText: first.patch,
      additions: first.additions,
      deletions: first.deletions,
    };
  }
  if (block.diff && typeof block.diff === "object" && "patch" in block.diff) {
    const d = block.diff as DiffFileSummary;
    return {
      filePath: d.path || filePath,
      diffText: d.patch,
      additions: d.additions,
      deletions: d.deletions,
    };
  }

  const oldStr =
    typeof input.old_string === "string" ? input.old_string : undefined;
  const newStr =
    typeof input.new_string === "string"
      ? input.new_string
      : typeof input.content === "string"
        ? input.content
        : undefined;

  if (oldStr !== undefined || newStr !== undefined) {
    const oldLines = oldStr ? oldStr.split("\n") : [];
    const newLines = newStr ? newStr.split("\n") : [];

    // Trim unchanged common prefix & suffix lines (keep up to 2 context lines)
    // so inline diffs stay concise and `+N −M` reflect real changed lines.
    let prefix = 0;
    const minLen = Math.min(oldLines.length, newLines.length);
    while (prefix < minLen && oldLines[prefix] === newLines[prefix]) {
      prefix += 1;
    }
    let suffix = 0;
    while (
      suffix < minLen - prefix &&
      oldLines[oldLines.length - 1 - suffix] ===
        newLines[newLines.length - 1 - suffix]
    ) {
      suffix += 1;
    }

    const ctxBefore = Math.min(2, prefix);
    const ctxAfter = Math.min(2, suffix);
    const startOld = prefix - ctxBefore;
    const endOld = oldLines.length - suffix;
    const endNew = newLines.length - suffix;

    const lines: string[] = [
      `@@ -${startOld + 1} +${startOld + 1} @@`,
    ];
    for (let i = startOld; i < prefix; i += 1) {
      lines.push(` ${oldLines[i] ?? ""}`);
    }
    for (let i = prefix; i < endOld; i += 1) {
      lines.push(`-${oldLines[i] ?? ""}`);
    }
    for (let i = prefix; i < endNew; i += 1) {
      lines.push(`+${newLines[i] ?? ""}`);
    }
    for (let i = endOld; i < endOld + ctxAfter; i += 1) {
      lines.push(` ${oldLines[i] ?? ""}`);
    }
    const additions = Math.max(0, endNew - prefix);
    const deletions = Math.max(0, endOld - prefix);
    return { filePath, diffText: lines.join("\n"), additions, deletions };
  }

  return { filePath };
}

/** Title of the task a peer tool call addresses, resolved from the thread's task blocks. */
function usePeerTargetTitle(threadId: string, ref: string | undefined): string | undefined {
  return useThreadStreamStore((state) => {
    if (!ref) return undefined;
    const stream = state.threads[threadId];
    if (!stream) return undefined;
    const blocks = stream.blockOrder
      .map((id) => stream.blocksById[id])
      .filter((b): b is ChatBlock => Boolean(b));
    const task = findTaskByRef(blocks, ref);
    return task ? getSubagentDisplayName(task, 0) : undefined;
  });
}

/**
 * SendMessage / ListAgents / TaskStop as one quiet line ("→ Sent message to
 * Fix harness"); the message text is collapsible and the raw JSON result of
 * the call is never shown.
 */
export function PeerToolStepRow({
  threadId,
  block,
}: {
  threadId: string;
  block: ToolCallBlock;
}): React.JSX.Element | null {
  const peer = describePeerToolCall(block);
  const targetTitle = usePeerTargetTitle(threadId, peer?.targetRef);
  if (!peer) return null;
  const running = block.status === "running";
  const failed = block.status === "error" || block.status === "denied";
  const target = targetTitle ?? (peer.targetRef ? peer.targetRef.slice(0, 24) : undefined);

  let action: string;
  let icon: React.ReactNode;
  switch (peer.kind) {
    case "send_message":
      action = running ? "Sending message" : failed ? "Couldn't send message" : "Sent message";
      icon = <ArrowRight className="size-3" />;
      break;
    case "list_agents":
      action = running ? "Listing agents" : "Listed agents";
      icon = <List className="size-3" />;
      break;
    case "stop_task":
      action = running ? "Stopping" : failed ? "Couldn't stop" : "Stopped";
      icon = <Square className="size-2.5" />;
      break;
    case "task_output":
      action = running ? "Checking output of" : "Checked output of";
      icon = <List className="size-3" />;
      break;
  }
  const details =
    peer.kind === "send_message"
      ? target
        ? `to ${target}`
        : undefined
      : target;

  return (
    <div data-slot="peer-tool-row" data-peer-kind={peer.kind}>
    <CollapsibleStep
      action={action}
      details={details}
      icon={icon}
      loading={running}
      tone="tertiary"
      collapsible={Boolean(peer.message || (failed && block.error))}
    >
      {(peer.message || (failed && block.error)) && (
        <div className="ml-4.5 max-h-48 overflow-auto rounded-md border-[0.5px] border-[var(--card-hairline)] bg-card px-2.5 py-1.5 text-[12px] leading-relaxed whitespace-pre-wrap break-words text-muted-foreground-1">
          {failed && block.error ? block.error : peer.message}
        </div>
      )}
    </CollapsibleStep>
    </div>
  );
}

export function CompactToolStepRow({
  block,
  threadId,
}: {
  block: ToolCallBlock;
  /** Needed to resolve SendMessage targets to subagent titles. */
  threadId?: string;
}): React.JSX.Element | null {
  if (threadId && describePeerToolCall(block)) {
    return <PeerToolStepRow threadId={threadId} block={block} />;
  }
  const presentation = presentToolCall(block);
  if (presentation?.kind === "hidden") return null;
  if (presentation?.kind === "quiet") {
    return (
      <CollapsibleStep
        action={presentation.action}
        details={presentation.detail}
        loading={block.status === "running"}
        tone="tertiary"
        collapsible={false}
      />
    );
  }
  if (block.category === "shell") {
    const input = normalizeToolInput(block.input);
    const command =
      getStringField(input, ["command", "cmd", "script", "description"]) ??
      block.toolName;
    const cwd = getStringField(input, ["cwd", "workdir"]);
    return <ShellStepRow block={block} threadId={threadId} command={command} cwd={cwd} />;
  }

  const isRunning = block.status === "running";
  const isError = block.status === "error" || block.status === "denied";
  const { action, detail } = formatCompactToolAction(block);
  // An Agent call that only launched a background subagent returns launch
  // metadata, not a result: the subagent's card shows the real outcome.
  const launchOnly =
    isSubagentToolCall(block) && (isAsyncAgentLaunchCall(block) || isLaunchMetadata(block.output));
  const outputText = block.error || (launchOnly ? "" : stringifyToolOutput(block.output));

  return (
    <CollapsibleStep
      action={action}
      details={detail}
      loading={isRunning}
      tone="tertiary"
      trailing={
        isError ? (
          <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground-2">
            <span className="size-1.5 rounded-full bg-destructive/80" />
            <span>{block.status}</span>
          </span>
        ) : undefined
      }
      collapsible={Boolean(outputText && outputText.trim())}
    >
      {outputText && (
        <pre className="max-h-56 overflow-auto rounded-lg border border-border-1 bg-section/45 px-3 py-2 font-mono text-[11.5px] leading-relaxed whitespace-pre-wrap break-words text-muted-foreground-1">
          {outputText}
        </pre>
      )}
    </CollapsibleStep>
  );
}

/** `{"status":"async_launched", …}` style launch receipts. */
function isLaunchMetadata(output: unknown): boolean {
  if (!output) return false;
  if (typeof output === "object") {
    const status = (output as { status?: unknown }).status;
    return status === "async_launched" || status === "backgrounded";
  }
  if (typeof output === "string") {
    return /"status"\s*:\s*"(?:async_launched|backgrounded)"/.test(output);
  }
  return false;
}

function backgroundTaskStatusLabel(task: BackgroundTask): string | undefined {
  const code = getTaskExitCode(task);
  switch (task.status) {
    case "completed":
      if (isMonitorTask(task)) return "Ended";
      return typeof code === "number" && code !== 0 ? `Exited ${code}` : "Exited";
    case "error":
      return typeof code === "number" ? `Failed (${code})` : "Failed";
    case "stopped":
      return "Stopped";
    case "waiting":
      return "Waiting";
    default:
      return undefined;
  }
}

/** A background shell / monitor launched by the agent; click opens the Shell tray. */
export function BackgroundTaskRow({
  threadId,
  block,
}: {
  threadId: string;
  block: TaskBlock;
}): React.JSX.Element {
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const task = block.task;
  const active = isTaskActive(task);
  const monitor = isMonitorTask(task);
  // A monitor's command is an internal watch script; its description reads better
  const command = monitor && task.title
    ? task.title
    : (formatShortShellCommand(task.command || task.title, 56) ?? task.title);
  const action = active
    ? monitor
      ? "Monitoring"
      : "Running in background"
    : monitor
      ? "Monitored"
      : "Ran in background";
  const statusLabel = backgroundTaskStatusLabel(task);

  return (
    <Pressable
      type="button"
      data-slot="background-task-row"
      data-status={task.status}
      onClick={() =>
        openRightPanel({ kind: "tasks", threadId, tab: "shell" })
      }
      className="block w-full cursor-pointer rounded-sm text-left outline-none focus-visible:[&_[data-slot=collapsible-step-action]]:text-foreground"
    >
      <CollapsibleStep
        action={action}
        details={
          <span
            className={
              monitor && task.title
                ? "text-muted-foreground-2"
                : "font-mono text-[12px] text-muted-foreground-2"
            }
          >
            {command}
          </span>
        }
        loading={active}
        tone="secondary"
        collapsible={false}
        trailing={
          active ? (
            <DotGridLoader shape="sweep_3x3" size={10} label="Running" />
          ) : statusLabel ? (
            <span
              className={
                task.status === "error"
                  ? "text-[11px] text-destructive"
                  : "text-[11px] text-muted-foreground-3"
              }
            >
              {statusLabel}
            </span>
          ) : undefined
        }
      />
    </Pressable>
  );
}

export interface TranscriptStepListProps {
  threadId: string;
  blocks: readonly ChatBlock[];
  /** Workspace cwd for shortening displayed file paths in edit rows. */
  cwd?: string;
  /** True while the owning turn is live; prevents stale running UI on settled turns. */
  turnActive?: boolean;
  /**
   * These blocks end with the turn's newest work, so a trailing step group keeps
   * its rows listed between steps. Defaults to `turnActive`.
   */
  liveTail?: boolean;
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string) => void;
}

/**
 * Renders a run of transcript blocks with collapsible step grouping. Shared by
 * the turn WorkGroup and the subagent side view. Each step has one row at a time:
 * a running command is its own "Running …" row inside its group and settles in
 * place; no other live line repeats it. Rows that appear after the list mounted
 * fade in; rows already there on first paint never animate.
 */
export function TranscriptStepList({
  threadId,
  blocks,
  cwd,
  turnActive = true,
  liveTail,
  onOpenDiff,
  onUrlClick,
  onFileClick,
}: TranscriptStepListProps): React.JSX.Element {
  // Never let a cancelled/completed turn keep shimmering "Running" or open
  // streaming thinking blocks if a terminal block update was missed.
  const effectiveBlocks = React.useMemo<readonly ChatBlock[]>(() => {
    if (turnActive) return blocks;
    let changed = false;
    const settled = blocks.map((block) => {
      if ((block.kind === "thinking" || block.kind === "text") && block.streaming) {
        changed = true;
        return { ...block, streaming: false };
      }
      if (block.kind === "tool_call" && block.status === "running") {
        changed = true;
        return { ...block, status: "completed" as const };
      }
      return block;
    });
    return changed ? settled : blocks;
  }, [blocks, turnActive]);

  // Thinking runs project as (headerless) groups too, so when a tool joins them the
  // same group grows a header instead of the thinking rows remounting.
  const projectionCacheRef = React.useRef<Map<string, ProjectedTranscriptItem<BlockStep>>>(
    new Map(),
  );
  const projected = React.useMemo<ProjectedTranscriptItem<BlockStep>[]>(() => {
    const next = groupTranscriptSteps(effectiveBlocks.map(toTranscriptStep), {
      thinkingRuns: true,
    });
    // A group whose steps are all unchanged keeps its object, so its memoized row skips
    // the re-render a delta elsewhere in the turn causes (TON-147).
    const prev = projectionCacheRef.current;
    const cache = new Map<string, ProjectedTranscriptItem<BlockStep>>();
    const stable = next.map((proj) => {
      const key = projectedKey(proj);
      const old = prev.get(key);
      const kept = old && sameProjection(old, proj) ? old : proj;
      cache.set(key, kept);
      return kept;
    });
    projectionCacheRef.current = cache;
    return stable;
  }, [effectiveBlocks]);
  const liveGroupId = findLiveStepGroupId(projected, liveTail ?? turnActive);
  const keysAtMount = useKeysAtMount(projected.map(projectedKey));

  return (
    <>
      {projected.map((proj) => {
        const key = projectedKey(proj);
        return (
          <TranscriptStepItem
            key={key}
            proj={proj}
            animateIn={!keysAtMount.has(key)}
            live={proj.kind === "tool_group" && proj.id === liveGroupId}
            threadId={threadId}
            cwd={cwd}
            turnActive={turnActive}
            onOpenDiff={onOpenDiff}
            onUrlClick={onUrlClick}
            onFileClick={onFileClick}
          />
        );
      })}
    </>
  );
}

function sameProjection(
  a: ProjectedTranscriptItem<BlockStep>,
  b: ProjectedTranscriptItem<BlockStep>,
): boolean {
  if (a.kind === "item" || b.kind === "item") {
    return a.kind === "item" && b.kind === "item" && a.item === b.item;
  }
  if (a.items.length !== b.items.length || a.label !== b.label) return false;
  for (let i = 0; i < a.items.length; i += 1) if (a.items[i] !== b.items[i]) return false;
  return true;
}

interface StepRowContext {
  threadId: string;
  cwd?: string;
  turnActive: boolean;
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string) => void;
}

/** One projected item (a step group or a lone block), memoized on its projection. */
const TranscriptStepItem = React.memo(function TranscriptStepItem({
  proj,
  animateIn,
  live,
  ...ctx
}: StepRowContext & {
  proj: ProjectedTranscriptItem<BlockStep>;
  animateIn: boolean;
  live: boolean;
}): React.JSX.Element {
  const { threadId, cwd, turnActive, onOpenDiff, onUrlClick, onFileClick } = ctx;
  return (
    <div data-slot="transcript-step-item" className={cn(animateIn && "sd-block-in")}>
      {proj.kind === "tool_group" ? (
        // A lone command or a thinking-only run renders as its bare rows; the group
        // keeps its identity as it grows, so nothing remounts when a step joins
        <StepGroupSummary
          group={proj}
          live={live}
          renderStep={(step) => (
            <GroupStepRow
              block={step.block}
              title={step.title}
              toolName={step.toolName}
              status={step.status}
              threadId={threadId}
              turnActive={turnActive}
            />
          )}
        />
      ) : (
        <StandaloneStepRow
          block={proj.item.block}
          threadId={threadId}
          cwd={cwd}
          turnActive={turnActive}
          onOpenDiff={onOpenDiff}
          onUrlClick={onUrlClick}
          onFileClick={onFileClick}
        />
      )}
    </div>
  );
});

/** A step row inside a group, memoized on its block so a growing group re-renders one row. */
const GroupStepRow = React.memo(function GroupStepRow({
  block,
  title,
  toolName,
  status,
  threadId,
  turnActive,
}: {
  block: ChatBlock;
  title?: string;
  toolName?: string;
  status?: StepStatus;
  threadId: string;
  turnActive: boolean;
}): React.JSX.Element {
  const inChat = useChatRoom() !== null;
  const subagent = inChat ? subagentOfStep(block) : undefined;
  if (subagent) return <SubagentStepRow threadId={threadId} task={subagent} />;
  if (block.kind === "thinking") {
    return (
      <ThinkingLine
        content={block.content}
        loading={turnActive && Boolean(block.streaming)}
        durationMs={block.durationMs}
      />
    );
  }
  if (block.kind === "tool_call") {
    return <CompactToolStepRow block={block} threadId={threadId} />;
  }
  if (block.kind === "task") {
    return <BackgroundTaskRow threadId={threadId} block={block} />;
  }
  return (
    <CollapsibleStep
      action={toolName ?? "Step"}
      details={title}
      loading={turnActive && (status === "running" || status === "pending")}
      tone="tertiary"
      collapsible={false}
    />
  );
});

const StandaloneStepRow = React.memo(function StandaloneStepRow({
  block,
  threadId,
  cwd,
  turnActive,
  onOpenDiff,
  onUrlClick,
  onFileClick,
}: StepRowContext & { block: ChatBlock }): React.JSX.Element | null {
  switch (block.kind) {
    case "thinking":
      return (
        <ThinkingLine
          content={block.content}
          loading={turnActive && Boolean(block.streaming)}
          durationMs={block.durationMs}
        />
      );
    case "text":
      return <StepText block={block} live={turnActive} onUrlClick={onUrlClick} onFileClick={onFileClick} />;
    case "tool_call": {
      if (block.category === "edit") {
        return <EditStepRow block={block} cwd={cwd} turnActive={turnActive} onOpenDiff={onOpenDiff} />;
      }
      return <CompactToolStepRow block={block} threadId={threadId} />;
    }
    case "task":
      return <BackgroundTaskRow threadId={threadId} block={block} />;
    case "plan":
      return <ResolvedPlanPill block={block} />;
    case "question":
      return <ResolvedQuestionPill block={block} />;
    case "approval":
      return <ResolvedApprovalPill block={block} />;
    case "error":
      return <p className="text-[12.5px] leading-relaxed text-destructive">{block.message}</p>;
    default:
      return null;
  }
});

function EditStepRow({
  block,
  cwd,
  turnActive,
  onOpenDiff,
}: {
  block: ToolCallBlock;
  cwd?: string;
  turnActive: boolean;
  onOpenDiff?: (filePath?: string) => void;
}): React.JSX.Element {
  const info = React.useMemo(() => extractEditInfo(block), [block]);
  const openDiff = React.useCallback((p: string) => onOpenDiff?.(p), [onOpenDiff]);
  return (
    <EditToolView
      filePath={info.filePath}
      cwd={cwd}
      diff={info.diffText}
      additions={info.additions}
      deletions={info.deletions}
      isStreaming={turnActive && block.status === "running"}
      onFileClick={openDiff}
    />
  );
}

function projectedKey(proj: ProjectedTranscriptItem<BlockStep>): string {
  return proj.kind === "tool_group" ? proj.id : proj.item.id;
}
