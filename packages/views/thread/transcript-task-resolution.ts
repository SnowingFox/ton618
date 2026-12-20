import type {
  BackgroundTask,
  BackgroundTaskStatus,
  BackgroundTaskStep,
  ChatBlock,
  TaskBlock,
  ToolCallBlock,
  ToolCallStatus,
} from "@ton618/core";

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

export function str(value: unknown): string | undefined {
  return typeof value === "string" && value.trim().length > 0
    ? value.trim()
    : undefined;
}

export function parseTimeMs(value: string | undefined): number | undefined {
  if (!value) return undefined;
  const ms = Date.parse(value);
  return Number.isNaN(ms) ? undefined : ms;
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

export function durationBetween(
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
export const ASYNC_AGENT_LAUNCH_RE = /^\s*async agent launched\b/i;

export const LAUNCH_METADATA_RE =
  /^\s*(?:command running in background with id:|monitor started \(task|async agent launched)/i;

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

export function normalizeTitle(title: string | undefined): string {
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

export function taskOutputText(task: BackgroundTask): string {
  return stringifyToolOutput((task as unknown as { output?: unknown }).output);
}

export function collectTaskKeys(blocks: Iterable<ChatBlock>): Set<string> {
  const keys = new Set<string>();
  for (const block of blocks) {
    if (block.kind !== "task") continue;
    if (block.task.taskId) keys.add(block.task.taskId);
    const callId = getTaskCallId(block.task);
    if (callId) keys.add(callId);
  }
  return keys;
}

/** Does `ref` (a task id, tool call id, or native agent id) name this task? */
export function taskMatchesRef(task: BackgroundTask, ref: string | undefined): boolean {
  if (!ref) return false;
  return task.taskId === ref || getTaskCallId(task) === ref || task.agentId === ref;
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
