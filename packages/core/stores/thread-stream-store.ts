import { create } from "zustand";
import type { WSConnectionStatus } from "../api/ws-client";
import type {
  ApprovalBlock,
  BackgroundTask,
  BackgroundTaskStep,
  ChatBlock,
  DiffBlock,
  ErrorBlock,
  PlanBlock,
  QuestionBlock,
  SteerBlock,
  TaskBlock,
  TextBlock,
  ThinkingBlock,
  ToolCallBlock,
  ToolCategory,
} from "../protocol/blocks";
import type {
  StreamEvent,
  TurnUsageEvent,
  WSServerMessage,
} from "../protocol/events";
import type { QuotaStatus, QuotaWindow } from "../protocol/models";
import type {
  ThreadDetail,
  ThreadHistoryPage,
  ThreadStatus,
  TurnAttachment,
  TurnRecord,
  TurnUsage,
} from "../protocol/targets";

export interface ThreadRateLimitInfo {
  provider?: string;
  targetId?: string;
  quota?: QuotaStatus;
  windows?: QuotaWindow[];
  retryAfterMs?: number;
  message?: string;
  updatedAt: string;
}

export interface ThreadStreamState {
  threadId: string;
  blocksById: Record<string, ChatBlock>;
  blockOrder: string[];
  turnsById: Record<string, TurnRecord>;
  turnOrder: string[];
  lastAppliedSeq: number;
  activeTurnId: string | null;
  status: ThreadStatus;
  pendingApprovals: Record<string, ApprovalBlock>;
  pendingQuestions: Record<string, QuestionBlock>;
  pendingPlan: PlanBlock | null;
  wsStatus: WSConnectionStatus;
  lastUsage: TurnUsage | null;
  rateLimit: ThreadRateLimitInfo | null;
  activeTextBlockIdByTurn: Record<string, string>;
  activeThinkingBlockIdByTurn: Record<string, string>;
  toolCallBlockIdByCallId: Record<string, string>;
  planBlockIdByPlanId: Record<string, string>;
  approvalBlockIdByApprovalId: Record<string, string>;
  questionBlockIdByQuestionId: Record<string, string>;
  taskBlockIdByTaskId: Record<string, string>;
  /** Client-cached attachments for mid-turn steers (fallback when older servers omit them). */
  steerAttachmentsByKey: Record<string, TurnAttachment[]>;
  /** Server-side turn pagination metadata for top-scroll history backfill. */
  hasMoreTurns: boolean;
  oldestTurnIndex: number | null;
  totalTurns: number;
  /**
   * Painted from a persisted snapshot and not yet confirmed by the server. The next
   * server detail replaces it whatever its seq (see `shouldHydrateFromServer`).
   */
  hydratedFromSnapshot?: boolean;
}

export interface HydrateOptions {
  /** The detail is a persisted snapshot, not a server response. */
  fromSnapshot?: boolean;
}

export interface ThreadStreamStore {
  threads: Record<string, ThreadStreamState>;
  /** Thread ids, least recently opened first (drives in-memory eviction). */
  recentThreadIds: string[];
  /** The thread on screen; never evicted. */
  activeThreadId: string | null;
  /** Mark a thread as on screen (or none) and evict beyond `MAX_RETAINED_THREADS`. */
  setActiveThread: (threadId: string | null) => void;
  hydrate: (threadId: string, detail: ThreadDetail, options?: HydrateOptions) => void;
  prependHistory: (threadId: string, page: ThreadHistoryPage) => void;
  applyEvent: (
    threadId: string,
    seq: number,
    ts: string,
    event: StreamEvent,
  ) => void;
  applyEventsBatch: (
    threadId: string,
    events: ReadonlyArray<{ seq: number; ts: string; event: StreamEvent }>,
  ) => void;
  applyServerMessage: (threadId: string, message: WSServerMessage) => void;
  setWsStatus: (threadId: string, wsStatus: WSConnectionStatus) => void;
  addOptimisticTurn: (threadId: string, turn: TurnRecord) => void;
  removeOptimisticTurn: (
    threadId: string,
    tempId: string,
    restoreActiveTurnId?: string | null,
  ) => void;
  replaceOptimisticTurn: (threadId: string, tempId: string, realTurn: TurnRecord) => void;
  rememberSteerAttachments: (
    threadId: string,
    keys: readonly string[],
    attachments: readonly TurnAttachment[],
  ) => void;
  /** Drop turns the server removed (a rewind) while keeping the rest of the stream as is. */
  removeTurns: (threadId: string, turnIds: readonly string[]) => void;
  clearThread: (threadId: string) => void;
  reset: () => void;
}

export function inferToolCategory(toolName: string): ToolCategory {
  const lower = toolName.toLowerCase();
  if (lower.startsWith("mcp__") || lower.startsWith("mcp_")) {
    return "mcp";
  }
  if (
    lower === "read" ||
    lower === "read_file" ||
    lower === "view" ||
    lower === "cat" ||
    lower === "ls" ||
    lower === "list_dir"
  ) {
    return "read";
  }
  if (
    lower === "grep" ||
    lower === "glob" ||
    lower === "find" ||
    lower === "search" ||
    lower === "ripgrep" ||
    lower === "rg" ||
    lower === "list_files"
  ) {
    return "search";
  }
  if (
    lower === "edit" ||
    lower === "write" ||
    lower === "write_file" ||
    lower === "apply_patch" ||
    lower === "multi_edit" ||
    lower === "notebook_edit" ||
    lower === "str_replace"
  ) {
    return "edit";
  }
  if (
    lower === "bash" ||
    lower === "shell" ||
    lower === "exec" ||
    lower === "terminal" ||
    lower === "run_command" ||
    lower === "command"
  ) {
    return "shell";
  }
  if (
    lower === "web_search" ||
    lower === "web_fetch" ||
    lower === "fetch" ||
    lower === "browser"
  ) {
    return "web";
  }
  if (
    lower === "agent" ||
    lower === "task" ||
    lower === "subagent" ||
    lower === "dispatch"
  ) {
    return "subagent";
  }
  return "other";
}

export function createEmptyThreadStreamState(
  threadId: string,
  wsStatus: WSConnectionStatus = "idle",
): ThreadStreamState {
  return {
    threadId,
    blocksById: {},
    blockOrder: [],
    turnsById: {},
    turnOrder: [],
    lastAppliedSeq: 0,
    activeTurnId: null,
    status: "idle",
    pendingApprovals: {},
    pendingQuestions: {},
    pendingPlan: null,
    wsStatus,
    lastUsage: null,
    rateLimit: null,
    activeTextBlockIdByTurn: {},
    activeThinkingBlockIdByTurn: {},
    toolCallBlockIdByCallId: {},
    planBlockIdByPlanId: {},
    approvalBlockIdByApprovalId: {},
    questionBlockIdByQuestionId: {},
    taskBlockIdByTaskId: {},
    steerAttachmentsByKey: {},
    hasMoreTurns: false,
    oldestTurnIndex: null,
    totalTurns: 0,
  };
}

function normalizeUsageEvent(event: TurnUsageEvent): TurnUsage {
  if (event.usage) {
    return { ...event.usage };
  }
  return {
    inputTokens: event.inputTokens ?? 0,
    outputTokens: event.outputTokens ?? 0,
    cacheReadTokens: event.cacheReadTokens,
    cacheWriteTokens: event.cacheWriteTokens,
    reasoningTokens: event.reasoningTokens,
    totalTokens: event.totalTokens,
    costUsd: event.costUsd,
    contextUsedPercent: event.contextUsedPercent,
    contextUsedTokens: event.contextUsedTokens,
    contextWindow: event.contextWindow,
  };
}

function computeDurationMs(
  startedAt: string | undefined,
  endedAt: string,
): number | undefined {
  if (!startedAt) return undefined;
  const start = Date.parse(startedAt);
  const end = Date.parse(endedAt);
  if (Number.isNaN(start) || Number.isNaN(end)) {
    return undefined;
  }
  return Math.max(0, end - start);
}

function deriveThreadStatus(
  pendingApprovals: Record<string, ApprovalBlock>,
  pendingQuestions: Record<string, QuestionBlock>,
  pendingPlan: PlanBlock | null,
  activeTurnId: string | null,
  fallback: ThreadStatus = "idle",
): ThreadStatus {
  if (Object.keys(pendingApprovals).length > 0) {
    return "awaiting_approval";
  }
  if (Object.keys(pendingQuestions).length > 0) {
    return "awaiting_question";
  }
  if (pendingPlan !== null) {
    return "awaiting_plan";
  }
  if (activeTurnId !== null) {
    return "running";
  }
  return fallback;
}

function finalizeStreamingBlock(
  blocksById: Record<string, ChatBlock>,
  blockId: string | undefined,
  ts: string,
): Record<string, ChatBlock> {
  if (!blockId) return blocksById;
  const block = blocksById[blockId];
  if (!block) return blocksById;
  if (
    (block.kind === "text" || block.kind === "thinking") &&
    block.streaming !== false
  ) {
    return {
      ...blocksById,
      [blockId]: {
        ...block,
        streaming: false,
        updatedAt: ts,
      },
    };
  }
  return blocksById;
}

function closeOpenTurnStreams(
  state: ThreadStreamState,
  turnId: string,
  ts: string,
  closeText: boolean,
  closeThinking: boolean,
): Pick<
  ThreadStreamState,
  "blocksById" | "activeTextBlockIdByTurn" | "activeThinkingBlockIdByTurn"
