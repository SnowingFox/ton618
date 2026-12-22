import type { BackgroundTask, ChatBlock } from "./blocks";
import type { BtwAnswer } from "./fleet";
import type { Thread, TurnRecord } from "./targets";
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
  /** Members' messages waiting for another member's turn to end (workstreams, TON-228). */
  queuedMessages?: QueuedMessage[];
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
