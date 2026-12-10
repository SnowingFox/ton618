/**
 * Pure transcript projection helpers for the thread page: background-task
 * (subagent / shell / monitor) partitioning and de-duplication, task step
 * adaptation for the subagent side view, live-activity derivation for the
 * WorkGroup, and small formatting helpers. No React in here — unit tested in
 * `transcript-model.test.ts`.
 */
import {
  inferToolCategory,
  type BackgroundTask,
  type BackgroundTaskStatus,
  type ChatBlock,
  type DiffBlock,
  type ErrorBlock,
  type SteerBlock,
  type TaskBlock,
  type TextBlock,
  type ThreadStreamState,
  type ToolCallBlock,
  type ToolCallStatus,
  type ToolCategory,
} from "@ton618/core";
import { formatShortShellCommand } from "@ton618/ui/components/glass/step-grouping";

/** Mirrors `WorkGroupActivity` from @ton618/ui (kept structural to stay React-free). */
export interface LiveActivity {
  kind: "thinking" | "tool" | "waiting" | "planning";
  label: string;
  startedAtMs?: number;
}

export type TaskFamily = "subagent" | "shell";

const SUBAGENT_TOOL_NAMES = new Set(["agent", "task", "subagent", "dispatch"]);
const GENERIC_SUBAGENT_TITLES = new Set([
  "",
  "subagent",
  "agent",
  "task",
  "background task",
  "new subagent",
]);

function str(value: unknown): string | undefined {
  return typeof value === "string" && value.trim().length > 0
    ? value.trim()
    : undefined;
}

export function getTaskKind(task: BackgroundTask): string {
  return String(task.kind ?? "").toLowerCase();
}

/** Subagents vs everything that runs a process (shell, monitor, workflow…). */
export function getTaskFamily(task: BackgroundTask): TaskFamily {
  const kind = getTaskKind(task);
  return kind === "subagent" || kind === "agent" ? "subagent" : "shell";
}

export function isMonitorTask(task: BackgroundTask): boolean {
  return getTaskKind(task) === "monitor";
}

export function isTaskActive(task: BackgroundTask): boolean {
  return task.status === "running" || task.status === "waiting";
}

// Claude Code's own task ids are short (`a774c3536c7458e19`, `b1duag6iw`);
// tool call ids carry a provider prefix or are long.
const TOOL_CALL_ID_RE = /^(?:toolu_|call_|chatcmpl-|tool_|fc_|functions\.)/i;

/** Heuristic: does this id look like a tool call id rather than a native task id? */
export function looksLikeToolCallId(id: string | undefined): boolean {
  if (!id) return false;
  return TOOL_CALL_ID_RE.test(id) || id.length >= 24;
}

/**
 * The server sends `callId` on tasks even though the TS type predates it. Live
 * stream events don't carry it into the store, but there the task id of a
 * call-keyed task is the call id itself.
 */
export function getTaskCallId(task: BackgroundTask): string | undefined {
  const explicit = str((task as unknown as { callId?: unknown }).callId);
  if (explicit) return explicit;
  return looksLikeToolCallId(task.taskId) ? task.taskId : undefined;
}

/**
 * Tool inputs sometimes arrive as `{ _partialInput: "<json>" }` when the stream
 * ended before the input JSON was finalized; recover what we can.
 */
export function normalizeToolInput(
  input: Record<string, unknown> | undefined,
): Record<string, unknown> {
  if (!input || typeof input !== "object") return {};
  const partial = input._partialInput;
  if (typeof partial !== "string") return input;
  try {
    const parsed: unknown = JSON.parse(partial);
    if (parsed && typeof parsed === "object") {
      return { ...(parsed as Record<string, unknown>) };
    }
  } catch {
    // fall through to regex salvage of a truncated object
  }
  const salvaged: Record<string, unknown> = {};
  for (const key of ["description", "subagent_type", "model", "prompt", "command"]) {
    const match = new RegExp(`"${key}"\\s*:\\s*"((?:[^"\\\\]|\\\\.)*)"`).exec(partial);
    if (match?.[1] !== undefined) {
      try {
        salvaged[key] = JSON.parse(`"${match[1]}"`);
      } catch {
        salvaged[key] = match[1];
      }
    }
  }
  return salvaged;
}

export function isSubagentToolCall(block: ToolCallBlock): boolean {
  return (
    block.category === "subagent" ||
    SUBAGENT_TOOL_NAMES.has(block.toolName.trim().toLowerCase())
  );
}

export function stringifyToolOutput(output: unknown): string {
  if (output === undefined || output === null) return "";
  if (typeof output === "string") return output;
  if (Array.isArray(output)) {
    const texts = output
      .map((item) =>
        item && typeof item === "object" && typeof (item as { text?: unknown }).text === "string"
          ? (item as { text: string }).text
          : typeof item === "string"
            ? item
            : "",
      )
      .filter(Boolean);
    if (texts.length > 0) return texts.join("\n");
  }
  if (typeof output === "object") {
    const rec = output as Record<string, unknown>;
    if (typeof rec.stdout === "string" || typeof rec.stderr === "string") {
      const parts = [rec.stdout, rec.stderr].filter(
        (v): v is string => typeof v === "string" && v.length > 0,
      );
      if (parts.length > 0) return parts.join("\n");
    }
    for (const key of ["output", "content", "text", "result"]) {
      if (typeof rec[key] === "string") return rec[key] as string;
    }
    try {
      return JSON.stringify(output, null, 2);
    } catch {
      return String(output);
    }
  }
  return String(output);
}