> {
  let blocksById = state.blocksById;
  let activeTextBlockIdByTurn = state.activeTextBlockIdByTurn;
  let activeThinkingBlockIdByTurn = state.activeThinkingBlockIdByTurn;

  if (closeText && activeTextBlockIdByTurn[turnId]) {
    blocksById = finalizeStreamingBlock(
      blocksById,
      activeTextBlockIdByTurn[turnId],
      ts,
    );
    const nextText = { ...activeTextBlockIdByTurn };
    delete nextText[turnId];
    activeTextBlockIdByTurn = nextText;
  }

  if (closeThinking && activeThinkingBlockIdByTurn[turnId]) {
    blocksById = finalizeStreamingBlock(
      blocksById,
      activeThinkingBlockIdByTurn[turnId],
      ts,
    );
    const nextThinking = { ...activeThinkingBlockIdByTurn };
    delete nextThinking[turnId];
    activeThinkingBlockIdByTurn = nextThinking;
  }

  return {
    blocksById,
    activeTextBlockIdByTurn,
    activeThinkingBlockIdByTurn,
  };
}

function attachmentsDrivePathsEqual(
  a: readonly TurnAttachment[] | undefined,
  b: readonly TurnAttachment[] | undefined,
): boolean {
  const lenA = a?.length ?? 0;
  const lenB = b?.length ?? 0;
  if (lenA !== lenB) return false;
  for (let i = 0; i < lenA; i += 1) {
    if ((a?.[i]?.drivePath ?? "") !== (b?.[i]?.drivePath ?? "")) return false;
  }
  return true;
}

function isTurnUnchanged(a: TurnRecord | undefined, b: TurnRecord): boolean {
  if (!a) return false;
  return (
    a.id === b.id &&
    a.status === b.status &&
    a.userMessage === b.userMessage &&
    a.completedAt === b.completedAt &&
    a.durationMs === b.durationMs &&
    a.errorCode === b.errorCode &&
    a.errorMessage === b.errorMessage &&
    a.waitingOnTasks === b.waitingOnTasks &&
    a.usage?.outputTokens === b.usage?.outputTokens &&
    a.usage?.totalTokens === b.usage?.totalTokens &&
    (a.steers?.length ?? 0) === (b.steers?.length ?? 0) &&
    attachmentsDrivePathsEqual(a.attachments, b.attachments)
  );
}

function isBlockUnchanged(a: ChatBlock | undefined, b: ChatBlock): boolean {
  if (!a || a.kind !== b.kind || a.seq !== b.seq || a.updatedAt !== b.updatedAt) {
    return false;
  }
  switch (a.kind) {
    case "text":
      return (
        b.kind === "text" &&
        a.streaming === b.streaming &&
        a.content === b.content
      );
    case "thinking":
      return (
        b.kind === "thinking" &&
        a.streaming === b.streaming &&
        a.content === b.content &&
        a.durationMs === b.durationMs
      );
    case "tool_call":
      return (
        b.kind === "tool_call" &&
        a.status === b.status &&
        a.completedAt === b.completedAt &&
        a.error === b.error
      );
    case "task":
      return (
        b.kind === "task" &&
        a.task.status === b.task.status &&
        a.task.completedAt === b.task.completedAt &&
        a.task.liveActivity === b.task.liveActivity &&
        (a.task.steps?.length ?? 0) === (b.task.steps?.length ?? 0) &&
        (a.task.messages?.length ?? 0) === (b.task.messages?.length ?? 0) &&
        a.task.output === b.task.output &&
        a.task.error === b.task.error
      );
    case "error":
      return (
        b.kind === "error" && a.code === b.code && a.message === b.message
      );
    case "plan":
      return (
        b.kind === "plan" &&
        a.status === b.status &&
        a.markdown === b.markdown
      );
    case "approval":
      return b.kind === "approval" && a.status === b.status;
    case "question":
      return b.kind === "question" && a.status === b.status;
    case "steer":
      return (
        b.kind === "steer" &&
        a.text === b.text &&
        attachmentsDrivePathsEqual(a.attachments, b.attachments)
      );
    case "diff":
      return b.kind === "diff" && a.files.length === b.files.length;
  }
}

