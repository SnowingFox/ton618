import type { WSConnectionStatus } from "../api/ws-client";
import type {
  ApprovalBlock,
  BackgroundTask,
  ChatBlock,
  PlanBlock,
  QuestionBlock,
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
  /**
   * The thread's log no longer has every event since `lastAppliedSeq`: this state can't catch up.
   * It stays on screen until a server answer that was asked for after that replaces all of it.
   */
  tooOldToCatchUp?: boolean;
  /**
   * The thread record of the detail (server or snapshot) this state was last hydrated from.
   * A transcript can paint before its detail query answers (a reload over a snapshot, or a
   * retained stream whose detail was garbage-collected); the page reads this to draw a
   * captain as a chat from that first frame (TON-345). Never authoritative once the detail
   * query has data.
   */
  hydratedThread?: ThreadDetail["thread"];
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
  /** Threads shown beside the page's own, with how many views show each; never evicted. */
  besideThreads: Readonly<Record<string, number>>;
  /** Mark a thread as on screen (or none) and evict beyond `MAX_RETAINED_THREADS`. */
  setActiveThread: (threadId: string | null) => void;
  /** Keep a thread shown beside the page in memory until the returned function is called. */
  showBeside: (threadId: string) => () => void;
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
  markTooOldToCatchUp: (threadId: string) => void;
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
  /** The message of a stopped turn is back with whoever wrote it (TON-635). */
  markWithdrawn: (threadId: string, turnId: string) => void;
  clearThread: (threadId: string) => void;
  /**
   * How often each thread was taken off the screen for good (access lost, deleted, refused). An
   * answer that was asked for before that must not bring it back: see `threadReadGuard`.
   */
  forgotten: Readonly<Record<string, number>>;
  forgetThread: (threadId: string) => void;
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

export function normalizeUsageEvent(event: TurnUsageEvent): TurnUsage {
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

export function computeDurationMs(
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

export function deriveThreadStatus(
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

export function finalizeStreamingBlock(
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

export function closeOpenTurnStreams(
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
