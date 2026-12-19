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
  type BackgroundTaskStep,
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
} from "@galaxia/core";
import { formatShortShellCommand } from "@galaxia/ui/components/glass/step-grouping";
import { presentToolCall } from "./tool-presentation";

/** Mirrors `WorkGroupActivity` from @galaxia/ui (kept structural to stay React-free). */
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

/** "Subagent", "Agent", "Task" or empty: a title that names nothing. */
export function isGenericSubagentTitle(title: string | undefined): boolean {
  return GENERIC_SUBAGENT_TITLES.has((title ?? "").trim().toLowerCase());
}

export const PHANTOM_TASK_MAX_MS = 3_000;

/**
 * Legacy phantom subagents: older harness builds leaked a subagent's own tool
 * calls (and orphaned native twins) as finished "Subagent" tasks with no steps,
 * no prompt and a near-zero run time. They are not real subagents; hide them.
 */
export function isPhantomSubagentTask(task: BackgroundTask): boolean {
  if (getTaskFamily(task) !== "subagent") return false;
  if (!isGenericSubagentTitle(task.title)) return false;
  if (task.status !== "completed" && task.status !== "stopped") return false;
  if ((task.steps?.length ?? 0) > 0) return false;
  if (str(task.prompt)) return false;
  if ((task.messages?.length ?? 0) > 0) return false;
  const start = parseTimeMs(task.startedAt);
  const end = parseTimeMs(task.completedAt);
  const ms =
    typeof task.durationMs === "number"
      ? task.durationMs
      : start !== undefined && end !== undefined
        ? end - start
        : undefined;
  return ms !== undefined && ms >= 0 && ms < PHANTOM_TASK_MAX_MS;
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

// Inputs are immutable (a delta replaces the object), so the parse is cached per object: the
// streamed `_partialInput` JSON can be hundreds of KB and was re-parsed by every row, summary and
// live line on every render (TON-147). Callers get a copy, as before.
const normalizedInputCache = new WeakMap<Record<string, unknown>, Record<string, unknown>>();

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
  let parsed = normalizedInputCache.get(input);
  if (!parsed) {
    parsed = parsePartialToolInput(partial);
    normalizedInputCache.set(input, parsed);
  }
  return { ...parsed };
}

function parsePartialToolInput(partial: string): Record<string, unknown> {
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
  /** When the owning turn ended; events after it prove a task outlived the turn. */
  turnEndedAtMs?: number;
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
  // A background subagent that kept reporting after a completed turn is still live
  if (
    ctx.turnStatus === "completed" &&
    lastEventMs !== undefined &&
    ctx.turnEndedAtMs !== undefined &&
    lastEventMs > ctx.turnEndedAtMs &&
    (ctx.nowMs ?? Date.now()) - lastEventMs < SHELL_STALE_AFTER_MS
  ) {
    return task.status;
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

/**
 * Native ids per output holder (a task, a tool call block, or a subagent step). Store
 * updates replace these objects, so an unchanged block is scanned once instead of on
 * every stream event; the output reference is checked too, so a stale entry is never used.
 */
const nativeIdsByHolder = new WeakMap<object, { output: unknown; ids: readonly string[] }>();

/** `extractNativeTaskIds` of `holder.output`, memoized per holder object. */
export function nativeTaskIdsOf(holder: { output?: unknown }): readonly string[] {
  const output = holder.output;
  const cached = nativeIdsByHolder.get(holder);
  if (cached && cached.output === output) return cached.ids;
  const ids = output === undefined || output === null ? [] : extractNativeTaskIds(stringifyToolOutput(output));
  nativeIdsByHolder.set(holder, { output, ids });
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

interface StepLink {
  input: unknown;
  output: unknown;
  stepCallId: string;
  stepLaunchesSubagent: boolean;
  backgrounded: boolean;
  nativeIds: readonly string[];
}

/** Per-step fields `resolveTaskBlocks` matches on, memoized per step object. */
const stepLinkByStep = new WeakMap<object, StepLink>();

function stepLinkOf(step: BackgroundTaskStep): StepLink {
  const raw = step as unknown as { callId?: unknown; input?: unknown; output?: unknown };
  const cached = stepLinkByStep.get(step);
  if (cached && cached.input === raw.input && cached.output === raw.output) return cached;
  const stepInput =
    raw.input && typeof raw.input === "object"
      ? normalizeToolInput(raw.input as Record<string, unknown>)
      : {};
  const link: StepLink = {
    input: raw.input,
    output: raw.output,
    stepCallId: str(raw.callId) ?? step.id,
    stepLaunchesSubagent:
      step.category === "subagent" ||
      SUBAGENT_TOOL_NAMES.has((step.toolName ?? "").trim().toLowerCase()),
    backgrounded: stepInput.run_in_background === true,
    nativeIds: nativeTaskIdsOf(step as { output?: unknown }),
  };
  stepLinkByStep.set(step, link);
  return link;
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
    for (const nativeId of nativeTaskIdsOf(block.task as { output?: unknown })) {
      const native = byTaskId.get(nativeId);
      // A native twin shares the launching turn; a block with the same native
      // agent id in a later turn is a resumed run, not a duplicate shadow.
      if (
        native &&
        native.id !== block.id &&
        native.turnId === block.turnId &&
        !getTaskCallId(native.task)
      ) {
        shadowOf.set(native.id, block.id);
        claimed.add(block.id);
      }
    }
  }
  // A bare tool call (no task block of its own) that launched a native task.
  for (const call of toolCalls) {
    for (const nativeId of nativeTaskIdsOf(call)) {
      if (byTaskId.has(nativeId)) coveredCallIds.add(call.callId);
    }
  }

  // 2. Jobs launched from inside a subagent (matched through its steps).
  //    A subagent child must come from an Agent/Task step, and a job linked
  //    from more than one subagent is ambiguous and stays top-level.
  const parentsOf = new Map<string, Set<string>>();
  const foregroundCandidates = new Set<string>();
  for (const block of tasks) {
    if (getTaskFamily(block.task) !== "subagent") continue;
    for (const step of block.task.steps ?? []) {
      if (!step || step.kind !== "tool_call") continue;
      const { stepCallId, stepLaunchesSubagent, backgrounded, nativeIds } = stepLinkOf(step);
      for (const candidate of tasks) {
        if (candidate.id === block.id) continue;
        const candidateCallId = getTaskCallId(candidate.task);
        const byCall =
          candidate.task.taskId === stepCallId ||
          candidateCallId === stepCallId ||
          `tool-${candidateCallId}` === stepCallId;
        const byNative = nativeIds.includes(candidate.task.taskId);
        if (!byCall && !byNative) continue;
        if (getTaskFamily(candidate.task) === "subagent" && !stepLaunchesSubagent) continue;
        const parents = parentsOf.get(candidate.id) ?? new Set<string>();
        parents.add(block.id);
        parentsOf.set(candidate.id, parents);
        if (byCall && !backgrounded && !isMonitorTask(candidate.task)) {
          foregroundCandidates.add(candidate.id);
        }
      }
    }
  }
  for (const [candidateId, parents] of parentsOf) {
    if (parents.size !== 1) continue;
    nestedIn.set(candidateId, [...parents][0]!);
    if (foregroundCandidates.has(candidateId)) nestedForeground.add(candidateId);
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
  /** Top-level subagent tasks in spawn order (task blocks win over their Agent tool call). */
  subagentTasks: TaskBlock[];
  /** Agent/Task tool call per subagent task id (carries the prompt). */
  subagentToolCalls: Record<string, ToolCallBlock>;
  /** Subagents launched by another subagent of this turn, keyed by the parent's block id. */
  subagentChildren: Record<string, TaskBlock[]>;
}

export interface WorkChunk {
  kind: "work";
  id: string;
  blocks: ChatBlock[];
  startedAtMs?: number;
  endedAtMs?: number;
  durationMs?: number;
}

export interface SubagentsChunk {
  kind: "subagents";
  id: string;
  tasks: TaskBlock[];
}

export type SegmentChunk = WorkChunk | SubagentsChunk;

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
  /**
   * Earlier messages with images, shown in order between the work group and the final
   * answer once the segment has ended, so screenshots never hide in a collapsed group.
   */
  liftedTextBlocks: TextBlock[];
  pureTextBlocks: TextBlock[];
  endDiffBlocks: DiffBlock[];
  errorBlocks: ErrorBlock[];
  /**
   * Decision cards galaxia added to the turn (outcome / automation requests, TON-169). They
   * render after the segment's message, never inside the collapsed work group.
   */
  actionCardBlocks: ToolCallBlock[];
  subagentTasks: TaskBlock[];
  /** Chronological timeline of work phases and subagent launch waves within this segment. */
  chunks: SegmentChunk[];
  hasWork: boolean;
  /** The steer block that ended this segment (undefined on the trailing segment). */
  steerAfter?: SteerBlock;
  startedAtMs?: number;
  endedAtMs?: number;
  durationMs?: number;
}

/** A text block this long, or one with an image, reads as a report rather than narration. */
const REPORT_TEXT_MIN_CHARS = 280;
const MARKDOWN_IMAGE_RE = /!\[[^\]]*\]\([^)]+\)/;