function hydrateThreadState(
  threadId: string,
  detail: ThreadDetail,
  existingWsStatus: WSConnectionStatus,
  existing?: ThreadStreamState,
): ThreadStreamState {
  const next = createEmptyThreadStreamState(threadId, existingWsStatus);
  const steerAttachmentsByKey: Record<string, TurnAttachment[]> = existing
    ? { ...existing.steerAttachmentsByKey }
    : {};
  next.steerAttachmentsByKey = steerAttachmentsByKey;

  const incomingTurns = detail.turns ?? [];
  const incomingTurnIdSet = new Set(incomingTurns.map((t) => t.id));
  const detailOldestTurnIndex =
    detail.oldestTurnIndex !== undefined && detail.oldestTurnIndex > 0
      ? detail.oldestTurnIndex
      : incomingTurns[0]?.turnIndex !== undefined &&
          incomingTurns[0].turnIndex > 0
        ? incomingTurns[0].turnIndex
        : null;

  // Preserve already-loaded older history turns when re-hydrating a windowed detail
  // snapshot for the same thread (e.g. background refetch or WS reconnect).
  const preservedOlderTurns: TurnRecord[] = [];
  const preservedOlderTurnIds = new Set<string>();
  if (
    existing &&
    detail.hasMoreTurns &&
    detailOldestTurnIndex !== null &&
    existing.turnOrder.length > 0
  ) {
    for (const id of existing.turnOrder) {
      if (id.startsWith("optimistic-") || incomingTurnIdSet.has(id)) continue;
      const prevTurn = existing.turnsById[id];
      if (
        prevTurn &&
        prevTurn.turnIndex !== undefined &&
        prevTurn.turnIndex < detailOldestTurnIndex
      ) {
        preservedOlderTurns.push(prevTurn);
        preservedOlderTurnIds.add(id);
      }
    }
  }

  const turnsById: Record<string, TurnRecord> = {};
  const turnOrder: string[] = [];
  let activeTurnId: string | null = null;
  let lastUsage: TurnUsage | null = detail.thread.lastUsage ?? null;

  for (const oldTurn of preservedOlderTurns) {
    turnsById[oldTurn.id] = oldTurn;
    turnOrder.push(oldTurn.id);
  }

  for (const turn of incomingTurns) {
    const prevTurn = existing?.turnsById[turn.id];
    turnsById[turn.id] = isTurnUnchanged(prevTurn, turn) ? prevTurn! : turn;
    turnOrder.push(turn.id);
    if (turn.status === "running" || turn.status === "queued") {
      activeTurnId = turn.id;
    }
    if (turn.usage) {
      lastUsage = turn.usage;
    }
  }
  if (detail.liveActive && detail.activeTurnId) {
    activeTurnId = detail.activeTurnId;
    // Server confirmed this turn is still live in memory; never let a stale DB status
    // (e.g. from an earlier race) render it as "Cancelled" while it is still streaming.
    const liveTurn = turnsById[activeTurnId];
    if (liveTurn && liveTurn.status !== "running" && liveTurn.status !== "queued") {
      turnsById[activeTurnId] = {
        ...liveTurn,
        status: "running",
        completedAt: undefined,
      };
    }
  } else if (detail.liveActive === false) {
    activeTurnId = null;
  }

  // Keep any in-flight optimistic turn across background REST refetches until
  // the server confirms a real running turn.
  if (!activeTurnId && existing) {
    for (const id of existing.turnOrder) {
      if (!id.startsWith("optimistic-")) continue;
      const opt = existing.turnsById[id];
      if (!opt) continue;
      const alreadyLanded = turnOrder.some((tid) => {
        const t = turnsById[tid];
        return t && t.userMessage === opt.userMessage && t.startedAt >= opt.startedAt;
      });
      if (!alreadyLanded) {
        turnsById[id] = opt;
        turnOrder.push(id);
        activeTurnId = id;
      }
    }
  }

  const indexedBlocks = (detail.blocks ?? []).map((block, index) => ({
    block,
    index,
  }));
  indexedBlocks.sort((a, b) => a.block.seq - b.block.seq || a.index - b.index);

  const blocksById: Record<string, ChatBlock> = {};
  const blockOrder: string[] = [];
  const pendingApprovals: Record<string, ApprovalBlock> = {};
  const pendingQuestions: Record<string, QuestionBlock> = {};
  let pendingPlan: PlanBlock | null = null;
  let maxBlockSeq = 0;

  if (existing && preservedOlderTurnIds.size > 0) {
    for (const id of existing.blockOrder) {
      const prevBlk = existing.blocksById[id];
      if (!prevBlk || !preservedOlderTurnIds.has(prevBlk.turnId)) continue;
      blocksById[prevBlk.id] = prevBlk;
      blockOrder.push(prevBlk.id);
      if (prevBlk.seq > maxBlockSeq) {
        maxBlockSeq = prevBlk.seq;
      }
      switch (prevBlk.kind) {
        case "tool_call":
          next.toolCallBlockIdByCallId[prevBlk.callId] = prevBlk.id;
          break;
        case "plan":
          next.planBlockIdByPlanId[prevBlk.planId] = prevBlk.id;
          break;
        case "approval":
          next.approvalBlockIdByApprovalId[prevBlk.approvalId] = prevBlk.id;
          break;
        case "question":
          next.questionBlockIdByQuestionId[prevBlk.questionId] = prevBlk.id;
          break;
        case "task":
          next.taskBlockIdByTaskId[prevBlk.task.taskId] = prevBlk.id;
          break;
        case "text":
        case "thinking":
        case "diff":
        case "steer":
        case "error":
          break;
      }
    }
  }

  for (const { block: rawBlock } of indexedBlocks) {
    const turn = turnsById[rawBlock.turnId];
    const turnEnded =
      rawBlock.turnId !== activeTurnId &&
      (detail.liveActive === false ||
        (turn !== undefined &&
          turn.status !== "running" &&
          turn.status !== "queued"));
    let block: ChatBlock = rawBlock;
    if (turnEnded) {
      if (
        (rawBlock.kind === "text" || rawBlock.kind === "thinking") &&
        rawBlock.streaming
      ) {
        block = { ...rawBlock, streaming: false };
      } else if (rawBlock.kind === "tool_call" && rawBlock.status === "running") {
        block = {
          ...rawBlock,
          status:
            turn?.status === "cancelled"
              ? "cancelled"
              : turn?.status === "failed"
                ? "error"
                : "completed",
        };
      }
    }
    const prevBlock = existing?.blocksById[block.id];
    const stableBlock = isBlockUnchanged(prevBlock, block) ? prevBlock! : block;
    if (!(stableBlock.id in blocksById)) {
      blockOrder.push(stableBlock.id);
    }
    blocksById[stableBlock.id] = stableBlock;
    if (stableBlock.seq > maxBlockSeq) {
      maxBlockSeq = stableBlock.seq;
    }

    switch (stableBlock.kind) {
      case "text":
        if (stableBlock.streaming) {
          next.activeTextBlockIdByTurn[stableBlock.turnId] = stableBlock.id;
        }
        break;
      case "thinking":
        if (stableBlock.streaming) {
          next.activeThinkingBlockIdByTurn[stableBlock.turnId] = stableBlock.id;
        }
        break;
      case "tool_call":
        next.toolCallBlockIdByCallId[stableBlock.callId] = stableBlock.id;
        break;
      case "plan":
        next.planBlockIdByPlanId[stableBlock.planId] = stableBlock.id;
        if (stableBlock.status === "proposed") {
          pendingPlan = stableBlock;
        } else if (pendingPlan?.planId === stableBlock.planId) {
          pendingPlan = null;
        }
        break;
      case "approval":
        next.approvalBlockIdByApprovalId[stableBlock.approvalId] = stableBlock.id;
        if (stableBlock.status === "pending") {
          pendingApprovals[stableBlock.approvalId] = stableBlock;
        } else {
          delete pendingApprovals[stableBlock.approvalId];
        }
        break;
      case "question":
        next.questionBlockIdByQuestionId[stableBlock.questionId] = stableBlock.id;
        if (stableBlock.status === "pending") {
          pendingQuestions[stableBlock.questionId] = stableBlock;
        } else {
          delete pendingQuestions[stableBlock.questionId];
        }
        break;
      case "task":
        next.taskBlockIdByTaskId[stableBlock.task.taskId] = stableBlock.id;
        break;
      case "diff":
      case "steer":
      case "error":
        break;
    }
  }

  // Preserve chronological mid-turn steer blocks (and their attachments) from
  // existing live state across tab switches / REST refetches when the server
  // snapshot hasn't materialized them yet, while dropping blocks for rewound turns.
  if (existing) {
    const incomingSteerById = new Map<string, SteerBlock>();
    const incomingSteerBySteerId = new Map<string, SteerBlock>();
    for (const id of blockOrder) {
      const blk = blocksById[id];
      if (blk?.kind === "steer") {
        incomingSteerById.set(blk.id, blk);
        if (blk.steerId) incomingSteerBySteerId.set(blk.steerId, blk);
      }
    }

    let needsResort = false;
    for (const id of existing.blockOrder) {
      const prevBlk = existing.blocksById[id];
      if (!prevBlk || prevBlk.kind !== "steer") continue;
      if (!(prevBlk.turnId in turnsById)) continue;

      const matched =
        incomingSteerById.get(prevBlk.id) ??
        (prevBlk.steerId ? incomingSteerBySteerId.get(prevBlk.steerId) : undefined);

      if (matched) {
        if (
          (!matched.attachments || matched.attachments.length === 0) &&
          prevBlk.attachments &&
          prevBlk.attachments.length > 0
        ) {
          blocksById[matched.id] = {
            ...matched,
            attachments: prevBlk.attachments,
          };
        }
        continue;
      }

      blocksById[prevBlk.id] = prevBlk;
      blockOrder.push(prevBlk.id);
      if (prevBlk.seq > maxBlockSeq) {
        maxBlockSeq = prevBlk.seq;
      }
      needsResort = true;
    }

    // Backfill attachments on any steer blocks from client cache
    for (const id of blockOrder) {
      const blk = blocksById[id];
      if (blk?.kind !== "steer") continue;
      if (blk.attachments && blk.attachments.length > 0) continue;
      const textKey = `${blk.turnId}:${(blk.steerText || blk.text).trim()}`;
      const cached =
        (blk.steerId ? steerAttachmentsByKey[blk.steerId] : undefined) ??
        steerAttachmentsByKey[textKey];
      if (cached && cached.length > 0) {
        blocksById[id] = { ...blk, attachments: cached };
      }
    }

    if (needsResort) {
      blockOrder.sort((a, b) => {
        const ba = blocksById[a];
        const bb = blocksById[b];
        return (ba?.seq ?? 0) - (bb?.seq ?? 0);
      });
    }
  }

  const computedTotalTurns =
    detail.totalTurns !== undefined && detail.totalTurns > 0
      ? Math.max(detail.totalTurns, turnOrder.length)
      : turnOrder.length;
  let computedOldestTurnIndex = detailOldestTurnIndex;
  let computedHasMoreTurns = Boolean(detail.hasMoreTurns);
  if (preservedOlderTurns.length > 0 && existing) {
    const firstTurnIdx = preservedOlderTurns[0]?.turnIndex;
    if (firstTurnIdx !== undefined && firstTurnIdx > 0) {
      computedOldestTurnIndex =
        computedOldestTurnIndex !== null
          ? Math.min(computedOldestTurnIndex, firstTurnIdx)
          : firstTurnIdx;
    } else if (existing.oldestTurnIndex !== null) {
      computedOldestTurnIndex =
        computedOldestTurnIndex !== null
          ? Math.min(computedOldestTurnIndex, existing.oldestTurnIndex)
          : existing.oldestTurnIndex;
    }
    computedHasMoreTurns =
      existing.hasMoreTurns &&
      (computedOldestTurnIndex === null || computedOldestTurnIndex > 1) &&
      turnOrder.length < computedTotalTurns;
  }

  next.blocksById = blocksById;
  next.blockOrder = blockOrder;
  next.turnsById = turnsById;
  next.turnOrder = turnOrder;
  next.lastAppliedSeq = Math.max(detail.latestSeq ?? 0, maxBlockSeq);
  next.activeTurnId = activeTurnId;
  next.pendingApprovals = pendingApprovals;
  next.pendingQuestions = pendingQuestions;
  next.pendingPlan = pendingPlan;
  next.lastUsage = lastUsage;
  next.hasMoreTurns = computedHasMoreTurns;
  next.oldestTurnIndex = computedOldestTurnIndex;
  next.totalTurns = computedTotalTurns;
  next.status =
    detail.liveActive && detail.thread.status === "idle"
      ? "running"
      : detail.thread.status;

  return next;
}

/**
 * What survives when server data replaces snapshot state: only local-only work
 * (optimistic turns, cached steer attachments). Snapshot turns and blocks are not
 * carried over as "older history" (they may have been rewound away); their objects
 * are still offered for identity reuse when the server sends identical ones.
 */
function snapshotCarryOver(existing: ThreadStreamState): ThreadStreamState {
  return {
    ...existing,
    turnOrder: existing.turnOrder.filter((id) => id.startsWith("optimistic-")),
    blockOrder: [],
    hasMoreTurns: false,
    oldestTurnIndex: null,
  };
}

function prependHistoryToState(
  prev: ThreadStreamState,
  page: ThreadHistoryPage,
): ThreadStreamState {
  const newTurnOrder: string[] = [];
  const nextTurnsById: Record<string, TurnRecord> = { ...prev.turnsById };
  for (const turn of page.turns ?? []) {
    if (turn.id in nextTurnsById) continue;
    nextTurnsById[turn.id] = turn;
    newTurnOrder.push(turn.id);
  }
  const mergedTurnOrder =
    newTurnOrder.length > 0 ? [...newTurnOrder, ...prev.turnOrder] : prev.turnOrder;

  const indexedBlocks = (page.blocks ?? []).map((block, index) => ({
    block,
    index,
  }));
  indexedBlocks.sort((a, b) => a.block.seq - b.block.seq || a.index - b.index);

  const newBlockOrder: string[] = [];
  const nextBlocksById: Record<string, ChatBlock> = { ...prev.blocksById };
  const nextToolCalls = { ...prev.toolCallBlockIdByCallId };
  const nextPlans = { ...prev.planBlockIdByPlanId };
  const nextApprovals = { ...prev.approvalBlockIdByApprovalId };
  const nextQuestions = { ...prev.questionBlockIdByQuestionId };
  const nextTasks = { ...prev.taskBlockIdByTaskId };

  for (const { block: rawBlock } of indexedBlocks) {
    if (rawBlock.id in nextBlocksById) continue;
    const turn = nextTurnsById[rawBlock.turnId];
    const turnEnded =
      rawBlock.turnId !== prev.activeTurnId &&
      turn !== undefined &&
      turn.status !== "running" &&
      turn.status !== "queued";
    let block: ChatBlock = rawBlock;
    if (turnEnded) {
      if (
        (rawBlock.kind === "text" || rawBlock.kind === "thinking") &&
        rawBlock.streaming
      ) {
        block = { ...rawBlock, streaming: false };
      } else if (rawBlock.kind === "tool_call" && rawBlock.status === "running") {
        block = {
          ...rawBlock,
          status:
            turn?.status === "cancelled"
              ? "cancelled"
              : turn?.status === "failed"
                ? "error"
                : "completed",
        };
      }
    }
    nextBlocksById[block.id] = block;
    newBlockOrder.push(block.id);

    switch (block.kind) {
      case "tool_call":
        if (!(block.callId in nextToolCalls)) {
          nextToolCalls[block.callId] = block.id;
        }
        break;
      case "plan":
        if (!(block.planId in nextPlans)) {
          nextPlans[block.planId] = block.id;
        }
        break;
      case "approval":
        if (!(block.approvalId in nextApprovals)) {
          nextApprovals[block.approvalId] = block.id;
        }
        break;
      case "question":
        if (!(block.questionId in nextQuestions)) {
          nextQuestions[block.questionId] = block.id;
        }
        break;
      case "task":
        if (!(block.task.taskId in nextTasks)) {
          nextTasks[block.task.taskId] = block.id;
        }
        break;
      case "text":
      case "thinking":
      case "diff":
      case "steer":
      case "error":
        break;
    }
  }

  const mergedBlockOrder =
    newBlockOrder.length > 0
      ? [...newBlockOrder, ...prev.blockOrder]
      : prev.blockOrder;

  const pageOldest =
    page.oldestTurnIndex > 0
      ? page.oldestTurnIndex
      : page.turns[0]?.turnIndex !== undefined && page.turns[0].turnIndex > 0
        ? page.turns[0].turnIndex
        : null;
  const nextOldest =
    pageOldest !== null && prev.oldestTurnIndex !== null
      ? Math.min(pageOldest, prev.oldestTurnIndex)
      : (pageOldest ?? prev.oldestTurnIndex);
  const nextTotalTurns = Math.max(
    prev.totalTurns,
    page.totalTurns ?? 0,
    mergedTurnOrder.length,
  );

  return {
    ...prev,
    turnsById: nextTurnsById,
    turnOrder: mergedTurnOrder,
    blocksById: nextBlocksById,
    blockOrder: mergedBlockOrder,
    toolCallBlockIdByCallId: nextToolCalls,
    planBlockIdByPlanId: nextPlans,
    approvalBlockIdByApprovalId: nextApprovals,
    questionBlockIdByQuestionId: nextQuestions,
    taskBlockIdByTaskId: nextTasks,
    hasMoreTurns: Boolean(page.hasMoreTurns),
    oldestTurnIndex: nextOldest,
    totalTurns: nextTotalTurns,
  };
}

