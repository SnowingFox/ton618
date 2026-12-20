import type {
  BackgroundTask,
  ChatBlock,
  TaskBlock,
  ThreadStreamState,
  ToolCallBlock,
} from "@ton618/core";
import {
  str,
  parseTimeMs,
  isTaskActive,
  isGenericSubagentTitle,
  isPhantomSubagentTask,
  getTaskCallId,
  normalizeToolInput,
  isSubagentToolCall,
  durationBetween,
  LAUNCH_METADATA_RE,
  synthesizeSubagentTask,
  type TaskSettleContext,
  settleTaskBlock,
  nativeTaskIdsOf,
  normalizeTitle,
  taskOutputText,
  collectTaskKeys,
  taskMatchesRef,
  resolveTaskBlocks,
} from "./transcript-task-resolution";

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