function isReportText(block: TextBlock): boolean {
  const text = block.content.trim();
  return text.length >= REPORT_TEXT_MIN_CHARS || MARKDOWN_IMAGE_RE.test(text);
}

/**
 * Non-substantive filler between consecutive subagent launches in the same
 * parallel burst (thinking or brief narration). Anything substantive (tool
 * calls, background shells, interactive blocks, long reports) splits waves.
 */
function isSubagentWaveFiller(block: ChatBlock): boolean {
  if (block.kind === "thinking") return true;
  if (block.kind === "text") return !isReportText(block);
  return false;
}

function blockStartMs(block: ChatBlock): number | undefined {
  if (block.kind === "tool_call") {
    return (
      parseTimeMs(block.startedAt) ??
      parseTimeMs(block.createdAt) ??
      parseTimeMs(block.updatedAt)
    );
  }
  if (block.kind === "task") {
    return (
      parseTimeMs(block.task.startedAt) ??
      parseTimeMs(block.createdAt) ??
      parseTimeMs(block.updatedAt)
    );
  }
  return parseTimeMs(block.createdAt) ?? parseTimeMs(block.updatedAt);
}

/** Main-agent end timestamp for a block (background shells use launch time, not exit). */
function blockMainAgentEndMs(block: ChatBlock): number | undefined {
  if (block.kind === "task") return blockStartMs(block);
  if (block.kind === "tool_call") {
    return (
      parseTimeMs(block.completedAt) ??
      parseTimeMs(block.updatedAt) ??
      parseTimeMs(block.startedAt)
    );
  }
  if (block.kind === "thinking") {
    const updated = parseTimeMs(block.updatedAt);
    if (updated !== undefined) return updated;
    const created = parseTimeMs(block.createdAt);
    if (created !== undefined && typeof block.durationMs === "number" && block.durationMs >= 0) {
      return created + block.durationMs;
    }
    return created;
  }
  return parseTimeMs(block.updatedAt) ?? parseTimeMs(block.createdAt);
}

function minBlockStartMs(blocks: readonly ChatBlock[]): number | undefined {
  let earliest: number | undefined;
  for (const block of blocks) {
    const ms = blockStartMs(block);
    if (ms !== undefined && (earliest === undefined || ms < earliest)) {
      earliest = ms;
    }
  }
  return earliest;
}

function maxMainAgentEndMs(blocks: readonly ChatBlock[]): number | undefined {
  let latest: number | undefined;
  for (const block of blocks) {
    const ms = blockMainAgentEndMs(block);
    if (ms !== undefined && (latest === undefined || ms > latest)) {
      latest = ms;
    }
  }
  return latest;
}

function minDefined(a: number | undefined, b: number | undefined): number | undefined {
  if (a === undefined) return b;
  if (b === undefined) return a;
  return Math.min(a, b);
}

function maxDefined(a: number | undefined, b: number | undefined): number | undefined {
  if (a === undefined) return b;
  if (b === undefined) return a;
  return Math.max(a, b);
}

function getSubagentWaveCompletedMs(tasks: readonly TaskBlock[]): number | undefined {
  if (tasks.length === 0 || tasks.some((t) => isTaskActive(t.task))) return undefined;
  let latest: number | undefined;
  for (const t of tasks) {
    const ms = parseTimeMs(t.task.completedAt);
    if (ms !== undefined && (latest === undefined || ms > latest)) {
      latest = ms;
    }
  }
  return latest;
}

/**
 * Timestamp when control returned after a subagent wave: the latest completion
 * time once every task in the wave has settled, else the latest launch time.
 */