function mergeTaskSteps(
  existing: BackgroundTaskStep[] | undefined,
  incomingStep: BackgroundTaskStep | undefined,
  incomingSteps: BackgroundTaskStep[] | undefined,
): BackgroundTaskStep[] | undefined {
  if (!incomingStep && (!incomingSteps || incomingSteps.length === 0)) {
    return existing;
  }
  const result = existing ? [...existing] : [];
  const toApply = [
    ...(incomingSteps ?? []),
    ...(incomingStep ? [incomingStep] : []),
  ];
  for (const step of toApply) {
    const idx = result.findIndex((item) => item.id === step.id);
    if (idx === -1) {
      result.push(step);
    } else {
      result[idx] = { ...result[idx]!, ...step };
    }
  }
  return result;
}

/**
 * Metadata from a server task snapshot that event fields don't carry (usage, agent id, prompt,
 * messages, interruption). Status/steps/output stay owned by the event reducers.
 */
function taskSnapshotMetadata(
  snapshot: (Partial<BackgroundTask> & { id?: string }) | undefined,
): Partial<BackgroundTask> {
  if (!snapshot) return {};
  const out: Partial<BackgroundTask> = {};
  if (snapshot.usage) out.usage = snapshot.usage;
  if (snapshot.agentId) out.agentId = snapshot.agentId;
  if (snapshot.prompt) out.prompt = snapshot.prompt;
  if (snapshot.subagentType) out.subagentType = snapshot.subagentType;
  if (snapshot.messages && snapshot.messages.length > 0) out.messages = snapshot.messages;
  if (snapshot.parentTaskId) out.parentTaskId = snapshot.parentTaskId;
  if (snapshot.resumedFrom) out.resumedFrom = snapshot.resumedFrom;
  if (snapshot.interrupted !== undefined) out.interrupted = snapshot.interrupted;
  if (snapshot.resumable !== undefined) out.resumable = snapshot.resumable;
  return out;
}

/** Main-agent activity (or turn end) that ends a turn's idle-waiting phase. */
const CLEARS_TURN_WAITING = new Set<StreamEvent["type"]>([
  "text_delta",
  "thinking_delta",
  "tool_call_started",
  "turn_steered",
  "turn_completed",
  "turn_failed",
  "turn_cancelled",
]);

/**
 * The stream without `removed` turns and everything that belongs to them (blocks, pending
 * plans, approvals, questions, lookups). Used for `thread_rewound` and right after a local
 * rewind; the event cursor and socket status are left alone.
 */
function withoutTurns(prev: ThreadStreamState, removed: ReadonlySet<string>): ThreadStreamState {
  const blocksById: Record<string, ChatBlock> = {};
  const blockOrder: string[] = [];
  for (const blockId of prev.blockOrder) {
    const blk = prev.blocksById[blockId];
    if (!blk || removed.has(blk.turnId)) continue;
    blocksById[blockId] = blk;
    blockOrder.push(blockId);
  }
  const turnsById: Record<string, TurnRecord> = {};
  const turnOrder: string[] = [];
  for (const turnId of prev.turnOrder) {
    if (removed.has(turnId)) continue;
    const turn = prev.turnsById[turnId];
    if (!turn) continue;
    turnsById[turnId] = turn;
    turnOrder.push(turnId);
  }
  const keep = (map: Record<string, string>) =>
    Object.fromEntries(
      Object.entries(map).filter(([, blockId]) => blockId in blocksById),
    );
  return {
    ...prev,
    blocksById,
    blockOrder,
    turnsById,
    turnOrder,
    activeTurnId:
      prev.activeTurnId && removed.has(prev.activeTurnId)
        ? null
        : prev.activeTurnId,
    pendingPlan:
      prev.pendingPlan && removed.has(prev.pendingPlan.turnId)
        ? null
        : prev.pendingPlan,
    pendingApprovals: Object.fromEntries(
      Object.entries(prev.pendingApprovals).filter(
        ([, blk]) => !removed.has(blk.turnId),
      ),
    ),
    pendingQuestions: Object.fromEntries(
      Object.entries(prev.pendingQuestions).filter(
        ([, blk]) => !removed.has(blk.turnId),
      ),
    ),
    activeTextBlockIdByTurn: keep(prev.activeTextBlockIdByTurn),
    activeThinkingBlockIdByTurn: keep(prev.activeThinkingBlockIdByTurn),
    toolCallBlockIdByCallId: keep(prev.toolCallBlockIdByCallId),
    planBlockIdByPlanId: keep(prev.planBlockIdByPlanId),
    approvalBlockIdByApprovalId: keep(prev.approvalBlockIdByApprovalId),
    questionBlockIdByQuestionId: keep(prev.questionBlockIdByQuestionId),
    taskBlockIdByTaskId: keep(prev.taskBlockIdByTaskId),
  };
}

export function reduceThreadEvent(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: StreamEvent,
): ThreadStreamState {
  // Strictly idempotent: ignore duplicate or out-of-date sequences.
  if (seq <= prev.lastAppliedSeq) {
    return prev;
  }
  const next = reduceThreadEventInner(prev, seq, ts, event);
  // Any main-agent output (or the end of the turn) also ends a retry back-off.
  if (!CLEARS_TURN_WAITING.has(event.type) || !("turnId" in event)) {
    return next;
  }
  const turnId = event.turnId;
  const turn = turnId ? next.turnsById[turnId] : undefined;
  if (
    !turnId ||
    !turn ||
    (turn.waitingOnTasks === undefined && turn.retrying === undefined)
  ) {
    return next;
  }
  const { waitingOnTasks: _cleared, retrying: _retrying, ...rest } = turn;
  return { ...next, turnsById: { ...next.turnsById, [turnId]: rest } };
}