export function toolStatusToTaskStatus(
  status: ToolCallStatus,
): BackgroundTaskStatus {
  switch (status) {
    case "running":
      return "running";
    case "completed":
      return "completed";
    case "cancelled":
      return "stopped";
    case "error":
    case "denied":
    default:
      return "error";
  }
}

function durationBetween(
  startedAt: string | undefined,
  completedAt: string | undefined,
): number | undefined {
  if (!startedAt || !completedAt) return undefined;
  const start = Date.parse(startedAt);
  const end = Date.parse(completedAt);
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return undefined;
  return end - start;
}

/**
 * Legacy transcripts (or harnesses without task events) only have the Agent/Task
 * tool call. Project it into a TaskBlock so every subagent renders the same way.
 */
const ASYNC_AGENT_LAUNCH_RE = /^\s*async agent launched\b/i;

/** True when an Agent/Task tool call only launched a background subagent. */
export function isAsyncAgentLaunch(
  input: Record<string, unknown>,
  output: string | undefined,
): boolean {
  if (output && ASYNC_AGENT_LAUNCH_RE.test(output)) return true;
  return input.run_in_background === true && !output?.trim();
}

/** Same check for a raw Agent/Task tool call block. */
export function isAsyncAgentLaunchCall(block: ToolCallBlock | undefined): boolean {
  if (!block) return false;
  return isAsyncAgentLaunch(
    normalizeToolInput(block.input),
    stringifyToolOutput(block.output),
  );
}

export function synthesizeSubagentTask(block: ToolCallBlock): TaskBlock {
  const input = normalizeToolInput(block.input);
  const prompt = str(input.prompt) ?? str(input.instruction) ?? str(input.message);
  const title =
    str(input.description) ??
    str(input.title) ??
    str(input.name) ??
    (prompt ? prompt.replace(/\s+/g, " ").slice(0, 80) : undefined) ??
    "Subagent";
  const status = toolStatusToTaskStatus(block.status);
  const rawOutput = stringifyToolOutput(block.output);
  // A background (async) Agent call returns launch metadata immediately; that
  // text is not the subagent's result and its ~1s tool duration is not the
  // subagent's runtime, so neither is shown.
  const asyncLaunch = isAsyncAgentLaunch(input, rawOutput);
  const task: BackgroundTask = {
    taskId: block.callId,
    kind: "subagent",
    title,
    role: str(input.subagent_type) ?? str(input.role) ?? str(input.agent_type),
    model: str(input.model),
    status,
    output: asyncLaunch ? undefined : rawOutput || undefined,
    error: block.error,
    startedAt: block.startedAt,
    completedAt: asyncLaunch ? undefined : block.completedAt,
    durationMs: asyncLaunch
      ? undefined
      : durationBetween(block.startedAt, block.completedAt),
  };
  return {
    kind: "task",
    id: `synth-${block.id}`,
    turnId: block.turnId,
    seq: block.seq,
    createdAt: block.createdAt,
    updatedAt: block.updatedAt,
    task,
  };
}

// ---------------------------------------------------------------------------
// Stale "running" tasks
// ---------------------------------------------------------------------------

/**
 * Background shells may outlive their turn, so a "running" one in a finished
 * turn stays live only this long after its last event.
 */
export const SHELL_STALE_AFTER_MS = 10 * 60_000;

export interface TaskSettleContext {
  /** The owning turn is still running. */
  turnActive: boolean;
  turnStatus?: string;
  nowMs?: number;
}

/**
 * A task whose terminal event never arrived must not shimmer forever: once its
 * turn has ended, a subagent is finished (completed turn) or stopped, and a
 * background shell is too unless it reported something recently.
 */
export function getSettledTaskStatus(
  task: BackgroundTask,
  lastEventMs: number | undefined,
  ctx: TaskSettleContext,
): BackgroundTaskStatus {
  if (!isTaskActive(task) || ctx.turnActive) return task.status;
  // Unknown or still-running turn: nothing to settle against
  if (!ctx.turnStatus || ctx.turnStatus === "running" || ctx.turnStatus === "queued") {
    return task.status;
  }
  if (getTaskFamily(task) === "shell" && lastEventMs !== undefined) {
    const now = ctx.nowMs ?? Date.now();
    if (now - lastEventMs < SHELL_STALE_AFTER_MS) return task.status;
  }
  return ctx.turnStatus === "completed" ? "completed" : "stopped";
}

export function settleTaskBlock(block: TaskBlock, ctx: TaskSettleContext): TaskBlock {
  const lastEventMs = parseTimeMs(block.updatedAt) ?? parseTimeMs(block.task.startedAt);
  const status = getSettledTaskStatus(block.task, lastEventMs, ctx);
  if (status === block.task.status) return block;
  return { ...block, task: { ...block.task, status, liveActivity: undefined } };
}

// ---------------------------------------------------------------------------
// Native task ids & shadow records
// ---------------------------------------------------------------------------
//
// Claude Code reports every background job twice: once keyed by the launching
// tool call (`callId`, carries role/steps/command/summary) and once keyed by its
// own task id from the SDK `task_started` system message (title only, and its
// terminal event often never arrives, so it stays "running" forever). The tool
// result names the native id ("agentId: a774…", "running in background with ID:
// b1du…", "Monitor started (task b4md…"), which is how the two are joined. Jobs
// a subagent starts also surface as top-level tasks; their launching tool call
// lives in that subagent's steps.