export function getSubagentWaveBoundaryMs(
  tasks: readonly TaskBlock[],
): number | undefined {
  if (tasks.length === 0) return undefined;
  const allSettled = tasks.every((t) => !isTaskActive(t.task));
  let latest: number | undefined;
  for (const t of tasks) {
    const ms = allSettled
      ? (parseTimeMs(t.task.completedAt) ??
        parseTimeMs(t.updatedAt) ??
        parseTimeMs(t.task.startedAt) ??
        parseTimeMs(t.createdAt))
      : (parseTimeMs(t.task.startedAt) ?? parseTimeMs(t.createdAt));
    if (ms !== undefined && (latest === undefined || ms > latest)) {
      latest = ms;
    }
  }
  return latest;
}

/**
 * Order a segment's work blocks and top-level subagents chronologically into
 * alternating `work` and `subagents` chunks. Consecutive subagents separated
 * only by brief thinking/narration stay grouped in one launch wave, while any
 * substantive main-agent work after a wave starts a new `work` chunk below it.
 */
function buildSegmentChunks(
  segmentId: string,
  workBlocks: readonly ChatBlock[],
  subagentTasks: readonly TaskBlock[],
  segStartedAtMs: number | undefined,
  segEndedAtMs: number | undefined,
  finalTextBlock: TextBlock | null,
): SegmentChunk[] {
  if (workBlocks.length === 0 && subagentTasks.length === 0) return [];

  type TimelineItem =
    | { itemKind: "work"; block: ChatBlock; seq: number; order: number }
    | { itemKind: "subagent"; task: TaskBlock; seq: number; order: number };

  const items: TimelineItem[] = [];
  workBlocks.forEach((block, order) => {
    items.push({ itemKind: "work", block, seq: block.seq, order });
  });
  subagentTasks.forEach((task, order) => {
    items.push({ itemKind: "subagent", task, seq: task.seq, order });
  });
  items.sort((a, b) => {
    if (a.seq !== b.seq) return a.seq - b.seq;
    if (a.itemKind !== b.itemKind) return a.itemKind === "work" ? -1 : 1;
    return a.order - b.order;
  });

  type RawChunk =
    | { kind: "work"; blocks: ChatBlock[] }
    | { kind: "subagents"; tasks: TaskBlock[] };

  const rawChunks: RawChunk[] = [];
  let pendingFiller: ChatBlock[] = [];

  for (const item of items) {
    const last = rawChunks[rawChunks.length - 1];
    if (item.itemKind === "subagent") {
      if (last?.kind === "subagents") {
        if (pendingFiller.length > 0) {
          const prev = rawChunks[rawChunks.length - 2];
          if (prev?.kind === "work") {
            prev.blocks.push(...pendingFiller);
          } else {
            rawChunks.splice(rawChunks.length - 1, 0, {
              kind: "work",
              blocks: pendingFiller,
            });
          }
          pendingFiller = [];
        }
        last.tasks.push(item.task);
      } else {
        rawChunks.push({ kind: "subagents", tasks: [item.task] });
      }
      continue;
    }

    if (last?.kind === "subagents") {
      if (isSubagentWaveFiller(item.block)) {
        pendingFiller.push(item.block);
      } else {
        rawChunks.push({ kind: "work", blocks: [...pendingFiller, item.block] });
        pendingFiller = [];
      }
    } else if (last?.kind === "work") {
      last.blocks.push(item.block);
    } else {
      rawChunks.push({ kind: "work", blocks: [item.block] });
    }
  }

  if (pendingFiller.length > 0) {
    rawChunks.push({ kind: "work", blocks: pendingFiller });
  }

  let workIdx = 0;
  let subagentIdx = 0;

  return rawChunks.map((raw, i): SegmentChunk => {
    if (raw.kind === "subagents") {
      return {
        kind: "subagents",
        id: `${segmentId}:subagents-${subagentIdx++}`,
        tasks: raw.tasks,
      };
    }

    const prev = i > 0 ? rawChunks[i - 1] : undefined;
    const next = i < rawChunks.length - 1 ? rawChunks[i + 1] : undefined;

    let chunkStartMs: number | undefined;
    if (i === 0) {
      chunkStartMs = segStartedAtMs ?? minBlockStartMs(raw.blocks);
    } else if (prev?.kind === "subagents") {
      const firstBlock = minBlockStartMs(raw.blocks);
      const prevCompleted = getSubagentWaveCompletedMs(prev.tasks);
      chunkStartMs =
        firstBlock !== undefined
          ? minDefined(firstBlock, prevCompleted)
          : getSubagentWaveBoundaryMs(prev.tasks);
    } else {
      chunkStartMs = minBlockStartMs(raw.blocks);
    }

    let chunkEndMs: number | undefined;
    if (next?.kind === "subagents") {
      chunkEndMs = maxDefined(minBlockStartMs(next.tasks), maxMainAgentEndMs(raw.blocks));
    } else if (segEndedAtMs !== undefined) {
      chunkEndMs =
        chunkStartMs !== undefined && segEndedAtMs < chunkStartMs
          ? maxMainAgentEndMs(raw.blocks)
          : segEndedAtMs;
    } else if (finalTextBlock) {
      chunkEndMs = parseTimeMs(finalTextBlock.createdAt) ?? maxMainAgentEndMs(raw.blocks);
    }

    const chunkDurationMs =
      chunkStartMs !== undefined && chunkEndMs !== undefined && chunkEndMs >= chunkStartMs
        ? chunkEndMs - chunkStartMs
        : undefined;

    return {
      kind: "work",
      id: `${segmentId}:work-${workIdx++}`,
      blocks: raw.blocks,
      startedAtMs: chunkStartMs,
      endedAtMs: chunkEndMs,
      durationMs: chunkDurationMs,
    };
  });
}

/** Indexes of text blocks with a markdown image, other than the final answer (pure). */
export function findImageTextIndexes(
  content: readonly ChatBlock[],
  finalIdx: number,
): number[] {
  const out: number[] = [];
  content.forEach((block, i) => {
    if (i !== finalIdx && block.kind === "text" && MARKDOWN_IMAGE_RE.test(block.content)) {
      out.push(i);
    }
  });
  return out;
}