function reduceThreadEventInner(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: StreamEvent,
): ThreadStreamState {
  switch (event.type) {
    case "machine_status": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      const { machineStatus: _prevStatus, ...rest } = existingTurn;
      const done = event.status === "ready";
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: done
            ? rest
            : {
                ...rest,
                machineStatus: { stage: event.status, message: event.message },
              },
        },
      };
    }
    case "sandbox_status": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      // Keep stage="ready" on the live turn so the Cloud footer reads Running until
      // cloud_sandbox.updated(busy: true) arrives; turn-view ignores ready/failed stages.
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: {
            ...existingTurn,
            sandboxStatus: {
              stage: event.status,
              message: event.message,
              sandboxId: event.sandboxId,
              startedFrom: event.startedFrom,
              requestId: event.requestId,
            },
          },
        },
      };
    }
    case "turn_retrying": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: {
            ...existingTurn,
            retrying: {
              attempt: event.attempt,
              maxRetries: event.maxRetries,
              errorStatus: event.errorStatus,
              retryAt:
                event.retryAt ??
                (event.retryAfterMs !== undefined
                  ? new Date(Date.parse(ts) + event.retryAfterMs).toISOString()
                  : undefined),
              message: event.message,
            },
          },
        },
      };
    }
    case "turn_waiting": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      const waitingOn = event.waitingOn ?? 0;
      const { waitingOnTasks: _previous, ...rest } = existingTurn;
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]:
            waitingOn > 0 ? { ...rest, waitingOnTasks: waitingOn } : rest,
        },
      };
    }

    case "turn_started": {
      const existingTurn = prev.turnsById[event.turnId];
      // Replace any pending optimistic placeholder turns once the real turn_started arrives.
      let optimisticAttachments: TurnAttachment[] | undefined;
      let optimisticIntent: TurnRecord["intent"];
      let nextTurnsById = prev.turnsById;
      let nextTurnOrder = prev.turnOrder;
      // A workstream turn started by another member (TON-228) is not this person's send: their
      // optimistic bubble stays (the send answers with a queued message and removes it).
      const otherSender =
        Boolean(event.senderUserId) &&
        prev.turnOrder.some((id) => {
          if (!id.startsWith("optimistic-")) return false;
          const sender = prev.turnsById[id]?.senderUserId;
          return Boolean(sender) && sender !== event.senderUserId;
        });
      const hasOptimistic = !otherSender && prev.turnOrder.some((id) => id.startsWith("optimistic-"));
      if (hasOptimistic) {
        nextTurnsById = { ...prev.turnsById };
        nextTurnOrder = prev.turnOrder.filter((id) => {
          if (!id.startsWith("optimistic-")) return true;
          const opt = nextTurnsById[id];
          if (opt?.attachments && opt.attachments.length > 0 && !optimisticAttachments) {
            optimisticAttachments = opt.attachments;
          }
          if (opt?.intent && !optimisticIntent) optimisticIntent = opt.intent;
          delete nextTurnsById[id];
          return false;
        });
      }
      const turn: TurnRecord = {
        id: event.turnId,
        threadId: prev.threadId,
        turnIndex: existingTurn?.turnIndex,
        userMessage: event.userMessage ?? existingTurn?.userMessage ?? "",
        attachments: existingTurn?.attachments ?? optimisticAttachments,
        source: event.source ?? existingTurn?.source,
        intent: event.intent ?? existingTurn?.intent ?? optimisticIntent,
        senderUserId: event.senderUserId ?? existingTurn?.senderUserId,
        harness: event.harness ?? existingTurn?.harness ?? "claude-code",
        modelKey: event.modelKey ?? existingTurn?.modelKey ?? "",
        routeId: event.routeId ?? existingTurn?.routeId ?? "",
        effort: event.effort ?? existingTurn?.effort,
        fastMode: event.fastMode ?? existingTurn?.fastMode,
        planMode: event.planMode ?? existingTurn?.planMode,
        permissionMode: existingTurn?.permissionMode,
        status: "running",
        usage: existingTurn?.usage,
        steers: existingTurn?.steers,
        startedAt: event.startedAt ?? existingTurn?.startedAt ?? ts,
      };
      const isNewTurn = !nextTurnsById[event.turnId];
      const turnOrder = isNewTurn
        ? [...nextTurnOrder, event.turnId]
        : nextTurnOrder;
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...nextTurnsById,
          [event.turnId]: turn,
        },
        turnOrder,
        totalTurns: isNewTurn
          ? Math.max(prev.totalTurns + 1, turnOrder.length)
          : Math.max(prev.totalTurns, turnOrder.length),
        activeTurnId: event.turnId,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          prev.pendingQuestions,
          prev.pendingPlan,
          event.turnId,
          "running",
        ),
      };
    }

    case "text_delta": {
      const closedThinking = closeOpenTurnStreams(
        prev,
        event.turnId,
        ts,
        false,
        true,
      );
      let blocksById = closedThinking.blocksById;
      let blockOrder = prev.blockOrder;
      let activeTextBlockIdByTurn = closedThinking.activeTextBlockIdByTurn;

      const candidateId =
        event.blockId ?? activeTextBlockIdByTurn[event.turnId];
      const existing = candidateId ? blocksById[candidateId] : undefined;

      if (existing && existing.kind === "text") {
        const updated: TextBlock = {
          ...existing,
          content: existing.content + event.delta,
          streaming: true,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
        if (activeTextBlockIdByTurn[event.turnId] !== existing.id) {
          activeTextBlockIdByTurn = {
            ...activeTextBlockIdByTurn,
            [event.turnId]: existing.id,
          };
        }
      } else {
        // Close any stale open text block for this turn if explicit blockId changed.
        if (
          activeTextBlockIdByTurn[event.turnId] &&
          activeTextBlockIdByTurn[event.turnId] !== candidateId
        ) {
          blocksById = finalizeStreamingBlock(
            blocksById,
            activeTextBlockIdByTurn[event.turnId],
            ts,
          );
        }
        const id = event.blockId ?? `text-${event.turnId}-${seq}`;
        const block: TextBlock = {
          id,
          turnId: event.turnId,
          seq,
          kind: "text",
          content: event.delta,
          streaming: true,
          createdAt: ts,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [id]: block,
        };
        if (!(id in prev.blocksById)) {
          blockOrder = [...blockOrder, id];
        }
        activeTextBlockIdByTurn = {
          ...activeTextBlockIdByTurn,
          [event.turnId]: id,
        };
      }

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        blockOrder,
        activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn:
          closedThinking.activeThinkingBlockIdByTurn,
      };
    }

    case "thinking_delta": {
      const closedText = closeOpenTurnStreams(
        prev,
        event.turnId,
        ts,
        true,
        false,
      );
      let blocksById = closedText.blocksById;
      let blockOrder = prev.blockOrder;
      let activeThinkingBlockIdByTurn =
        closedText.activeThinkingBlockIdByTurn;

      const candidateId =
        event.blockId ?? activeThinkingBlockIdByTurn[event.turnId];
      const existing = candidateId ? blocksById[candidateId] : undefined;

      if (existing && existing.kind === "thinking") {
        const updated: ThinkingBlock = {
          ...existing,
          content: existing.content + event.delta,
          title: event.title ?? existing.title,
          streaming: true,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
        if (activeThinkingBlockIdByTurn[event.turnId] !== existing.id) {
          activeThinkingBlockIdByTurn = {
            ...activeThinkingBlockIdByTurn,
            [event.turnId]: existing.id,
          };
        }
      } else {
        const id = event.blockId ?? `thinking-${event.turnId}-${seq}`;
        const block: ThinkingBlock = {
          id,
          turnId: event.turnId,
          seq,
          kind: "thinking",
          content: event.delta,
          title: event.title,
          streaming: true,
          createdAt: ts,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [id]: block,
        };
        if (!(id in prev.blocksById)) {
          blockOrder = [...blockOrder, id];
        }
        activeThinkingBlockIdByTurn = {
          ...activeThinkingBlockIdByTurn,
          [event.turnId]: id,
        };
      }

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        blockOrder,
        activeTextBlockIdByTurn: closedText.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn,
      };
    }

    case "thinking_done": {
      const candidateId =
        event.blockId ?? prev.activeThinkingBlockIdByTurn[event.turnId];
      const existing = candidateId ? prev.blocksById[candidateId] : undefined;

      let blocksById = prev.blocksById;
      if (existing && existing.kind === "thinking") {
        const durationMs =
          event.durationMs ??
          existing.durationMs ??
          computeDurationMs(existing.createdAt, ts);
        const updated: ThinkingBlock = {
          ...existing,
          title: event.title ?? existing.title,
          durationMs,
          streaming: false,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const nextActiveThinking = { ...prev.activeThinkingBlockIdByTurn };
      delete nextActiveThinking[event.turnId];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        activeThinkingBlockIdByTurn: nextActiveThinking,
      };
    }

    case "tool_call_started": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.toolCallBlockIdByCallId[event.callId] ??
        `tool-${event.callId}`;
      const existing = closed.blocksById[id];
      const block: ToolCallBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "tool_call",
        callId: event.callId,
        toolName: event.toolName,
        category: event.category ?? inferToolCategory(event.toolName),
        ...(event.toolKind ? { toolKind: event.toolKind } : {}),
        ...(event.display ? { display: event.display } : {}),
        status: "running",
        input: event.input ?? {},
        startedAt: event.startedAt ?? ts,
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        toolCallBlockIdByCallId: {
          ...prev.toolCallBlockIdByCallId,
          [event.callId]: id,
        },
      };
    }

    case "tool_call_delta": {
      const id = event.blockId ?? prev.toolCallBlockIdByCallId[event.callId];
      const existing = id ? prev.blocksById[id] : undefined;
      if (!existing || existing.kind !== "tool_call") {
        return {
          ...prev,
          lastAppliedSeq: seq,
        };
      }

      let nextInput = existing.input;
      if (event.input !== undefined) {
        nextInput = { ...existing.input, ...event.input };
      }
      if (event.inputDelta !== undefined) {
        const prevPartial =
          typeof nextInput._partialInput === "string"
            ? nextInput._partialInput
            : "";
        nextInput = {
          ...nextInput,
          _partialInput: prevPartial + event.inputDelta,
        };
      }

      let nextOutput = existing.output;
      if (event.outputDelta !== undefined) {
        if (typeof existing.output === "string") {
          nextOutput = existing.output + event.outputDelta;
        } else if (existing.output === undefined) {
          nextOutput = event.outputDelta;
        }
      }

      const updated: ToolCallBlock = {
        ...existing,
        input: nextInput,
        output: nextOutput,
        status: event.status ?? existing.status,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [existing.id]: updated,
        },
      };
    }

    case "tool_call_completed": {
      const id = event.blockId ?? prev.toolCallBlockIdByCallId[event.callId];
      const existing = id ? prev.blocksById[id] : undefined;
      if (!existing || existing.kind !== "tool_call") {
        return {
          ...prev,
          lastAppliedSeq: seq,
        };
      }

      const nextStatus =
        event.status ?? (event.error ? "error" : "completed");
      const updated: ToolCallBlock = {
        ...existing,
        status: nextStatus,
        output: event.output !== undefined ? event.output : existing.output,
        error: event.error ?? existing.error,
        completedAt: event.completedAt ?? ts,
        diff: event.diff ?? existing.diff,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [existing.id]: updated,
        },
      };
    }

    case "diff_snapshot": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, false);
      const id = event.blockId ?? `diff-${event.turnId}-${seq}`;
      const existing = closed.blocksById[id];
      const block: DiffBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "diff",
        files: event.files,
        totalAdditions: event.totalAdditions,
        totalDeletions: event.totalDeletions,
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
      };
    }

    case "plan_proposed": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      let blocksById = closed.blocksById;
      // A plan the agent carried on with by itself is a record, not a review request.
      const proceeding = event.status === "proceeding";

      if (!proceeding && prev.pendingPlan && prev.pendingPlan.planId !== event.planId) {
        const oldPlanBlock = blocksById[prev.pendingPlan.id];
        if (oldPlanBlock && oldPlanBlock.kind === "plan") {
          blocksById = {
            ...blocksById,
            [oldPlanBlock.id]: {
              ...oldPlanBlock,
              status: "superseded",
              updatedAt: ts,
            },
          };
        }
      }

      const id =
        event.blockId ??
        prev.planBlockIdByPlanId[event.planId] ??
        `plan-${event.planId}`;
      const existing = blocksById[id];
      const block: PlanBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "plan",
        planId: event.planId,
        title: event.title,
        overview: event.overview,
        markdown: event.markdown,
        status: proceeding ? "proceeding" : "proposed",
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        planBlockIdByPlanId: {
          ...prev.planBlockIdByPlanId,
          [event.planId]: id,
        },
        pendingPlan: proceeding ? prev.pendingPlan : block,
        status: proceeding
          ? prev.status
          : deriveThreadStatus(
              prev.pendingApprovals,
              prev.pendingQuestions,
              block,
              prev.activeTurnId,
              "awaiting_plan",
            ),
      };
    }

    case "plan_decided": {
      const id = event.blockId ?? prev.planBlockIdByPlanId[event.planId];
      const existing = id ? prev.blocksById[id] : undefined;
      let blocksById = prev.blocksById;

      if (existing && existing.kind === "plan") {
        const updated: PlanBlock = {
          ...existing,
          status: event.status,
          markdown: event.markdown ?? existing.markdown,
          feedback: event.feedback ?? existing.feedback,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const pendingPlan =
        prev.pendingPlan?.planId === event.planId ? null : prev.pendingPlan;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        pendingPlan,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          prev.pendingQuestions,
          pendingPlan,
          prev.activeTurnId,
        ),
      };
    }

    case "approval_requested": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.approvalBlockIdByApprovalId[event.approvalId] ??
        `approval-${event.approvalId}`;
      const existing = closed.blocksById[id];
      const block: ApprovalBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "approval",
        approvalId: event.approvalId,
        callId: event.callId,
        toolName: event.toolName,
        reason: event.reason,
        input: event.input ?? {},
        status: "pending",
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];
      const pendingApprovals = {
        ...prev.pendingApprovals,
        [event.approvalId]: block,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        approvalBlockIdByApprovalId: {
          ...prev.approvalBlockIdByApprovalId,
          [event.approvalId]: id,
        },
        pendingApprovals,
        status: "awaiting_approval",
      };
    }

    case "approval_resolved": {
      const id =
        event.blockId ?? prev.approvalBlockIdByApprovalId[event.approvalId];
      const existing = id ? prev.blocksById[id] : undefined;
      let blocksById = prev.blocksById;

      if (existing && existing.kind === "approval") {
        const updated: ApprovalBlock = {
          ...existing,
          status: event.status,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const callId =
        event.callId ??
        (existing && existing.kind === "approval"
          ? existing.callId
          : undefined);
      if (event.status === "denied" && callId) {
        const toolBlockId = prev.toolCallBlockIdByCallId[callId];
        const toolBlock = toolBlockId ? blocksById[toolBlockId] : undefined;
        if (
          toolBlock &&
          toolBlock.kind === "tool_call" &&
          toolBlock.status === "running"
        ) {
          blocksById = {
            ...blocksById,
            [toolBlock.id]: {
              ...toolBlock,
              status: "denied",
              completedAt: ts,
              updatedAt: ts,
            },
          };
        }
      }

      const pendingApprovals = { ...prev.pendingApprovals };
      delete pendingApprovals[event.approvalId];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        pendingApprovals,
        status: deriveThreadStatus(
          pendingApprovals,
          prev.pendingQuestions,
          prev.pendingPlan,
          prev.activeTurnId,
        ),
      };
    }

    case "question_requested": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.questionBlockIdByQuestionId[event.questionId] ??
        `question-${event.questionId}`;
      const existing = closed.blocksById[id];
      const block: QuestionBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "question",
        questionId: event.questionId,
        questions: event.questions,
        status: "pending",
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];
      const pendingQuestions = {
        ...prev.pendingQuestions,
        [event.questionId]: block,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        questionBlockIdByQuestionId: {
          ...prev.questionBlockIdByQuestionId,
          [event.questionId]: id,
        },
        pendingQuestions,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          prev.activeTurnId,
          "awaiting_question",
        ),
      };
    }

    case "question_answered": {
      const id =
        event.blockId ?? prev.questionBlockIdByQuestionId[event.questionId];
      const existing = id ? prev.blocksById[id] : undefined;
      let blocksById = prev.blocksById;

      if (existing && existing.kind === "question") {
        const updated: QuestionBlock = {
          ...existing,
          status: event.status ?? "answered",
          answers: event.answers ?? existing.answers,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const pendingQuestions = { ...prev.pendingQuestions };
      delete pendingQuestions[event.questionId];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        pendingQuestions,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          prev.activeTurnId,
        ),
      };
    }

    case "rate_limit_updated": {
      return {
        ...prev,
        lastAppliedSeq: seq,
        rateLimit: {
          provider: event.provider,
          targetId: event.targetId,
          quota: event.quota,
          windows: event.windows,
          retryAfterMs: event.retryAfterMs,
          message: event.message,
          updatedAt: ts,
        },
      };
    }

    case "turn_usage": {
      const incoming = normalizeUsageEvent(event);
      const existingTurn = prev.turnsById[event.turnId];
      const mergedUsage: TurnUsage = existingTurn?.usage
        ? {
            ...existingTurn.usage,
            ...Object.fromEntries(
              Object.entries(incoming).filter(([, v]) => v !== undefined),
            ),
            inputTokens: incoming.inputTokens || existingTurn.usage.inputTokens,
            outputTokens:
              incoming.outputTokens || existingTurn.usage.outputTokens,
          }
        : incoming;

      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              usage: mergedUsage,
            },
          }
        : prev.turnsById;

      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById,
        lastUsage: mergedUsage,
      };
    }

    case "turn_completed": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const existingTurn = prev.turnsById[event.turnId];
      const usage: TurnUsage | undefined = event.usage
        ? existingTurn?.usage
          ? {
              ...existingTurn.usage,
              ...event.usage,
            }
          : { ...event.usage }
        : existingTurn?.usage;
      const completedAt = event.completedAt ?? ts;
      let blocksById = closed.blocksById;
      const pendingQuestions = { ...prev.pendingQuestions };
      // A planning turn ended by its plan decision (TON-92): its open approvals can no longer
      // be answered.
      const planDecided = event.stopReason === "plan_decided";
      const pendingApprovals = planDecided
        ? { ...prev.pendingApprovals }
        : prev.pendingApprovals;

      for (const blockId of prev.blockOrder) {
        const blk = blocksById[blockId];
        if (!blk || blk.turnId !== event.turnId) continue;
        if (blk.kind === "tool_call" && blk.status === "running") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "completed",
              completedAt,
              updatedAt: ts,
            },
          };
        } else if (
          blk.kind === "task" &&
          (blk.task.status === "running" || blk.task.status === "waiting")
        ) {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              task: {
                ...blk.task,
                status: "completed",
                liveActivity: undefined,
                completedAt,
                durationMs:
                  blk.task.durationMs ??
                  computeDurationMs(blk.task.startedAt, completedAt),
              },
              updatedAt: ts,
            },
          };
        } else if (planDecided && blk.kind === "approval" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: { ...blk, status: "expired", updatedAt: ts },
          };
          delete pendingApprovals[blk.approvalId];
        } else if (blk.kind === "question" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "skipped",
              updatedAt: ts,
            },
          };
          delete pendingQuestions[blk.questionId];
        }
      }

      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              status: "completed" as const,
              completedAt,
              durationMs:
                event.durationMs ??
                existingTurn.durationMs ??
                computeDurationMs(existingTurn.startedAt, completedAt),
              usage,
            },
          }
        : prev.turnsById;

      const activeTurnId =
        prev.activeTurnId === event.turnId ? null : prev.activeTurnId;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        turnsById,
        pendingApprovals,
        pendingQuestions,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        activeTurnId,
        lastUsage: usage ?? prev.lastUsage,
        status: deriveThreadStatus(
          pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          activeTurnId,
          "idle",
        ),
      };
    }

    case "turn_failed": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const completedAt = event.completedAt ?? ts;
      let blocksById = closed.blocksById;
      const pendingQuestions = { ...prev.pendingQuestions };

      // Mark any still-running tool calls and background tasks for this turn as errored.
      for (const blockId of prev.blockOrder) {
        const blk = blocksById[blockId];
        if (!blk || blk.turnId !== event.turnId) continue;
        if (blk.kind === "tool_call" && blk.status === "running") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "error",
              completedAt,
              updatedAt: ts,
            },
          };
        } else if (
          blk.kind === "task" &&
          (blk.task.status === "running" || blk.task.status === "waiting")
        ) {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              task: {
                ...blk.task,
                status: "error",
                liveActivity: undefined,
                completedAt,
                durationMs:
                  blk.task.durationMs ??
                  computeDurationMs(blk.task.startedAt, completedAt),
              },
              updatedAt: ts,
            },
          };
        } else if (blk.kind === "question" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "skipped",
              updatedAt: ts,
            },
          };
          delete pendingQuestions[blk.questionId];
        }
      }

      const errorId = `error-${event.turnId}-${seq}`;
      const errorBlock: ErrorBlock = {
        id: errorId,
        turnId: event.turnId,
        seq,
        kind: "error",
        code: event.code ?? "turn_failed",
        message: event.message,
        createdAt: ts,
        updatedAt: ts,
      };
      blocksById = {
        ...blocksById,
        [errorId]: errorBlock,
      };
      const blockOrder = [...prev.blockOrder, errorId];

      const existingTurn = prev.turnsById[event.turnId];
      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              status: "failed" as const,
              errorCode: event.code ?? "turn_failed",
              errorMessage: event.message,
              completedAt,
              durationMs: computeDurationMs(existingTurn.startedAt, completedAt),
            },
          }
        : prev.turnsById;

      const activeTurnId =
        prev.activeTurnId === event.turnId ? null : prev.activeTurnId;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        blockOrder,
        turnsById,
        pendingQuestions,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        activeTurnId,
        status: "error",
      };
    }

    case "turn_cancelled": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const completedAt = event.completedAt ?? ts;
      let blocksById = closed.blocksById;
      const pendingApprovals = { ...prev.pendingApprovals };
      const pendingQuestions = { ...prev.pendingQuestions };

      for (const blockId of prev.blockOrder) {
        const blk = blocksById[blockId];
        if (!blk || blk.turnId !== event.turnId) continue;

        if (blk.kind === "tool_call" && blk.status === "running") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "cancelled",
              completedAt,
              updatedAt: ts,
            },
          };
        } else if (
          blk.kind === "task" &&
          (blk.task.status === "running" || blk.task.status === "waiting")
        ) {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              task: {
                ...blk.task,
                status: "stopped",
                liveActivity: undefined,
                completedAt,
                durationMs:
                  blk.task.durationMs ??
                  computeDurationMs(blk.task.startedAt, completedAt),
              },
              updatedAt: ts,
            },
          };
        } else if (blk.kind === "approval" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "expired",
              updatedAt: ts,
            },
          };
          delete pendingApprovals[blk.approvalId];
        } else if (blk.kind === "question" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "skipped",
              updatedAt: ts,
            },
          };
          delete pendingQuestions[blk.questionId];
        }
      }

      const existingTurn = prev.turnsById[event.turnId];
      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              status: "cancelled" as const,
              ...(event.code
                ? { errorCode: event.code, errorMessage: event.message }
                : {}),
              completedAt,
              durationMs: computeDurationMs(existingTurn.startedAt, completedAt),
            },
          }
        : prev.turnsById;

      const activeTurnId =
        prev.activeTurnId === event.turnId ? null : prev.activeTurnId;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        turnsById,
        pendingApprovals,
        pendingQuestions,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        activeTurnId,
        status: deriveThreadStatus(
          pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          activeTurnId,
          "idle",
        ),
      };
    }

    case "steer_cancelled": {
      // Queued steer rows live in the view layer; just advance the cursor.
      return { ...prev, lastAppliedSeq: seq };
    }

    case "thread_rewound": {
      const removed = new Set(event.removedTurnIds);
      if (removed.size === 0) {
        return { ...prev, lastAppliedSeq: seq };
      }
      return { ...withoutTurns(prev, removed), lastAppliedSeq: seq };
    }

    case "turn_steered": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return {
          ...prev,
          lastAppliedSeq: seq,
        };
      }
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const rawText = event.steerText || event.text || "";
      const steerText = rawText.trim();
      const id = event.steerId
        ? `steer-${event.steerId}`
        : `steer-${event.turnId}-${seq}`;
      const existingSteer = closed.blocksById[id];
      const alreadyRecordedById = Boolean(event.steerId && existingSteer);

      const textKey = `${event.turnId}:${steerText}`;
      const mergedAtt: TurnAttachment[] = [];
      if (event.mergedSteerIds && event.mergedSteerIds.length > 0) {
        for (const mid of event.mergedSteerIds) {
          const list = prev.steerAttachmentsByKey[mid];
          if (list) mergedAtt.push(...list);
        }
      }
      const resolvedAttachments =
        event.attachments && event.attachments.length > 0
          ? event.attachments
          : mergedAtt.length > 0
            ? mergedAtt
            : (event.steerId
                ? prev.steerAttachmentsByKey[event.steerId]
                : undefined) ??
              prev.steerAttachmentsByKey[textKey] ??
              (existingSteer?.kind === "steer"
                ? existingSteer.attachments
                : undefined);

      const prevSteers = existingTurn.steers ?? [];
      const nextSteers = alreadyRecordedById
        ? prevSteers
        : [...prevSteers, rawText];

      const steerBlock: SteerBlock = {
        id,
        turnId: event.turnId,
        seq: existingSteer ? existingSteer.seq : seq,
        kind: "steer",
        steerId: event.steerId,
        mergedSteerIds: event.mergedSteerIds,
        text: steerText || rawText,
        steerText: steerText || rawText,
        attachments: resolvedAttachments,
        source:
          event.source ??
          (existingSteer?.kind === "steer" ? existingSteer.source : undefined),
        intent:
          event.intent ??
          (existingSteer?.kind === "steer" ? existingSteer.intent : undefined),
        createdAt: existingSteer?.createdAt ?? ts,
        updatedAt: ts,
      };
      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: steerBlock,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: {
            ...existingTurn,
            steers: nextSteers,
          },
        },
      };
    }

    case "task_started": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.taskBlockIdByTaskId[event.taskId] ??
        `task-${event.taskId}`;
      const existing = closed.blocksById[id];
      const existingTask =
        existing && existing.kind === "task" ? existing.task : undefined;

      const task: BackgroundTask = {
        taskId: event.taskId,
        kind: event.kind ?? existingTask?.kind ?? "subagent",
        title: event.title || existingTask?.title || event.taskId,
        role: event.role ?? existingTask?.role,
        model: event.model ?? existingTask?.model,
        command: event.command ?? existingTask?.command,
        cwd: event.cwd ?? existingTask?.cwd,
        status: "running",
        liveActivity: event.liveActivity ?? existingTask?.liveActivity,
        output: existingTask?.output,
        steps: existingTask?.steps,
        startedAt: event.startedAt ?? existingTask?.startedAt ?? ts,
        ...taskSnapshotMetadata(existingTask),
        ...taskSnapshotMetadata(event.task),
      };

      const block: TaskBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "task",
        task,
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        taskBlockIdByTaskId: {
          ...prev.taskBlockIdByTaskId,
          [event.taskId]: id,
        },
      };
    }

    case "task_updated": {
      const id =
        event.blockId ??
        prev.taskBlockIdByTaskId[event.taskId] ??
        `task-${event.taskId}`;
      const existing = prev.blocksById[id];

      if (existing && existing.kind === "task") {
        let nextOutput = existing.task.output;
        if (event.output !== undefined) {
          nextOutput = event.output;
        } else if (event.outputDelta !== undefined) {
          nextOutput = (existing.task.output ?? "") + event.outputDelta;
        }

        const updatedTask: BackgroundTask = {
          ...existing.task,
          status: event.status ?? existing.task.status,
          title: event.title ?? existing.task.title,
          role: event.role ?? existing.task.role,
          model: event.model ?? existing.task.model,
          liveActivity:
            event.liveActivity !== undefined
              ? event.liveActivity
              : existing.task.liveActivity,
          output: nextOutput,
          steps: mergeTaskSteps(existing.task.steps, event.step, event.steps),
          ...taskSnapshotMetadata(event.task),
        };

        const updatedBlock: TaskBlock = {
          ...existing,
          task: updatedTask,
          updatedAt: ts,
        };

        return {
          ...prev,
          lastAppliedSeq: seq,
          blocksById: {
            ...prev.blocksById,
            [existing.id]: updatedBlock,
          },
        };
      }

      // Tolerate task_updated arriving before task_started
      const block: TaskBlock = {
        id,
        turnId: event.turnId,
        seq,
        kind: "task",
        task: {
          taskId: event.taskId,
          kind: "subagent",
          title: event.title ?? event.taskId,
          role: event.role,
          model: event.model,
          status: event.status ?? "running",
          liveActivity: event.liveActivity,
          output: event.output ?? event.outputDelta,
          steps: mergeTaskSteps(undefined, event.step, event.steps),
          startedAt: ts,
        },
        createdAt: ts,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [id]: block,
        },
        blockOrder: [...prev.blockOrder, id],
        taskBlockIdByTaskId: {
          ...prev.taskBlockIdByTaskId,
          [event.taskId]: id,
        },
      };
    }

    case "task_completed": {
      const id =
        event.blockId ??
        prev.taskBlockIdByTaskId[event.taskId] ??
        `task-${event.taskId}`;
      const existing = prev.blocksById[id];
      const completedAt = event.completedAt ?? ts;
      const nextStatus = event.status ?? (event.error ? "error" : "completed");

      if (existing && existing.kind === "task") {
        const updatedTask: BackgroundTask = {
          ...existing.task,
          status: nextStatus,
          liveActivity:
            event.liveActivity !== undefined
              ? event.liveActivity
              : existing.task.liveActivity,
          output:
            event.output !== undefined ? event.output : existing.task.output,
          error: event.error ?? existing.task.error,
          exitCode:
            event.exitCode !== undefined
              ? event.exitCode
              : existing.task.exitCode,
          completedAt,
          durationMs:
            event.durationMs ??
            existing.task.durationMs ??
            computeDurationMs(existing.task.startedAt, completedAt),
          ...taskSnapshotMetadata(event.task),
        };

        const updatedBlock: TaskBlock = {
          ...existing,
          task: updatedTask,
          updatedAt: ts,
        };

        return {
          ...prev,
          lastAppliedSeq: seq,
          blocksById: {
            ...prev.blocksById,
            [existing.id]: updatedBlock,
          },
        };
      }

      const block: TaskBlock = {
        id,
        turnId: event.turnId,
        seq,
        kind: "task",
        task: {
          taskId: event.taskId,
          kind: "subagent",
          title: event.taskId,
          status: nextStatus,
          liveActivity: event.liveActivity,
          output: event.output,
          error: event.error,
          exitCode: event.exitCode,
          startedAt: ts,
          completedAt,
          durationMs: event.durationMs,
        },
        createdAt: ts,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [id]: block,
        },
        blockOrder: [...prev.blockOrder, id],
        taskBlockIdByTaskId: {
          ...prev.taskBlockIdByTaskId,
          [event.taskId]: id,
        },
      };
    }
  }
}

