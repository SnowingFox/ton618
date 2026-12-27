import type { BackgroundTask, ChatBlock } from "./blocks";
import type { BtwAnswer } from "./fleet";
import type { MessageSourceKind, Thread, TurnRecord } from "./targets";
import type { QueuedMessage, TurnReaction } from "./workstreams";

export interface ThreadModelUsageSummary {
  modelKey: string;
  routeId?: string;
  totalTokens: number;
  costUsd: number;
  turnCount: number;
}

export interface ThreadUsageSummary {
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  reasoningTokens: number;
  totalTokens: number;
  totalCostUsd: number;
  turnCount: number;
  byModel?: ThreadModelUsageSummary[];
  /** Time the thread's finished turns spent working (crew usage list only). */
  workedMs?: number;
  /** When the thread's running turn started (ISO), if one is running. */
  runningSince?: string;
}

/**
 * Something that waits for the person who reads the thread. Another person set it off in their captain: it started no turn,
 * and their next message brings it along. Or it is `readNow`.
 */
export interface WaitsForOwner {
  id: string;
  kind?: MessageSourceKind;
  /** The crew thread it comes from. */
  threadCode?: string;
  /** Of a crew update: completed, failed, question_requested, approval_requested, plan_proposed. */
  status?: string;
  /** Who set it off. Not there when it is not known, or was the reader. */
  personName?: string;
  /** Their next message leaves it behind: it waits until they press "Read now" (TurnIntent "read_waiting"). */
  readNow?: boolean;
}

export interface ThreadDetail {
  thread: Thread;
  turns: TurnRecord[];
  blocks: ChatBlock[];
  tasks?: BackgroundTask[];
  btwEntries?: BtwAnswer[];
  /** Persisted emoji reactions for turns in this window (workstreams / chat layout, TON-296). */
  reactions?: TurnReaction[];
  liveActive?: boolean;
  activeTurnId?: string;
  latestSeq: number;
  totalTurns?: number;
  hasMoreTurns?: boolean;
  oldestTurnIndex?: number;
  usageTotals?: ThreadUsageSummary;
  /** What still waits or runs in turns older than `turns`. It and the two totals only with `includeOpen`. */
  openBlocks?: ChatBlock[];
  totalBlocks?: number;
  totalTasks?: number;
  /** Members' messages waiting for another member's turn to end (workstreams, TON-228). */
  queuedMessages?: QueuedMessage[];
  /** What waits here for the reader (TON-499, TON-541). */
  waitsForOwner?: WaitsForOwner[];
  /** The server says: the caller created this thread and nobody else can see it now. */
  onlyViewer?: boolean;
}

export interface ThreadHistoryPage {
  turns: TurnRecord[];
  blocks: ChatBlock[];
  /** Persisted emoji reactions for turns in this page (workstreams / chat layout, TON-296). */
  reactions?: TurnReaction[];
  totalTurns: number;
  hasMoreTurns: boolean;
  oldestTurnIndex: number;
}