/**
 * Index of the text block shown outside the work group as the segment's answer (pure).
 * A trailing text block always wins. Otherwise the last report-like text block (long, or
 * with an image) wins even when tool calls follow it, e.g. a turn that summarized, then
 * restarted a server, then was cancelled. Short narration ("Running the tests.") followed
 * by more work stays in the group. Returns -1 when there's no answer to lift out.
 */
export function findFinalTextIndex(
  content: readonly ChatBlock[],
  /** Still producing output: only a trailing text block counts, so nothing jumps mid-turn. */
  live = false,
  /** Highest seq of non-content work (e.g. subagent launches) in this segment. */
  afterSeq?: number,
): number {
  const lastIdx = content.length - 1;
  const last = content[lastIdx];
  if (
    last?.kind === "text" &&
    last.content.trim() &&
    (afterSeq === undefined || last.seq >= afterSeq)
  ) {
    return lastIdx;
  }
  if (live) return -1;
  for (let i = lastIdx; i >= 0; i -= 1) {
    const block = content[i];
    if (block?.kind === "text" && isReportText(block)) return i;
  }
  return -1;
}

/** A decision card galaxia added to the turn (server-stamped kind, or its tool name). */
export function isActionCardBlock(block: ToolCallBlock): boolean {
  return block.toolKind === "action_card" || block.toolName === "galaxia_action_card";
}

