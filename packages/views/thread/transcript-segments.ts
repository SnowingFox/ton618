import { isNoteForPerson } from "./chat-silent-turn-model";
import type {
  ChatBlock,
  DiffBlock,
  ErrorBlock,
  SteerBlock,
  TaskBlock,
  TextBlock,
  ToolCallBlock,
} from "@ton618/core";
import {
  presentToolCall,
} from "./tool-presentation";
import {
  parseTimeMs,
  getTaskFamily,
  isTaskActive,
  isPhantomSubagentTask,
  isSubagentToolCall,
  synthesizeSubagentTask,
  type TaskSettleContext,
  settleTaskBlock,
  collectTaskKeys,
  taskMatchesRef,
  resolveTaskBlocks,
} from "./transcript-task-resolution";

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
   * Decision cards ton618 added to the turn (outcome / automation requests, TON-169). They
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

/** A text block this long, or one with an image or a drawn block, reads as a report rather than narration. */
const REPORT_TEXT_MIN_CHARS = 280;

/** An image, or a fenced block Markdown draws as one: a file list, a chart, a diagram. */
const DELIVERABLE_RE = /!\[[^\]]*\]\([^)]+\)|^ {0,3}(?:`{3,}|~{3,})[ \t]*(?:files|tree|svg|chart|viz|mermaid)\b/im;

function isReportText(block: TextBlock): boolean {
  const text = block.content.trim();
  return text.length >= REPORT_TEXT_MIN_CHARS || DELIVERABLE_RE.test(text);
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

/** Indexes of text blocks with an image or a drawn block, other than the final answer (pure). */
export function findImageTextIndexes(
  content: readonly ChatBlock[],
  finalIdx: number,
): number[] {
  const out: number[] = [];
  content.forEach((block, i) => {
    if (i !== finalIdx && block.kind === "text" && DELIVERABLE_RE.test(block.content)) {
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
    if (block?.kind === "text" && (isReportText(block) || isNoteForPerson(block))) return i;
  }
  return -1;
}

/** A decision card ton618 added to the turn (server-stamped kind, or its tool name). */
export function isActionCardBlock(block: ToolCallBlock): boolean {
  return block.toolKind === "action_card" || block.toolName === "ton618_action_card";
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