/** Threads kept in memory; older ones are rebuilt from a snapshot or the network. */
export const MAX_RETAINED_THREADS = 20;

/** A live or streaming turn: its state can't be rebuilt from a snapshot. */
function isThreadBusy(state: ThreadStreamState): boolean {
  if (state.activeTurnId) return true;
  if (state.status === "running") return true;
  return (
    Object.keys(state.activeTextBlockIdByTurn).length > 0 ||
    Object.keys(state.activeThinkingBlockIdByTurn).length > 0
  );
}

/** Move `threadId` to the most-recent end. */
function touchRecent(recent: readonly string[], threadId: string): string[] {
  const next = recent.filter((id) => id !== threadId);
  next.push(threadId);
  return next;
}

/**
 * Drop the least recently opened threads beyond `max`, never the active thread, the
 * most recently touched one, nor one with a live or streaming turn. Pure.
 */
export function evictRetainedThreads(
  threads: Record<string, ThreadStreamState>,
  recent: readonly string[],
  activeThreadId: string | null,
  max: number = MAX_RETAINED_THREADS,
): { threads: Record<string, ThreadStreamState>; recentThreadIds: string[] } {
  const ordered = recent.filter((id) => id in threads);
  for (const id of Object.keys(threads)) {
    if (!ordered.includes(id)) ordered.unshift(id);
  }
  let excess = ordered.length - max;
  if (excess <= 0) {
    return { threads, recentThreadIds: ordered.length === recent.length ? [...recent] : ordered };
  }
  const evicted = new Set<string>();
  const newest = ordered[ordered.length - 1];
  for (const id of ordered) {
    if (excess <= 0) break;
    const state = threads[id];
    if (!state || id === activeThreadId || id === newest || isThreadBusy(state)) continue;
    evicted.add(id);
    excess -= 1;
  }
  if (evicted.size === 0) return { threads, recentThreadIds: ordered };
  const nextThreads: Record<string, ThreadStreamState> = {};
  for (const [id, state] of Object.entries(threads)) {
    if (!evicted.has(id)) nextThreads[id] = state;
  }
  return { threads: nextThreads, recentThreadIds: ordered.filter((id) => !evicted.has(id)) };
}