function finalizeTurnSegment(
  id: string,
  rawBlocks: ChatBlock[],
  subagentTasks: TaskBlock[],
  steerAfter: SteerBlock | undefined,
  startedAtMs: number | undefined,
  endedAtMs: number | undefined,
  stalePlans = false,
): TurnSegment {
  const diffs: DiffBlock[] = [];
  const errors: ErrorBlock[] = [];
  const cards: ToolCallBlock[] = [];
  const content: ChatBlock[] = [];

  for (const block of rawBlocks) {
    if (block.kind === "diff") {
      diffs.push(block);
      continue;
    }
    if (block.kind === "tool_call" && isActionCardBlock(block)) {
      cards.push(block);
      continue;
    }
    if (block.kind === "error") {
      errors.push(block);
      continue;
    }
    // Pending interactive blocks render in floating dock trays above Composer
    // (a stale proposed plan was never reviewed: it stays in the transcript)
    if (
      (block.kind === "plan" && block.status === "proposed" && !stalePlans) ||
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
      liftedTextBlocks: [],
      pureTextBlocks: content.filter((b): b is TextBlock => b.kind === "text"),
      endDiffBlocks: diffs,
      actionCardBlocks: cards,
      errorBlocks: errors,
      subagentTasks,
      chunks: [],
      hasWork: false,
      steerAfter,
      startedAtMs,
      endedAtMs,
      durationMs,
    };
  }

  // A segment is live while blocks still stream or tools still run; ended segments
  // (including cancelled turns) may lift an earlier report out of the work group.
  const segmentLive = content.some(
    (b) =>
      ((b.kind === "text" || b.kind === "thinking") && b.streaming) ||
      (b.kind === "tool_call" && b.status === "running"),
  ) || endedAtMs === undefined;
  const maxSubagentSeq =
    subagentTasks.length > 0
      ? subagentTasks.reduce((max, t) => (t.seq > max ? t.seq : max), -Infinity)
      : undefined;
  const finalIdx = findFinalTextIndex(content, segmentLive, maxSubagentSeq);
  const last = finalIdx >= 0 ? (content[finalIdx] as TextBlock) : undefined;
  if (last) {
    const liftedIdx = segmentLive ? [] : findImageTextIndexes(content, finalIdx);
    const lifted = new Set(liftedIdx);
    const workBlocks = content.filter((_, i) => i !== finalIdx && !lifted.has(i));
    return {
      id,
      blocks: rawBlocks,
      workBlocks,
      finalTextBlock: last,
      liftedTextBlocks: liftedIdx.map((i) => content[i] as TextBlock),
      pureTextBlocks: [],
      endDiffBlocks: diffs,
      actionCardBlocks: cards,
      errorBlocks: errors,
      subagentTasks,
      chunks: buildSegmentChunks(id, workBlocks, subagentTasks, startedAtMs, endedAtMs, last),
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
    liftedTextBlocks: [],
    pureTextBlocks: [],
    endDiffBlocks: diffs,
      actionCardBlocks: cards,
    errorBlocks: errors,
    subagentTasks,
    chunks: buildSegmentChunks(id, content, subagentTasks, startedAtMs, endedAtMs, null),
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
  /** A later turn exists: proposed plans here were never reviewed and render inline. */
  stalePlans = false,
): TurnSegment[] {
  const orderedSubagents = [...partition.subagentTasks].sort((a, b) => a.seq - b.seq);
  const segments: TurnSegment[] = [];
  let currentBlocks: ChatBlock[] = [];
  let segStartMs = turnStartedAtMs;
  let subagentCursor = 0;

  for (const block of partition.blocks) {
    if (block.kind === "steer") {
      const segSubagents: TaskBlock[] = [];
      while (
        subagentCursor < orderedSubagents.length &&
        orderedSubagents[subagentCursor]!.seq < block.seq
      ) {
        segSubagents.push(orderedSubagents[subagentCursor]!);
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
          stalePlans,
        ),
      );
      currentBlocks = [];
      segStartMs = steerMs ?? segStartMs;
      continue;
    }
    currentBlocks.push(block);
  }

  const trailingSubagents = orderedSubagents.slice(subagentCursor);
  segments.push(
    finalizeTurnSegment(
      `seg-${segments.length}`,
      currentBlocks,
      trailingSubagents,
      undefined,
      segStartMs,
      turnEndedAtMs,
      stalePlans,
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
  const subagentChildren: Record<string, TaskBlock[]> = {};
  const nestedSubagents: Array<{ block: TaskBlock; parentBlockId?: string }> = [];

  for (const raw of blocks) {
    if (raw.kind === "task") {
      if (shadowOf.has(raw.id)) continue;
      if (isPhantomSubagentTask(raw.task)) continue;
      const nestedParent = nestedIn.get(raw.id);
      const isSubagent = getTaskFamily(raw.task) === "subagent";
      // Jobs a subagent started belong to its side view; subagents it started nest under it
      if (nestedParent || (isSubagent && raw.task.parentTaskId)) {
        if (isSubagent) {
          const block = settle ? settleTaskBlock(raw, settle) : raw;
          nestedSubagents.push({ block, parentBlockId: nestedParent });
        }
        continue;
      }
      const block = settle ? settleTaskBlock(raw, settle) : raw;
      if (isSubagent) {
        subagentTasks.push(block);
      } else {
        out.push(block);
      }
      continue;
    }
    const block = raw;
    if (block.kind === "tool_call") {
      // Harness plumbing and calls with their own card (plan, question) are not steps.
      if (presentToolCall(block)?.kind === "hidden") continue;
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

  // Attach each nested subagent to exactly one parent in this turn: the step
  // link from resolveTaskBlocks, else an explicit `parentTaskId` (matched by
  // id). One whose parent is elsewhere shows in the side view and the tail.
  const candidates = [...subagentTasks, ...nestedSubagents.map((n) => n.block)];
  for (const { block, parentBlockId } of nestedSubagents) {
    const parentId =
      parentBlockId ??
      candidates.find(
        (candidate) =>
          candidate.id !== block.id && taskMatchesRef(candidate.task, block.task.parentTaskId),
      )?.id;
    if (!parentId) {
      subagentTasks.push(block);
      continue;
    }
    (subagentChildren[parentId] ??= []).push(block);
  }

  return { blocks: out, subagentTasks, subagentToolCalls, subagentChildren };
}

/** Count all nested subagent descendants under `parentBlockId` across arbitrary depth. */
export function countSubagentDescendants(
  parentBlockId: string,
  childrenByParent: Readonly<Record<string, readonly TaskBlock[]>> | undefined,
  visited = new Set<string>(),
): number {
  if (!childrenByParent) return 0;
  const kids = childrenByParent[parentBlockId];
  if (!kids || kids.length === 0) return 0;
  let total = 0;
  for (const child of kids) {
    if (visited.has(child.id)) continue;
    visited.add(child.id);
    total += 1 + countSubagentDescendants(child.id, childrenByParent, visited);
  }
  return total;
}

/** True if any descendant subagent under `parentBlockId` is still running or waiting. */
export function hasActiveSubagentDescendant(
  parentBlockId: string,
  childrenByParent: Readonly<Record<string, readonly TaskBlock[]>> | undefined,
  turnSettledAbnormally = false,
  visited = new Set<string>(),
): boolean {
  if (!childrenByParent || turnSettledAbnormally) return false;
  const kids = childrenByParent[parentBlockId];
  if (!kids || kids.length === 0) return false;
  for (const child of kids) {
    if (visited.has(child.id)) continue;
    visited.add(child.id);
    if (isTaskActive(child.task)) return true;
    if (hasActiveSubagentDescendant(child.id, childrenByParent, turnSettledAbnormally, visited)) {
      return true;
    }
  }
  return false;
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
  /** Other ids this task is known by (native ids of de-duplicated twin blocks). */
  aliases?: string[];
  /** When the task block last changed (any event, including streamed deltas). */
  updatedAt?: string;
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
          turnEndedAtMs: parseTimeMs(stream.turnsById[turnId]?.completedAt),
          nowMs,
        };

  // Native twins are hidden, but their ids must still find the owning task
  const aliasesByBlockId = new Map<string, string[]>();
  for (const [shadowId, ownerId] of shadowOf) {
    const shadow = stream.blocksById[shadowId];
    if (shadow?.kind !== "task") continue;
    const list = aliasesByBlockId.get(ownerId) ?? [];
    list.push(shadow.task.taskId);
    if (shadow.task.agentId) list.push(shadow.task.agentId);
    aliasesByBlockId.set(ownerId, list);
  }

  const result: ThreadTaskEntry[] = [];
  for (const block of ordered) {
    if (block.kind === "task") {
      if (shadowOf.has(block.id)) continue;
      if (isPhantomSubagentTask(block.task)) continue;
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
        aliases: aliasesByBlockId.get(block.id),
        updatedAt: block.updatedAt,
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
  // Harness-reported nesting (a subagent that launched its own subagent)
  for (const entry of result) {
    const parentRef = entry.task.parentTaskId;
    if (!parentRef || entry.parentBlockId) continue;
    const parent = result.find(
      (candidate) => candidate !== entry && taskMatchesRef(candidate.task, parentRef),
    );
    if (parent) entry.parentBlockId = parent.blockId;
  }
  return result;
}

/** Does `ref` (a task id, tool call id, or native agent id) name this task? */
export function taskMatchesRef(task: BackgroundTask, ref: string | undefined): boolean {
  if (!ref) return false;
  return task.taskId === ref || getTaskCallId(task) === ref || task.agentId === ref;
}

/** Does this entry answer to `ref` (its own ids, native agent id, or a twin's id)? */
export function entryMatchesRef(entry: ThreadTaskEntry, ref: string | undefined): boolean {
  if (!ref) return false;
  return taskMatchesRef(entry.task, ref) || Boolean(entry.aliases?.includes(ref));
}

/** Resolve a task id from any turn (including ids of de-duplicated native twins). */
export function resolveThreadTaskEntry(
  entries: readonly ThreadTaskEntry[],
  taskId: string,
): ThreadTaskEntry | null {
  if (!taskId) return null;
  return entries.find((entry) => entryMatchesRef(entry, taskId)) ?? null;
}

export function findThreadTask(
  stream: ThreadStreamState | undefined,
  taskId: string,
): ThreadTaskEntry | null {
  if (!stream || !taskId) return null;
  return resolveThreadTaskEntry(collectThreadTasks(stream), taskId);
}

export function getTaskPrompt(
  toolCall: ToolCallBlock | undefined,
  task?: BackgroundTask,
): string | undefined {
  const fromTask = str(task?.prompt);
  if (fromTask) return fromTask;
  if (!toolCall) return undefined;
  const input = normalizeToolInput(toolCall.input);
  return str(input.prompt) ?? str(input.instruction) ?? str(input.message);
}

/** Strip leading provider/route prefix (e.g. `claude-2/claude-opus-5-5` → `claude-opus-5-5`). */
export function formatSubagentModelLabel(model: string | undefined): string | undefined {
  const raw = str(model);
  if (!raw) return undefined;
  const slash = raw.lastIndexOf("/");
  return slash >= 0 && slash < raw.length - 1 ? raw.slice(slash + 1) : raw;
}

/** Resolve a subagent's model from its task record, Agent tool input, or parent turn fallback. */
export function getTaskModel(
  toolCall: ToolCallBlock | undefined,
  task?: BackgroundTask,
  fallbackModel?: string,
): string | undefined {
  const fromTask = str(task?.model);
  if (fromTask) return formatSubagentModelLabel(fromTask);
  if (toolCall) {
    const input = normalizeToolInput(toolCall.input);
    const fromInput = str(input.model);
    if (fromInput) return formatSubagentModelLabel(fromInput);
  }
  return formatSubagentModelLabel(fallbackModel);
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

/**
 * Display name for a subagent. Generic titles use the subagent type
 * ("Explore") when known, else plain "Subagent" (never a made-up number).
 */
export function getSubagentDisplayName(task: BackgroundTask, _index = 0): string {
  const title = task.title?.trim() ?? "";
  if (isGenericSubagentTitle(title)) {
    return str(task.subagentType) ?? str(task.role) ?? "Subagent";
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

// Blocks are immutable: an update replaces the object, so per-block results can be cached by
// identity. Settled turns re-derive these on every render of a live thread (TON-147).
const editLineStatsCache = new WeakMap<ToolCallBlock, LineStats | null>();

/** Lines one edit/write tool call adds and removes (best effort from its input/diff). */
export function editToolLineStats(block: ToolCallBlock): LineStats | undefined {
  const cached = editLineStatsCache.get(block);
  if (cached !== undefined) return cached ?? undefined;
  const stats = computeEditToolLineStats(block);
  editLineStatsCache.set(block, stats ?? null);
  return stats;
}

function computeEditToolLineStats(block: ToolCallBlock): LineStats | undefined {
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

/**
 * Exit code of a foreground shell tool call for its card footer: an explicit
 * `exitCode`/`exit_code` in the output, else `0` once it completed (every harness
 * reports a non-zero exit as an error status). Background launches only return a
 * launch receipt, and failed calls leave it to the `Exit code N` output header, so
 * both stay `undefined`.
 */
export function resolveShellExitCode(block: ToolCallBlock): number | undefined {
  if (block.output && typeof block.output === "object") {
    const rec = block.output as Record<string, unknown>;
    for (const key of ["exitCode", "exit_code", "code"]) {
      if (typeof rec[key] === "number") return rec[key] as number;
    }
  }
  if (block.status !== "completed") return undefined;
  if (normalizeToolInput(block.input).run_in_background === true) return undefined;
  return 0;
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
      chars += toolInputChars(block);
    }
  }
  return Math.round(chars / 4);
}

const toolInputCharsCache = new WeakMap<ToolCallBlock, number>();

/** Serialized size of a tool call's input, once per block object (inputs can be 100s of KB). */
function toolInputChars(block: ToolCallBlock): number {
  const cached = toolInputCharsCache.get(block);
  if (cached !== undefined) return cached;
  let chars = 0;
  try {
    chars = JSON.stringify(block.input ?? {}).length;
  } catch {
    // ignore unserializable inputs
  }
  toolInputCharsCache.set(block, chars);
  return chars;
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
  // When the main agent launched subagents without its own work blocks, let the
  // subagent cards carry the live state; once the main agent is running tools or
  // thinking alongside them, keep the fallback thinking line so the live row
  // never pops in and out between main-agent steps.
  if (runningSubagents > 0 && blocks.length === 0) return undefined;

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

// ---------------------------------------------------------------------------
// Subagent card: stats and live line
// ---------------------------------------------------------------------------

export interface SubagentStats {
  /** Unique files the subagent edited or wrote. */
  files: number;
  additions: number;
  deletions: number;
  /** Tokens the subagent used (harness usage, else the hand-back report). */
  tokens?: number;
  /** Subagents it launched itself. */
  children: number;
}

function editedFilePath(block: ToolCallBlock): string | undefined {
  const input = normalizeToolInput(block.input);
  const fromInput =
    str(input.file_path) ?? str(input.filePath) ?? str(input.path) ?? str(input.notebook_path);
  if (fromInput) return fromInput;
  const diff = block.diff;
  if (Array.isArray(diff)) return diff[0]?.path;
  if (diff && typeof diff === "object") return (diff as { path?: string }).path;
  return undefined;
}

/** Unique files touched by edit/write tool calls (the same calls `computeTurnLineStats` sums). */
export function countEditedFiles(blocks: readonly ChatBlock[]): number {
  const paths = new Set<string>();
  let unnamed = 0;
  for (const block of blocks) {
    if (block.kind !== "tool_call" || block.category !== "edit") continue;
    if (block.status === "error" || block.status === "denied") continue;
    const path = editedFilePath(block);
    if (path) paths.add(path);
    else unnamed += 1;
  }
  return paths.size + unnamed;
}

export function getTaskTokens(task: BackgroundTask): number | undefined {
  const usage = task.usage;
  if (usage) {
    const total =
      usage.totalTokens ||
      (usage.inputTokens ?? 0) +
        (usage.outputTokens ?? 0) +
        (usage.cacheReadTokens ?? 0) +
        (usage.cacheWriteTokens ?? 0);
    if (total > 0) return total;
  }
  const reported =
    parseSubagentReport(taskOutputText(task))?.tokens ??
    parseSubagentReport(str((task as unknown as { summary?: unknown }).summary))?.tokens;
  return reported && reported > 0 ? reported : undefined;
}

/** Files changed, lines, tokens and child count for a subagent card. */
export function computeSubagentStats(task: BackgroundTask, children = 0): SubagentStats {
  const blocks = taskStepsToBlocks(task, "");
  const lines = computeTurnLineStats(blocks);
  return {
    files: countEditedFiles(blocks),
    additions: lines.additions,
    deletions: lines.deletions,
    tokens: getTaskTokens(task),
    children,
  };
}

const GENERIC_LIVE_ACTIVITY_RE =
  /^(?:thinking|planning(?: next moves)?|responding|working(?: in background)?|running in background|using [\w.:-]+)[.…]*$/i;

/** Placeholder activity labels that say nothing about what the subagent is doing. */
export function isGenericLiveActivity(text: string | undefined): boolean {
  const trimmed = text?.trim() ?? "";
  return trimmed === "" || GENERIC_LIVE_ACTIVITY_RE.test(trimmed);
}

function stepTimeMs(step: Record<string, unknown>): number | undefined {
  for (const key of ["completedAt", "startedAt", "updatedAt", "createdAt"]) {
    const ms = parseTimeMs(str(step[key]));
    if (ms !== undefined) return ms;
  }
  return undefined;
}

/** "Bash · grep -n foo", "Read · client.ts", "Grep · useThing" for one tool step. */
export function describeToolStep(toolName: string, input: Record<string, unknown>): string {
  const normalized = normalizeToolInput(input);
  const category = inferToolCategory(toolName);
  let detail: string | undefined;
  switch (category) {
    case "shell":
      detail = formatShortShellCommand(
        str(normalized.command) ?? str(normalized.cmd) ?? str(normalized.script),
        56,
      );
      break;
    case "read":
    case "edit": {
      const path =
        str(normalized.file_path) ??
        str(normalized.filePath) ??
        str(normalized.path) ??
        str(normalized.notebook_path);
      detail = path ? basenameTail(path, 1) : undefined;
      break;
    }
    case "search":
      detail = (str(normalized.pattern) ?? str(normalized.query))?.slice(0, 48);
      break;
    case "web": {
      const url = str(normalized.url);
      if (url) {
        try {
          detail = new URL(url).host;
        } catch {
          detail = url.slice(0, 48);
        }
      } else {
        detail = str(normalized.query)?.slice(0, 48);
      }
      break;
    }
    default:
      detail = str(normalized.description)?.slice(0, 56);
  }
  const name = toolName.replace(/^mcp__(?:[^_]+__)?/i, "");
  return detail ? `${name} · ${detail}` : name;
}

export interface SubagentLiveLine {
  text: string;
  /** Set when nothing new has happened for over a minute. */
  idleMs?: number;
}

export const SUBAGENT_IDLE_AFTER_MS = 60_000;

/**
 * What a subagent is doing right now, read from its streamed steps: the running
 * tool call ("Bash · grep -n …"), the thinking or text it is streaming, else
 * "Thinking" (between steps, a finished command is not the current one).
 * Undefined when it has no steps.
 */
export function describeSubagentCurrentStep(
  steps: readonly Record<string, unknown>[],
): string | undefined {
  if (steps.length === 0) return undefined;
  for (let i = steps.length - 1; i >= 0; i -= 1) {
    const step = steps[i]!;
    if (str(step.kind) === "tool_call" && str(step.status) === "running") {
      return describeToolStep(
        str(step.toolName) ?? "Tool",
        step.input && typeof step.input === "object"
          ? (step.input as Record<string, unknown>)
          : {},
      );
    }
  }
  const newest = steps[steps.length - 1]!;
  const kind = str(newest.kind) ?? "text";
  if (kind === "thinking") return cleanThinkingTitle(str(newest.title)) || "Thinking";
  if (kind === "text" && newest.streaming === true) return "Writing response";
  return "Thinking";
}

/**
 * The one live line under a running subagent. Its streamed steps win when it has
 * any: the harness keeps its last tool line ("Bash: cat …") after that tool
 * finished, so read on its own it would show a finished command as the current
 * one until the next step. Without steps: the harness's activity when specific,
 * else "Working…".
 */
export function deriveSubagentLiveLine(
  task: BackgroundTask,
  nowMs: number = Date.now(),
  lastEventMs?: number,
): SubagentLiveLine {
  const steps = Array.isArray(task.steps)
    ? (task.steps as unknown as Record<string, unknown>[])
    : [];
  const live = task.liveActivity?.trim();
  const text =
    describeSubagentCurrentStep(steps) ??
    (live && !isGenericLiveActivity(live) ? live : undefined);

  // A step still running or streaming is activity, however long it takes (a slow
  // build is not "idle"); only a gap with nothing in flight counts
  const inFlight = steps.some(
    (step) =>
      (str(step.kind) === "tool_call" && str(step.status) === "running") ||
      step.streaming === true,
  );
  let lastMs = lastEventMs;
  for (const step of steps) {
    const ms = stepTimeMs(step);
    if (ms !== undefined && (lastMs === undefined || ms > lastMs)) lastMs = ms;
  }
  if (lastMs === undefined) lastMs = parseTimeMs(task.startedAt);
  const idleMs = !inFlight && lastMs !== undefined ? nowMs - lastMs : undefined;

  return {
    text: text || "Working…",
    idleMs: idleMs !== undefined && idleMs > SUBAGENT_IDLE_AFTER_MS ? idleMs : undefined,
  };
}

/** Every status a running subagent's pane header can show (sizes its fixed slot). */
export const SUBAGENT_PANE_STATUS_LABELS = [
  "Starting",
  "Thinking",
  "Exploring",
  "Running",
  "Editing",
  "Writing",
  "Waiting",
  "Quiet",
] as const;

export type SubagentPaneStatusLabel = (typeof SUBAGENT_PANE_STATUS_LABELS)[number];

/**
 * Short status under a running subagent's pane title: what kind of step it is on
 * ("Thinking", "Exploring", "Running", "Writing"), "Waiting", or "Quiet"
 * when it has had no step running and no event for over a minute (`quietMs` says
 * how long). The command itself shows once, as its own row in the step list, so
 * the header never repeats it, and the label only changes at step boundaries.
 */
export function describeSubagentPaneStatus(
  task: BackgroundTask,
  status: string,
  nowMs: number = Date.now(),
  /** Newest event for this task (its block's `updatedAt`): streamed deltas carry no time. */
  lastEventMs?: number,
): { label: SubagentPaneStatusLabel; quietMs?: number } {
  if (status === "waiting") return { label: "Waiting" };
  const steps = Array.isArray(task.steps)
    ? (task.steps as unknown as Record<string, unknown>[])
    : [];
  for (let i = steps.length - 1; i >= 0; i -= 1) {
    const step = steps[i]!;
    if (str(step.kind) !== "tool_call" || str(step.status) !== "running") continue;
    const toolName = str(step.toolName) ?? "";
    const category = (str(step.category) as ToolCategory | undefined) ?? inferToolCategory(toolName);
    switch (category) {
      case "read":
      case "search":
      case "web":
        return { label: "Exploring" };
      case "edit":
        return { label: "Editing" };
      default:
        return { label: "Running" };
    }
  }
  const newest = steps[steps.length - 1];
  if (newest?.streaming === true) {
    return { label: str(newest.kind) === "text" ? "Writing" : "Thinking" };
  }
  // Nothing in flight: quiet once the last event is over a minute old
  const quietMs = deriveSubagentLiveLine(task, nowMs, lastEventMs).idleMs;
  if (quietMs !== undefined) return { label: "Quiet", quietMs };
  return { label: steps.length === 0 ? "Starting" : "Thinking" };
}

// ---------------------------------------------------------------------------
// "Waiting for N subagents" hint at the bottom of the newest turn
// ---------------------------------------------------------------------------

export interface WaitingHint {
  /** The newest turn: the hint renders after its last block. */
  turnId: string;
  /** Running top-level subagents and background shells. */
  subagents: number;
  shells: number;
}

/**
 * Background work the thread is still waiting on. Running subagents and shells
 * stay in the turn that launched them; the newest turn only gets a one-line
 * "Waiting for N subagents" hint (see `shouldShowWaitingHint`).
 */
export function selectWaitingHint(
  turnOrder: readonly string[],
  entries: readonly ThreadTaskEntry[],
): WaitingHint | null {
  const turnId = turnOrder[turnOrder.length - 1];
  if (!turnId) return null;
  const running = entries.filter(
    (entry) => isTaskActive(entry.task) && !entry.parentBlockId && !entry.nestedForeground,
  );
  if (running.length === 0) return null;
  const subagents = running.filter((e) => getTaskFamily(e.task) === "subagent").length;
  return { turnId, subagents, shells: running.length - subagents };
}

/**
 * The hint shows only while the turn is idle and waiting: the server reports
 * `waitingOnTasks`, or the main agent itself has gone quiet. While the main
 * agent works, its own "Working for …" header carries the live state.
 */
export function shouldShowWaitingHint(
  hint: WaitingHint | null | undefined,
  options: { mainAgentBusy: boolean; waitingOnTasks?: number },
): boolean {
  if (!hint) return false;
  if ((options.waitingOnTasks ?? 0) > 0) return true;
  return !options.mainAgentBusy;
}

/** "Waiting for 2 subagents", "Waiting for 1 subagent and 1 shell". */
export function formatWaitingLabel(subagents: number, shells: number): string {
  const parts: string[] = [];
  if (subagents > 0) parts.push(`${subagents} ${subagents === 1 ? "subagent" : "subagents"}`);
  if (shells > 0) parts.push(`${shells} ${shells === 1 ? "shell" : "shells"}`);
  return parts.length > 0 ? `Waiting for ${parts.join(" and ")}` : "Waiting";
}

/**
 * Is the main agent producing anything right now? False when its last block is
 * settled and no tool call is running (it is only waiting on background work).
 */
export function isMainAgentStreaming(blocks: readonly ChatBlock[]): boolean {
  for (const block of blocks) {
    if ((block.kind === "text" || block.kind === "thinking") && block.streaming) return true;
    if (block.kind === "tool_call" && block.status === "running") {
      // A foreground Agent call is the main agent waiting on its subagent
      if (isSubagentToolCall(block)) continue;
      return true;
    }
  }
  return false;
}

/** Last time the main agent itself produced output in these blocks. */
export function lastMainAgentActivityMs(blocks: readonly ChatBlock[]): number | undefined {
  let last: number | undefined;
  for (const block of blocks) {
    if (block.kind === "task") continue;
    const ms =
      parseTimeMs(block.updatedAt) ??
      (block.kind === "tool_call"
        ? (parseTimeMs(block.completedAt) ?? parseTimeMs(block.startedAt))
        : undefined) ??
      parseTimeMs(block.createdAt);
    if (ms !== undefined && (last === undefined || ms > last)) last = ms;
  }
  return last;
}

// ---------------------------------------------------------------------------
// Agent-to-agent tools (SendMessage / ListAgents / TaskStop)
// ---------------------------------------------------------------------------

export type PeerToolKind = "send_message" | "list_agents" | "stop_task" | "task_output";

const PEER_TOOL_KINDS: Record<string, PeerToolKind> = {
  sendmessage: "send_message",
  send_message: "send_message",
  listagents: "list_agents",
  list_agents: "list_agents",
  taskstop: "stop_task",
  task_stop: "stop_task",
  killshell: "stop_task",
  kill_shell: "stop_task",
  stoptask: "stop_task",
  taskoutput: "task_output",
  task_output: "task_output",
  bashoutput: "task_output",
};

export function getPeerToolKind(toolName: string): PeerToolKind | undefined {
  return PEER_TOOL_KINDS[toolName.trim().toLowerCase()];
}

export interface PeerToolCall {
  kind: PeerToolKind;
  /** The agent/task the call addresses (raw id or name from the input). */
  targetRef?: string;
  /** Message text for SendMessage. */
  message?: string;
}

/** Server tool kinds that are agent-to-agent or background-task actions. */
const PEER_KIND_BY_TOOL_KIND: Partial<Record<NonNullable<ToolCallBlock["toolKind"]>, PeerToolKind>> = {
  peer_message: "send_message",
  peer_list: "list_agents",
  task_stop: "stop_task",
  task_output: "task_output",
};

export function describePeerToolCall(block: ToolCallBlock): PeerToolCall | undefined {
  // The server's tool table names the action for every harness; the name table below is
  // the fallback for blocks from older servers.
  const kind = block.toolKind ? PEER_KIND_BY_TOOL_KIND[block.toolKind] : getPeerToolKind(block.toolName);
  if (!kind) return undefined;
  const input = normalizeToolInput(block.input);
  const targetRef =
    str(input.to) ??
    str(input.agentId) ??
    str(input.agent_id) ??
    str(input.recipient) ??
    str(input.task_id) ??
    str(input.taskId) ??
    str(input.shell_id) ??
    str(input.bash_id);
  const message = str(input.message) ?? str(input.content) ?? str(input.text) ?? str(input.prompt);
  return { kind, targetRef, message };
}

/** Find the task a peer tool addresses: by id, native agent id, or title. */
export function findTaskByRef(
  blocks: Iterable<ChatBlock>,
  ref: string | undefined,
): BackgroundTask | undefined {
  if (!ref) return undefined;
  let byTitle: BackgroundTask | undefined;
  const wanted = normalizeTitle(ref);
  for (const block of blocks) {
    if (block.kind !== "task") continue;
    const task = block.task;
    if (taskMatchesRef(task, ref)) return task;
    if (nativeTaskIdsOf(task as { output?: unknown }).includes(ref)) return task;
    if (!byTitle && wanted && normalizeTitle(task.title) === wanted) byTitle = task;
  }
  return byTitle;
}