const NATIVE_TASK_ID_PATTERNS: readonly RegExp[] = [
  /\bagentId:\s*([A-Za-z0-9_-]{4,})/g,
  /running in background with ID:\s*([A-Za-z0-9_-]{4,})/gi,
  /\bMonitor started \(task\s+([A-Za-z0-9_-]{4,})/gi,
];

/** Native task ids announced in a launching tool call's result text. */
export function extractNativeTaskIds(text: string | undefined): string[] {
  if (!text) return [];
  const ids: string[] = [];
  for (const pattern of NATIVE_TASK_ID_PATTERNS) {
    pattern.lastIndex = 0;
    for (const match of text.matchAll(pattern)) {
      const id = match[1];
      if (id && !ids.includes(id)) ids.push(id);
    }
  }
  return ids;
}

function normalizeTitle(title: string | undefined): string {
  return (title ?? "").replace(/[.…]+$/u, "").replace(/\s+/g, " ").trim().toLowerCase();
}

function titlesMatch(a: string | undefined, b: string | undefined): boolean {
  const left = normalizeTitle(a);
  const right = normalizeTitle(b);
  if (!left || !right) return false;
  if (left === right) return true;
  // Titles are sometimes truncated on one side
  const shorter = left.length < right.length ? left : right;
  const longer = shorter === left ? right : left;
  return shorter.length >= 24 && longer.startsWith(shorter);
}

function taskOutputText(task: BackgroundTask): string {
  return stringifyToolOutput((task as unknown as { output?: unknown }).output);
}

export interface TaskBlockResolution {
  /** Native duplicate task block id → the callId-keyed block it shadows. */
  shadowOf: Map<string, string>;
  /** Task block id → subagent task block id that launched it. */
  nestedIn: Map<string, string>;
  /** Nested task blocks that are a subagent's foreground command, not a background job. */
  nestedForeground: Set<string>;
  /** Tool call ids already represented by a task block. */
  coveredCallIds: Set<string>;
}

/**
 * Join the two records Claude Code emits per background job and find jobs
 * started inside subagents. Pure; safe to call on one turn or a whole thread.
 */
export function resolveTaskBlocks(
  blocks: Iterable<ChatBlock>,
): TaskBlockResolution {
  const tasks: TaskBlock[] = [];
  const toolCalls: ToolCallBlock[] = [];
  for (const block of blocks) {
    if (block.kind === "task") tasks.push(block);
    else if (block.kind === "tool_call") toolCalls.push(block);
  }

  const byTaskId = new Map<string, TaskBlock>();
  for (const block of tasks) byTaskId.set(block.task.taskId, block);

  const shadowOf = new Map<string, string>();
  const nestedIn = new Map<string, string>();
  const nestedForeground = new Set<string>();
  const coveredCallIds = new Set<string>();

  // 1. Exact join through the native id named in the launching tool result.
  const claimed = new Set<string>();
  for (const block of tasks) {
    const callId = getTaskCallId(block.task);
    if (!callId) continue;
    coveredCallIds.add(callId);
    for (const nativeId of extractNativeTaskIds(taskOutputText(block.task))) {
      const native = byTaskId.get(nativeId);
      if (native && native.id !== block.id && !getTaskCallId(native.task)) {
        shadowOf.set(native.id, block.id);
        claimed.add(block.id);
      }
    }
  }
  // A bare tool call (no task block of its own) that launched a native task.
  for (const call of toolCalls) {
    for (const nativeId of extractNativeTaskIds(stringifyToolOutput(call.output))) {
      if (byTaskId.has(nativeId)) coveredCallIds.add(call.callId);
    }
  }

  // 2. Jobs launched from inside a subagent (matched through its steps).
  for (const block of tasks) {
    if (getTaskFamily(block.task) !== "subagent") continue;
    for (const step of block.task.steps ?? []) {
      if (!step || step.kind !== "tool_call") continue;
      const raw = step as unknown as { callId?: unknown; input?: unknown };
      const stepCallId = str(raw.callId) ?? step.id;
      const stepInput =
        raw.input && typeof raw.input === "object"
          ? normalizeToolInput(raw.input as Record<string, unknown>)
          : {};
      const backgrounded = stepInput.run_in_background === true;
      const nativeIds = extractNativeTaskIds(stringifyToolOutput(step.output));
      for (const candidate of tasks) {
        if (candidate.id === block.id) continue;
        const candidateCallId = getTaskCallId(candidate.task);
        const byCall =
          candidate.task.taskId === stepCallId || candidateCallId === stepCallId;
        const byNative = nativeIds.includes(candidate.task.taskId);
        if (!byCall && !byNative) continue;
        nestedIn.set(candidate.id, block.id);
        if (byCall && !backgrounded && !isMonitorTask(candidate.task)) {
          nestedForeground.add(candidate.id);
        }
      }
    }
  }

  // 3. Fallback while the tool result hasn't landed yet: same turn, same
  //    family, same title as a not-yet-joined callId-keyed task.
  for (const native of tasks) {
    if (getTaskCallId(native.task) || shadowOf.has(native.id)) continue;
    const family = getTaskFamily(native.task);
    const owner = tasks.find(
      (candidate) =>
        candidate.id !== native.id &&
        candidate.turnId === native.turnId &&
        Boolean(getTaskCallId(candidate.task)) &&
        !claimed.has(candidate.id) &&
        getTaskFamily(candidate.task) === family &&
        titlesMatch(candidate.task.title, native.task.title),
    );
    if (owner) {
      shadowOf.set(native.id, owner.id);
      claimed.add(owner.id);
    }
  }

  // Shadows of nested jobs are nested too.
  for (const [shadowId, ownerId] of shadowOf) {
    const parent = nestedIn.get(ownerId);
    if (parent) nestedIn.set(shadowId, parent);
  }

  return { shadowOf, nestedIn, nestedForeground, coveredCallIds };
}

export interface SubagentReport {
  /** The subagent's own final message, without the harness frame. */
  report: string;
  tokens?: number;
  toolUses?: number;
  durationMs?: number;
}

const HANDBACK_RE = /^\s*\[Subagent hand-back\]/i;
const REPORT_FOLLOWS_RE = /The report follows:[^\S\n]*\n/i;
const AGENT_TRAILER_RE = /^agentId:\s/m;
const USAGE_BLOCK_RE = /<usage>([\s\S]*?)<\/usage>/i;

function usageNumber(usage: string, key: string): number | undefined {
  const match = new RegExp(`${key}:\\s*(\\d+)`, "i").exec(usage);
  return match?.[1] !== undefined ? Number(match[1]) : undefined;
}

/**
 * Claude Code wraps a finished subagent's result in a hand-back frame:
 * "[Subagent hand-back] … The report follows:\n  <indented report>\nagentId: …
 * <usage>subagent_tokens: N …</usage>". Returns the report and usage, or
 * undefined when the text isn't a subagent result.
 */
export function parseSubagentReport(text: string | undefined): SubagentReport | undefined {
  if (!text) return undefined;
  const framed = HANDBACK_RE.test(text);
  const hasTrailer = AGENT_TRAILER_RE.test(text) || USAGE_BLOCK_RE.test(text);
  if (!framed && !hasTrailer) return undefined;
  if (ASYNC_AGENT_LAUNCH_RE.test(text)) return undefined;

  let body = text;
  if (framed) {
    const follows = REPORT_FOLLOWS_RE.exec(body);
    body = follows ? body.slice(follows.index + follows[0].length) : "";
  }
  const usageMatch = USAGE_BLOCK_RE.exec(body);
  const usage = usageMatch?.[1] ?? "";
  const trailerAt = body.search(AGENT_TRAILER_RE);
  if (trailerAt >= 0) body = body.slice(0, trailerAt);
  body = body.replace(USAGE_BLOCK_RE, "");
  if (framed) {
    body = body
      .split("\n")
      .map((line) => line.replace(/^ {2}/, ""))
      .join("\n");
  }
  return {
    report: body.trim(),
    tokens: usageNumber(usage, "subagent_tokens") ?? usageNumber(usage, "total_tokens"),
    toolUses: usageNumber(usage, "tool_uses"),
    durationMs: usageNumber(usage, "duration_ms"),
  };
}

/**
 * The text to show as a task's result: a subagent's report without the
 * harness frame, or — when the launching tool call only returned launch
 * metadata — the `summary` that arrives later.
 */
export function getTaskResultText(task: BackgroundTask): string | undefined {
  const output = taskOutputText(task).trim();
  const summary = str((task as unknown as { summary?: unknown }).summary);
  const report = parseSubagentReport(output) ?? parseSubagentReport(summary);
  if (report) return report.report || undefined;
  if (!output || ASYNC_AGENT_LAUNCH_RE.test(output) || LAUNCH_METADATA_RE.test(output)) {
    return summary;
  }
  return output;
}

function collectTaskKeys(blocks: Iterable<ChatBlock>): Set<string> {
  const keys = new Set<string>();
  for (const block of blocks) {
    if (block.kind !== "task") continue;
    if (block.task.taskId) keys.add(block.task.taskId);
    const callId = getTaskCallId(block.task);
    if (callId) keys.add(callId);
  }
  return keys;
}

export interface TurnBlockPartition {
  /** Turn blocks minus subagent tasks and tool calls superseded by task blocks. */
  blocks: ChatBlock[];
  /** Subagent tasks in spawn order (task blocks win over their Agent tool call). */
  subagentTasks: TaskBlock[];
  /** Agent/Task tool call per subagent task id (carries the prompt). */
  subagentToolCalls: Record<string, ToolCallBlock>;
}

/**
 * One chronological slice of a turn bounded by mid-turn `steer` blocks.
 * When a user steers mid-turn, work prior to the steer settles above the steer
 * bubble, and work triggered by the steer renders live below it.
 */
export interface TurnSegment {
  id: string;
  blocks: ChatBlock[];
  workBlocks: ChatBlock[];
  finalTextBlock: TextBlock | null;
  pureTextBlocks: TextBlock[];
  endDiffBlocks: DiffBlock[];
  errorBlocks: ErrorBlock[];
  subagentTasks: TaskBlock[];
  hasWork: boolean;
  /** The steer block that ended this segment (undefined on the trailing segment). */
  steerAfter?: SteerBlock;
  startedAtMs?: number;
  endedAtMs?: number;
  durationMs?: number;
}

function finalizeTurnSegment(
  id: string,
  rawBlocks: ChatBlock[],
  subagentTasks: TaskBlock[],
  steerAfter: SteerBlock | undefined,
  startedAtMs: number | undefined,
  endedAtMs: number | undefined,
): TurnSegment {
  const diffs: DiffBlock[] = [];
  const errors: ErrorBlock[] = [];
  const content: ChatBlock[] = [];

  for (const block of rawBlocks) {
    if (block.kind === "diff") {
      diffs.push(block);
      continue;
    }
    if (block.kind === "error") {
      errors.push(block);
      continue;
    }
    // Pending interactive blocks render in floating dock trays above Composer
    if (
      (block.kind === "plan" && block.status === "proposed") ||
      (block.kind === "question" && block.status === "pending") ||
      (block.kind === "approval" && block.status === "pending")
    ) {
      continue;
    }
    content.push(block);
  }

  const durationMs =
    startedAtMs !== undefined && endedAtMs !== undefined && endedAtMs >= startedAtMs
      ? endedAtMs - startedAtMs
      : undefined;

  const workExists =
    content.some((b) => b.kind !== "text") || subagentTasks.length > 0;

  if (!workExists) {
    return {
      id,
      blocks: rawBlocks,
      workBlocks: [],
      finalTextBlock: null,
      pureTextBlocks: content.filter((b): b is TextBlock => b.kind === "text"),
      endDiffBlocks: diffs,
      errorBlocks: errors,
      subagentTasks,
      hasWork: false,
      steerAfter,
      startedAtMs,
      endedAtMs,
      durationMs,
    };
  }

  const last = content[content.length - 1];
  if (last && last.kind === "text") {
    return {
      id,
      blocks: rawBlocks,
      workBlocks: content.slice(0, -1),
      finalTextBlock: last,
      pureTextBlocks: [],
      endDiffBlocks: diffs,
      errorBlocks: errors,
      subagentTasks,
      hasWork: true,
      steerAfter,
      startedAtMs,
      endedAtMs,
      durationMs,
    };
  }

  return {
    id,
    blocks: rawBlocks,
    workBlocks: content,
    finalTextBlock: null,
    pureTextBlocks: [],
    endDiffBlocks: diffs,
    errorBlocks: errors,
    subagentTasks,
    hasWork: true,
    steerAfter,
    startedAtMs,
    endedAtMs,
    durationMs,
  };
}

/**
 * Split a partitioned turn chronologically at `steer` blocks so each phase of
 * work renders in true time order relative to the user's mid-turn steer bubbles.
 */
export function splitTurnIntoSegments(
  partition: TurnBlockPartition,
  turnStartedAtMs?: number,
  turnEndedAtMs?: number,
): TurnSegment[] {
  const segments: TurnSegment[] = [];
  let currentBlocks: ChatBlock[] = [];
  let segStartMs = turnStartedAtMs;
  let subagentCursor = 0;

  for (const block of partition.blocks) {
    if (block.kind === "steer") {
      const segSubagents: TaskBlock[] = [];
      while (
        subagentCursor < partition.subagentTasks.length &&
        partition.subagentTasks[subagentCursor]!.seq < block.seq
      ) {
        segSubagents.push(partition.subagentTasks[subagentCursor]!);
        subagentCursor += 1;
      }
      const steerMs = parseTimeMs(block.createdAt) ?? parseTimeMs(block.updatedAt);
      segments.push(
        finalizeTurnSegment(
          `seg-${segments.length}`,
          currentBlocks,
          segSubagents,
          block,
          segStartMs,
          steerMs,
        ),
      );
      currentBlocks = [];
      segStartMs = steerMs ?? segStartMs;
      continue;
    }
    currentBlocks.push(block);
  }

  const trailingSubagents = partition.subagentTasks.slice(subagentCursor);
  segments.push(
    finalizeTurnSegment(
      `seg-${segments.length}`,
      currentBlocks,
      trailingSubagents,
      undefined,
      segStartMs,
      turnEndedAtMs,
    ),
  );

  return segments;
}

/**
 * De-duplicate background work for one turn: a subagent or background shell that
 * appears both as a tool_call and a task block is shown once — the task block wins.
 * Orphan Agent/Task tool calls become synthesized subagent tasks.
 */
export function partitionTurnBlocks(
  blocks: readonly ChatBlock[],
  settle?: TaskSettleContext,
): TurnBlockPartition {
  const taskKeys = collectTaskKeys(blocks);
  const { shadowOf, nestedIn, coveredCallIds } = resolveTaskBlocks(blocks);
  const out: ChatBlock[] = [];
  const subagentTasks: TaskBlock[] = [];
  const subagentToolCalls: Record<string, ToolCallBlock> = {};

  for (const raw of blocks) {
    if (raw.kind === "task") {
      // Native duplicates and jobs a subagent started (shown in its side view)
      if (shadowOf.has(raw.id) || nestedIn.has(raw.id)) continue;
      const block = settle ? settleTaskBlock(raw, settle) : raw;
      if (getTaskFamily(block.task) === "subagent") {
        subagentTasks.push(block);
      } else {
        out.push(block);
      }
      continue;
    }
    const block = raw;
    if (block.kind === "tool_call") {
      if (taskKeys.has(block.callId) || coveredCallIds.has(block.callId)) {
        if (isSubagentToolCall(block)) subagentToolCalls[block.callId] = block;
        continue;
      }
      if (isSubagentToolCall(block)) {
        const synthesized = synthesizeSubagentTask(block);
        subagentTasks.push(settle ? settleTaskBlock(synthesized, settle) : synthesized);
        subagentToolCalls[block.callId] = block;
        continue;
      }
    }
    out.push(block);
  }

  return { blocks: out, subagentTasks, subagentToolCalls };
}

export interface ThreadTaskEntry {
  task: BackgroundTask;
  turnId: string;
  blockId: string;
  seq: number;
  toolCall?: ToolCallBlock;
  /** Set when a subagent started this job (block id of that subagent's task). */
  parentBlockId?: string;
  /** A subagent's foreground command (not a background job). */
  nestedForeground?: boolean;
}

/** All background tasks in a thread (task blocks + synthesized legacy subagents), in order. */
export function collectThreadTasks(
  stream: ThreadStreamState | undefined,
  nowMs: number = Date.now(),
  /** A turn the page considers over even though the stream still shows it running. */
  staleTurnId: string | null = null,
): ThreadTaskEntry[] {
  if (!stream) return [];
  const ordered: ChatBlock[] = [];
  for (const id of stream.blockOrder) {
    const block = stream.blocksById[id];
    if (block) ordered.push(block);
  }
  const taskKeys = collectTaskKeys(ordered);
  const { shadowOf, nestedIn, nestedForeground, coveredCallIds } =
    resolveTaskBlocks(ordered);
  const toolCallsByCallId = new Map<string, ToolCallBlock>();
  for (const block of ordered) {
    if (block.kind === "tool_call") toolCallsByCallId.set(block.callId, block);
  }

  const settleContextFor = (turnId: string): TaskSettleContext =>
    staleTurnId && turnId === staleTurnId
      ? { turnActive: false, turnStatus: "completed", nowMs }
      : {
          turnActive: stream.activeTurnId === turnId,
          turnStatus: stream.turnsById[turnId]?.status,
          nowMs,
        };

  const result: ThreadTaskEntry[] = [];
  for (const block of ordered) {
    if (block.kind === "task") {
      if (shadowOf.has(block.id)) continue;
      const callId = getTaskCallId(block.task) ?? block.task.taskId;
      const settled = settleTaskBlock(block, settleContextFor(block.turnId));
      result.push({
        task: settled.task,
        turnId: block.turnId,
        blockId: block.id,
        seq: block.seq,
        toolCall: toolCallsByCallId.get(callId) ?? toolCallsByCallId.get(block.task.taskId),
        parentBlockId: nestedIn.get(block.id),
        nestedForeground: nestedForeground.has(block.id) || undefined,
      });
    } else if (
      block.kind === "tool_call" &&
      !taskKeys.has(block.callId) &&
      !coveredCallIds.has(block.callId) &&
      isSubagentToolCall(block)
    ) {
      const synthesized = settleTaskBlock(
        synthesizeSubagentTask(block),
        settleContextFor(block.turnId),
      );
      result.push({
        task: synthesized.task,
        turnId: block.turnId,
        blockId: synthesized.id,
        seq: block.seq,
        toolCall: block,
      });
    }
  }
  return result;
}

export function findThreadTask(
  stream: ThreadStreamState | undefined,
  taskId: string,
): ThreadTaskEntry | null {
  if (!stream || !taskId) return null;
  return (
    collectThreadTasks(stream).find(
      (entry) =>
        entry.task.taskId === taskId || getTaskCallId(entry.task) === taskId,
    ) ?? null
  );
}

export function getTaskPrompt(toolCall: ToolCallBlock | undefined): string | undefined {
  if (!toolCall) return undefined;
  const input = normalizeToolInput(toolCall.input);
  return str(input.prompt) ?? str(input.instruction) ?? str(input.message);
}

export function parseTimeMs(value: string | undefined): number | undefined {
  if (!value) return undefined;
  const ms = Date.parse(value);
  return Number.isNaN(ms) ? undefined : ms;
}

export function getTaskDurationMs(task: BackgroundTask): number | undefined {
  if (typeof task.durationMs === "number" && task.durationMs >= 0) {
    return task.durationMs;
  }
  return durationBetween(task.startedAt, task.completedAt);
}

/** Display name for a subagent; falls back to "Subagent N" for generic titles. */
export function getSubagentDisplayName(task: BackgroundTask, index: number): string {
  const title = task.title?.trim() ?? "";
  if (GENERIC_SUBAGENT_TITLES.has(title.toLowerCase())) {
    return `Subagent ${index + 1}`;
  }
  return title;
}

export function getTaskLiveText(task: BackgroundTask): string | undefined {
  if (isTaskActive(task)) return str(task.liveActivity);
  if (task.status === "completed") {
    return str((task as unknown as { summary?: unknown }).summary) ? "Completed" : undefined;
  }
  return undefined;
}

const ANSI_PATTERN =
  // eslint-disable-next-line no-control-regex
  /[\u001B\u009B][[\]()#;?]*(?:(?:(?:[a-zA-Z\d]*(?:;[a-zA-Z\d]*)*)?\u0007)|(?:(?:\d{1,4}(?:;\d{0,4})*)?[\dA-ORZcf-nqry=><]))/g;

/** Last `max` non-empty-trailing lines of process output, ANSI stripped. */
export function tailLines(text: string | undefined, max = 5): string {
  if (!text) return "";
  const cleaned = text.replace(ANSI_PATTERN, "").replace(/\r\n?/g, "\n").replace(/\n+$/, "");
  if (!cleaned) return "";
  const lines = cleaned.split("\n");
  return lines.slice(-Math.max(1, max)).join("\n");
}

export interface LineStats {
  additions: number;
  deletions: number;
}

function countLines(text: unknown): number {
  if (typeof text !== "string" || text.length === 0) return 0;
  const trimmed = text.endsWith("\n") ? text.slice(0, -1) : text;
  return trimmed.length === 0 ? 1 : trimmed.split("\n").length;
}

function diffSummaryStats(diff: unknown): LineStats | undefined {
  const files = Array.isArray(diff) ? diff : diff && typeof diff === "object" ? [diff] : [];
  let additions = 0;
  let deletions = 0;
  let seen = false;
  for (const file of files) {
    if (!file || typeof file !== "object") continue;
    const rec = file as { additions?: unknown; deletions?: unknown };
    if (typeof rec.additions === "number" || typeof rec.deletions === "number") {
      seen = true;
      additions += typeof rec.additions === "number" ? rec.additions : 0;
      deletions += typeof rec.deletions === "number" ? rec.deletions : 0;
    }
  }
  return seen ? { additions, deletions } : undefined;
}

function patchStats(patch: string): LineStats {
  let additions = 0;
  let deletions = 0;
  for (const line of patch.split("\n")) {
    if (line.startsWith("+++") || line.startsWith("---")) continue;
    if (line.startsWith("+")) additions += 1;
    else if (line.startsWith("-")) deletions += 1;
  }
  return { additions, deletions };
}

/** Lines one edit/write tool call adds and removes (best effort from its input/diff). */
export function editToolLineStats(block: ToolCallBlock): LineStats | undefined {
  if (block.status === "error" || block.status === "denied") return undefined;
  const fromDiff =
    typeof block.diff === "string" ? patchStats(block.diff) : diffSummaryStats(block.diff);
  if (fromDiff) return fromDiff;
  const input = normalizeToolInput(block.input);
  const edits = Array.isArray(input.edits) ? input.edits : [input];
  let additions = 0;
  let deletions = 0;
  let seen = false;
  for (const raw of edits) {
    if (!raw || typeof raw !== "object") continue;
    const edit = raw as Record<string, unknown>;
    const newText = edit.new_string ?? edit.newString ?? edit.content;
    const oldText = edit.old_string ?? edit.oldString;
    if (typeof newText === "string" || typeof oldText === "string") {
      seen = true;
      additions += countLines(newText);
      deletions += countLines(oldText);
    }
  }
  if (!seen && typeof input.patch === "string") return patchStats(input.patch);
  return seen ? { additions, deletions } : undefined;
}

/**
 * Turn line stats: uses the git diff summary when the turn has one
 * (authoritative), otherwise sums over its edit/write tool calls.
 */
export function computeTurnLineStats(blocks: readonly ChatBlock[]): LineStats {
  const diffBlocks = blocks.filter((b) => b.kind === "diff");
  if (diffBlocks.length > 0) {
    return diffBlocks.reduce<LineStats>(
      (acc, b) =>
        b.kind === "diff"
          ? {
              additions: acc.additions + (b.totalAdditions ?? 0),
              deletions: acc.deletions + (b.totalDeletions ?? 0),
            }
          : acc,
      { additions: 0, deletions: 0 },
    );
  }
  let additions = 0;
  let deletions = 0;
  for (const block of blocks) {
    if (block.kind !== "tool_call" || block.category !== "edit") continue;
    const stats = editToolLineStats(block);
    if (!stats) continue;
    additions += stats.additions;
    deletions += stats.deletions;
  }
  return { additions, deletions };
}

const LAUNCH_METADATA_RE =
  /^\s*(?:command running in background with id:|monitor started \(task|async agent launched)/i;

/**
 * Live output tail for a background shell/monitor. The launching tool result
 * ("Command running in background with ID: …") is not process output.
 */
export function getShellOutputTail(task: BackgroundTask, max = 5): string {
  const output = taskOutputText(task);
  if (!output || LAUNCH_METADATA_RE.test(output)) return "";
  return tailLines(output, max);
}

/** Exit code from the task, or parsed from a "… (exit code N)" summary. */
export function getTaskExitCode(task: BackgroundTask): number | undefined {
  if (typeof task.exitCode === "number") return task.exitCode;
  const summary = str((task as unknown as { summary?: unknown }).summary);
  const match = summary ? /\(exit code (-?\d+)\)/i.exec(summary) : null;
  return match?.[1] !== undefined ? Number(match[1]) : undefined;
}

/**
 * Claude-Code style live token estimate (≈4 chars/token) over what the model has
 * streamed so far: text, thinking, and tool-call inputs.
 */
export function estimateTokensFromBlocks(blocks: readonly ChatBlock[]): number {
  let chars = 0;
  for (const block of blocks) {
    if (block.kind === "text" || block.kind === "thinking") {
      chars += block.content.length;
    } else if (block.kind === "tool_call") {
      try {
        chars += JSON.stringify(block.input ?? {}).length;
      } catch {
        // ignore unserializable inputs
      }
    }
  }
  return Math.round(chars / 4);
}

function basenameTail(path: string, segments = 2): string {
  return path.split("/").filter(Boolean).slice(-segments).join("/") || path;
}

function toolActivityLabel(block: ToolCallBlock): string | undefined {
  const input = normalizeToolInput(block.input);
  const lower = block.toolName.toLowerCase();
  switch (block.category) {
    case "shell": {
      const cmd = str(input.command) ?? str(input.cmd) ?? str(input.script);
      const short = formatShortShellCommand(cmd, 60);
      return short ? `Running ${short}` : "Running a command";
    }
    case "read": {
      const path = str(input.file_path) ?? str(input.filePath) ?? str(input.path);
      if (lower === "ls" || lower === "list_dir" || lower === "glob") {
        return path ? `Listing ${basenameTail(path)}` : "Listing files";
      }
      return path ? `Reading ${basenameTail(path)}` : "Reading files";
    }
    case "search": {
      const pattern = str(input.pattern) ?? str(input.query);
      return pattern ? `Searching ${pattern.slice(0, 48)}` : "Searching the codebase";
    }
    case "edit": {
      const path = str(input.file_path) ?? str(input.filePath) ?? str(input.path);
      return path ? `Editing ${basenameTail(path, 1)}` : "Editing files";
    }
    case "web": {
      const url = str(input.url);
      if (url) {
        try {
          return `Fetching ${new URL(url).host}`;
        } catch {
          return `Fetching ${url.slice(0, 48)}`;
        }
      }
      return str(input.query) ? "Searching the web" : "Browsing";
    }
    case "mcp": {
      const clean = block.toolName.replace(/^mcp__(?:[^_]+__)?/i, "").replace(/^mcp_/i, "");
      return `Calling ${clean}`;
    }
    case "subagent":
      return undefined;
    default:
      return `Running ${block.toolName}`;
  }
}

/** Short, header-like thinking titles only; anything else falls back to calm verbs. */
export function cleanThinkingTitle(title: string | undefined): string {
  const trimmed = title?.replace(/\s+/g, " ").trim() ?? "";
  if (!trimmed || trimmed.length > 48) return "";
  return trimmed.replace(/[.:…]+$/, "");
}

/**
 * The ONE live line for an active turn's WorkGroup. Returns undefined when the
 * moment is already represented elsewhere (final text streaming below, or the
 * "Waiting for N subagents" divider).
 */
export function deriveLiveActivity(
  blocks: readonly ChatBlock[],
  options: { runningSubagents?: number; planMode?: boolean } = {},
): LiveActivity | undefined {
  const runningSubagents = options.runningSubagents ?? 0;
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const block = blocks[i];
    if (!block) continue;
    if (block.kind === "approval" && block.status === "pending") {
      return { kind: "waiting", label: "Waiting for approval" };
    }
    if (block.kind === "question" && block.status === "pending") {
      return { kind: "waiting", label: "Waiting for your answer" };
    }
    if (block.kind === "plan" && block.status === "proposed") {
      return { kind: "waiting", label: "Waiting for plan review" };
    }
  }

  const last = blocks[blocks.length - 1];
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const block = blocks[i];
    if (block?.kind === "tool_call" && block.status === "running") {
      const label = toolActivityLabel(block);
      if (label) {
        return { kind: "tool", label, startedAtMs: parseTimeMs(block.startedAt) };
      }
    }
  }

  if (last?.kind === "thinking" && last.streaming) {
    return {
      kind: "thinking",
      label: cleanThinkingTitle(last.title),
      startedAtMs: parseTimeMs(last.createdAt),
    };
  }
  if (last?.kind === "text" && last.streaming) return undefined;
  if (runningSubagents > 0) return undefined;

  let phaseStart: number | undefined;
  for (let i = blocks.length - 1; i >= 0; i -= 1) {
    const block = blocks[i];
    if (!block) continue;
    if (block.kind === "tool_call") {
      phaseStart = parseTimeMs(block.completedAt) ?? parseTimeMs(block.updatedAt);
      break;
    }
    if (block.kind === "thinking" || block.kind === "text") {
      phaseStart = parseTimeMs(block.updatedAt);
      break;
    }
  }
  return {
    kind: "thinking",
    label: options.planMode && blocks.length === 0 ? "Planning" : "",
    startedAtMs: phaseStart,
  };
}

function stepStatusToToolStatus(
  status: unknown,
  taskActive: boolean,
): ToolCallStatus {
  switch (status) {
    case "completed":
    case "error":
    case "denied":
    case "cancelled":
      return status;
    case "running":
    case "pending":
      return taskActive ? "running" : "completed";
    default:
      return taskActive ? "running" : "completed";
  }
}

/**
 * Adapt `task.steps` (ChatBlock-shaped on the wire) into ChatBlocks so the side
 * view reuses the transcript renderers. Steps never shimmer once the task settled.
 */
export function taskStepsToBlocks(task: BackgroundTask, turnId: string): ChatBlock[] {
  const steps = Array.isArray(task.steps) ? task.steps : [];
  const active = isTaskActive(task);
  const blocks: ChatBlock[] = [];
  steps.forEach((rawStep, index) => {
    const step = rawStep as unknown as Record<string, unknown>;
    const id = str(step.id) ?? `${task.taskId}-step-${index}`;
    const seq = typeof step.seq === "number" ? step.seq : index;
    const base = {
      id,
      turnId,
      seq,
      createdAt: str(step.createdAt),
      updatedAt: str(step.updatedAt),
    };
    const streaming = active && step.streaming === true;
    const kind = str(step.kind) ?? "text";
    if (kind === "thinking") {
      blocks.push({
        ...base,
        kind: "thinking",
        content: typeof step.content === "string" ? step.content : "",
        title: str(step.title),
        durationMs: typeof step.durationMs === "number" ? step.durationMs : undefined,
        streaming,
      });
    } else if (kind === "tool_call") {
      const toolName = str(step.toolName) ?? "Tool";
      const category = (str(step.category) as ToolCategory | undefined) ?? inferToolCategory(toolName);
      const input =
        step.input && typeof step.input === "object"
          ? (step.input as Record<string, unknown>)
          : {};
      blocks.push({
        ...base,
        kind: "tool_call",
        callId: str(step.callId) ?? id,
        toolName,
        category,
        status: stepStatusToToolStatus(step.status, active),
        input,
        output: step.output,
        error: str(step.error),
        startedAt: str(step.startedAt) ?? str(step.createdAt) ?? "",
        completedAt: str(step.completedAt),
        diff: step.diff as ToolCallBlock["diff"],
      });
    } else if (kind === "error") {
      blocks.push({
        ...base,
        kind: "error",
        code: str(step.code) ?? "error",
        message: str(step.message) ?? str(step.content) ?? str(step.error) ?? "Error",
      });
    } else {
      const content = typeof step.content === "string" ? step.content : "";
      if (!content.trim()) return;
      blocks.push({ ...base, kind: "text", content, streaming });
    }
  });
  return blocks;
}