export const useThreadStreamStore = create<ThreadStreamStore>((set) => ({
  threads: {},
  recentThreadIds: [],
  activeThreadId: null,

  setActiveThread: (threadId) =>
    set((store) => {
      if (!threadId) {
        return store.activeThreadId === null ? store : { activeThreadId: null };
      }
      const recent = touchRecent(store.recentThreadIds, threadId);
      const evicted = evictRetainedThreads(store.threads, recent, threadId);
      return { activeThreadId: threadId, ...evicted };
    }),

  hydrate: (threadId, detail, options) =>
    set((store) => {
      const existing = store.threads[threadId];
      const existingWsStatus = existing?.wsStatus ?? "idle";
      const fromSnapshot = Boolean(options?.fromSnapshot);
      const next = hydrateThreadState(
        threadId,
        detail,
        existingWsStatus,
        existing?.hydratedFromSnapshot ? snapshotCarryOver(existing) : existing,
      );
      if (fromSnapshot) next.hydratedFromSnapshot = true;
      const threads = { ...store.threads, [threadId]: next };
      if (existing) return { threads };
      // A thread new to memory (opened, prefetched): keep the retained set bounded.
      return evictRetainedThreads(
        threads,
        touchRecent(store.recentThreadIds, threadId),
        store.activeThreadId,
      );
    }),

  prependHistory: (threadId, page) =>
    set((store) => {
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      const next = prependHistoryToState(prev, page);
      return {
        threads: {
          ...store.threads,
          [threadId]: next,
        },
      };
    }),

  applyEvent: (threadId, seq, ts, event) =>
    set((store) => {
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      const next = reduceThreadEvent(prev, seq, ts, event);
      if (next === prev && threadId in store.threads) {
        return store;
      }
      return {
        threads: {
          ...store.threads,
          [threadId]: next,
        },
      };
    }),

  applyEventsBatch: (threadId, events) =>
    set((store) => {
      if (events.length === 0) return store;
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      let cur = prev;
      for (const item of events) {
        cur = reduceThreadEvent(cur, item.seq, item.ts, item.event);
      }
      if (cur === prev && threadId in store.threads) {
        return store;
      }
      return {
        threads: {
          ...store.threads,
          [threadId]: cur,
        },
      };
    }),

  applyServerMessage: (threadId, message) => {
    if (message.type === "event") {
      useThreadStreamStore
        .getState()
        .applyEvent(threadId, message.seq, message.ts, message.event);
    }
  },

  setWsStatus: (threadId, wsStatus) =>
    set((store) => {
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      if (prev.wsStatus === wsStatus && threadId in store.threads) {
        return store;
      }
      return {
        threads: {
          ...store.threads,
          [threadId]: {
            ...prev,
            wsStatus,
          },
        },
      };
    }),

  addOptimisticTurn: (threadId, turn) =>
    set((store) => {
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      const exists = turn.id in prev.turnsById;
      // Never clobber an already-running real turn's activeTurnId with an optimistic placeholder.
      const hasRealActive =
        Boolean(prev.activeTurnId) && !prev.activeTurnId!.startsWith("optimistic-");
      return {
        threads: {
          ...store.threads,
          [threadId]: {
            ...prev,
            turnsById: {
              ...prev.turnsById,
              [turn.id]: turn,
            },
            turnOrder: exists ? prev.turnOrder : [...prev.turnOrder, turn.id],
            activeTurnId: hasRealActive ? prev.activeTurnId : turn.id,
            status: "running",
          },
        },
      };
    }),

  removeOptimisticTurn: (threadId, tempId, restoreActiveTurnId) =>
    set((store) => {
      const prev = store.threads[threadId];
      if (!prev || !(tempId in prev.turnsById)) return store;
      const nextTurns = { ...prev.turnsById };
      delete nextTurns[tempId];
      const nextOrder = prev.turnOrder.filter((id) => id !== tempId);
      const wasActive = prev.activeTurnId === tempId;
      let fallbackActive: string | null = restoreActiveTurnId ?? null;
      if (!fallbackActive && wasActive) {
        for (let i = nextOrder.length - 1; i >= 0; i -= 1) {
          const id = nextOrder[i]!;
          const t = nextTurns[id];
          if (t && (t.status === "running" || t.status === "queued")) {
            fallbackActive = id;
            break;
          }
        }
      }
      const nextActiveTurnId = wasActive ? fallbackActive : prev.activeTurnId;
      return {
        threads: {
          ...store.threads,
          [threadId]: {
            ...prev,
            turnsById: nextTurns,
            turnOrder: nextOrder,
            activeTurnId: nextActiveTurnId,
            status: nextActiveTurnId ? "running" : wasActive ? "idle" : prev.status,
          },
        },
      };
    }),

  replaceOptimisticTurn: (threadId, tempId, realTurn) =>
    set((store) => {
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      const opt = prev.turnsById[tempId];
      const nextTurns = { ...prev.turnsById };
      delete nextTurns[tempId];
      const existingReal = nextTurns[realTurn.id];
      nextTurns[realTurn.id] = {
        ...realTurn,
        // The send response may not carry the sender; keep the one turn_started or the
        // optimistic bubble already had (workstreams draw it, TON-228).
        senderUserId: realTurn.senderUserId ?? existingReal?.senderUserId ?? opt?.senderUserId,
        attachments:
          realTurn.attachments ?? existingReal?.attachments ?? opt?.attachments,
      };
      const baseOrder = prev.turnOrder.filter((id) => id !== tempId);
      const nextOrder = baseOrder.includes(realTurn.id)
        ? baseOrder
        : [...baseOrder, realTurn.id];
      return {
        threads: {
          ...store.threads,
          [threadId]: {
            ...prev,
            turnsById: nextTurns,
            turnOrder: nextOrder,
            activeTurnId: realTurn.id,
            status: "running",
          },
        },
      };
    }),

  rememberSteerAttachments: (threadId, keys, attachments) =>
    set((store) => {
      if (keys.length === 0 || attachments.length === 0) return store;
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      const nextMap = { ...prev.steerAttachmentsByKey };
      const list = [...attachments];
      for (const k of keys) {
        if (k) nextMap[k] = list;
      }
      // Also backfill any already-arrived steer block matched by steerId
      let nextBlocks = prev.blocksById;
      for (const k of keys) {
        const blkId = `steer-${k}`;
        const blk = nextBlocks[blkId];
        if (
          blk?.kind === "steer" &&
          (!blk.attachments || blk.attachments.length === 0)
        ) {
          if (nextBlocks === prev.blocksById) {
            nextBlocks = { ...prev.blocksById };
          }
          nextBlocks[blkId] = { ...blk, attachments: list };
        }
      }
      return {
        threads: {
          ...store.threads,
          [threadId]: {
            ...prev,
            blocksById: nextBlocks,
            steerAttachmentsByKey: nextMap,
          },
        },
      };
    }),

  removeTurns: (threadId, turnIds) =>
    set((store) => {
      const prev = store.threads[threadId];
      if (!prev || turnIds.length === 0) return store;
      const removed = new Set(turnIds);
      if (!prev.turnOrder.some((id) => removed.has(id))) return store;
      return { threads: { ...store.threads, [threadId]: withoutTurns(prev, removed) } };
    }),

  clearThread: (threadId) =>
    set((store) => {
      if (!(threadId in store.threads)) return store;
      const nextThreads = { ...store.threads };
      delete nextThreads[threadId];
      return {
        threads: nextThreads,
        recentThreadIds: store.recentThreadIds.filter((id) => id !== threadId),
      };
    }),

  reset: () => set({ threads: {}, recentThreadIds: [], activeThreadId: null }),
}));

export function getOrderedBlocks(
  state: ThreadStreamState | undefined,
): ChatBlock[] {
  if (!state) return [];
  const result: ChatBlock[] = [];
  for (const id of state.blockOrder) {
    const block = state.blocksById[id];
    if (block) {
      result.push(block);
    }
  }
  return result;
}

export function getOrderedTurns(
  state: ThreadStreamState | undefined,
): TurnRecord[] {
  if (!state) return [];
  const result: TurnRecord[] = [];
  for (const id of state.turnOrder) {
    const turn = state.turnsById[id];
    if (turn) {
      result.push(turn);
    }
  }
  return result;
}

export function getThreadTasks(
  state: ThreadStreamState | undefined,
): BackgroundTask[] {
  if (!state) return [];
  const result: BackgroundTask[] = [];
  for (const id of state.blockOrder) {
    const block = state.blocksById[id];
    if (block && block.kind === "task") {
      result.push(block.task);
    }
  }
  return result;
}

export function getRunningThreadTasks(
  state: ThreadStreamState | undefined,
): BackgroundTask[] {
  return getThreadTasks(state).filter(
    (task) => task.status === "running" || task.status === "waiting",
  );
}
