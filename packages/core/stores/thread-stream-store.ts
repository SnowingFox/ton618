import { create } from "zustand";
import type { TurnRecord, TurnStatus } from "../protocol/targets";
import {
  createEmptyThreadStreamState,
  deriveThreadStatus,
  type ThreadStreamState,
  type ThreadStreamStore,
} from "./thread-stream-state";
import { confirmLocalSend, dropLocalSend, registerLocalSend } from "./local-send-registry";
import { hydrateThreadState, snapshotCarryOver } from "./thread-stream-hydration";
import { prependHistoryToState, withoutTurns } from "./thread-stream-history";
import { reduceThreadEvent } from "./thread-stream-reducer";

export {
  createEmptyThreadStreamState,
  getOrderedBlocks,
  getOrderedTurns,
  getRunningThreadTasks,
  getThreadTasks,
  inferToolCategory,
  type HydrateOptions,
  type ThreadRateLimitInfo,
  type ThreadStreamState,
  type ThreadStreamStore,
} from "./thread-stream-state";
export { reduceThreadEvent } from "./thread-stream-reducer";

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
 * Drop the least recently opened threads beyond `max`, never the active thread, one shown beside
 * it, the most recently touched one, nor one with a live or streaming turn. Pure.
 */
export function evictRetainedThreads(
  threads: Record<string, ThreadStreamState>,
  recent: readonly string[],
  activeThreadId: string | null,
  max: number = MAX_RETAINED_THREADS,
  beside: Readonly<Record<string, number>> = {},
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
    if (!state || id === activeThreadId || beside[id] || id === newest || isThreadBusy(state)) continue;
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

function isTerminalTurnStatus(status: TurnStatus | undefined): boolean {
  return status === "completed" || status === "failed" || status === "cancelled";
}

function isActiveTurnStatus(status: TurnStatus | undefined): boolean {
  return status === "running" || status === "queued";
}

function mergeTurnStatus(
  existing: TurnStatus | undefined,
  incoming: TurnStatus,
): TurnStatus {
  if (isTerminalTurnStatus(existing)) return existing!;
  if (isTerminalTurnStatus(incoming)) return incoming;
  if (existing === "running" && incoming === "queued") return "running";
  return incoming;
}

function mergeReplacedOptimisticTurn(
  existingReal: TurnRecord | undefined,
  opt: TurnRecord | undefined,
  realTurn: TurnRecord,
): TurnRecord {
  const attachments =
    realTurn.attachments && realTurn.attachments.length > 0
      ? realTurn.attachments
      : existingReal?.attachments ?? opt?.attachments;
  if (!existingReal) {
    return {
      ...realTurn,
      // The send response may not carry the sender; keep the one the optimistic
      // bubble already had (workstreams draw it, TON-228).
      senderUserId: realTurn.senderUserId ?? opt?.senderUserId,
      attachments,
      intent: realTurn.intent ?? opt?.intent,
      replyTo: realTurn.replyTo ?? opt?.replyTo,
    };
  }
  const status = mergeTurnStatus(existingReal.status, realTurn.status);
  return {
    ...existingReal,
    // Backfill non-terminal metadata from POST /turns without downgrading terminal
    // status or wiping WS-populated fields (TON-293).
    turnIndex: realTurn.turnIndex ?? existingReal.turnIndex,
    userMessage: existingReal.userMessage || realTurn.userMessage,
    attachments,
    senderUserId:
      realTurn.senderUserId ?? existingReal.senderUserId ?? opt?.senderUserId,
    source: existingReal.source ?? realTurn.source,
    intent: existingReal.intent ?? realTurn.intent ?? opt?.intent,
    replyTo: existingReal.replyTo ?? realTurn.replyTo ?? opt?.replyTo,
    harness: existingReal.harness || realTurn.harness,
    modelKey: existingReal.modelKey || realTurn.modelKey,
    routeId: existingReal.routeId || realTurn.routeId,
    effort: existingReal.effort ?? realTurn.effort,
    fastMode: existingReal.fastMode ?? realTurn.fastMode,
    planMode: existingReal.planMode ?? realTurn.planMode,
    permissionMode: existingReal.permissionMode ?? realTurn.permissionMode,
    sandboxRequestId: existingReal.sandboxRequestId ?? realTurn.sandboxRequestId,
    setupStatus: existingReal.setupStatus ?? realTurn.setupStatus,
    startedAt: existingReal.startedAt || realTurn.startedAt,
    status,
    usage: existingReal.usage ?? realTurn.usage,
    steers: existingReal.steers ?? realTurn.steers,
    errorCode: existingReal.errorCode ?? realTurn.errorCode,
    errorMessage: existingReal.errorMessage ?? realTurn.errorMessage,
    completedAt: existingReal.completedAt ?? realTurn.completedAt,
    durationMs: existingReal.durationMs ?? realTurn.durationMs,
    waitingOnTasks: existingReal.waitingOnTasks ?? realTurn.waitingOnTasks,
    reconnecting: existingReal.reconnecting ?? realTurn.reconnecting,
    machineStatus: existingReal.machineStatus ?? realTurn.machineStatus,
    sandboxStatus: existingReal.sandboxStatus ?? realTurn.sandboxStatus,
    retrying: existingReal.retrying ?? realTurn.retrying,
  };
}

export const useThreadStreamStore = create<ThreadStreamStore>((set) => ({
  threads: {},
  recentThreadIds: [],
  activeThreadId: null,
  besideThreads: {},
  forgotten: {},

  setActiveThread: (threadId) =>
    set((store) => {
      if (!threadId) {
        return store.activeThreadId === null ? store : { activeThreadId: null };
      }
      const recent = touchRecent(store.recentThreadIds, threadId);
      const evicted = evictRetainedThreads(store.threads, recent, threadId, MAX_RETAINED_THREADS, store.besideThreads);
      return { activeThreadId: threadId, ...evicted };
    }),

  showBeside: (threadId) => {
    const add = (by: number) =>
      set((store) => {
        const { [threadId]: count = 0, ...rest } = store.besideThreads;
        return { besideThreads: count + by > 0 ? { ...rest, [threadId]: count + by } : rest };
      });
    add(1);
    let shown = true;
    return () => {
      if (shown) add(-1);
      shown = false;
    };
  },

  hydrate: (threadId, detail, options) =>
    set((store) => {
      const existing = store.threads[threadId];
      const existingWsStatus = existing?.wsStatus ?? "idle";
      const fromSnapshot = Boolean(options?.fromSnapshot);
      const next = hydrateThreadState(
        threadId,
        detail,
        existingWsStatus,
        existing?.hydratedFromSnapshot || existing?.tooOldToCatchUp ? snapshotCarryOver(existing) : existing,
      );
      next.hydratedThread = detail.thread;
      if (fromSnapshot) next.hydratedFromSnapshot = true;
      const threads = { ...store.threads, [threadId]: next };
      if (existing) return { threads };
      // A thread new to memory (opened, prefetched): keep the retained set bounded.
      return evictRetainedThreads(
        threads,
        touchRecent(store.recentThreadIds, threadId),
        store.activeThreadId,
        MAX_RETAINED_THREADS,
        store.besideThreads,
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

  markTooOldToCatchUp: (threadId) =>
    set((store) => {
      const stream = store.threads[threadId];
      return stream ? { threads: { ...store.threads, [threadId]: { ...stream, tooOldToCatchUp: true } } } : store;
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
      registerLocalSend(threadId, turn.id, turn.userMessage, turn.senderUserId);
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
      dropLocalSend(tempId);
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
      if (isThreadLost(threadId)) {
        dropLocalSend(tempId);
        return store;
      }
      const prev =
        store.threads[threadId] ?? createEmptyThreadStreamState(threadId);
      // The reply names the pair; the send keeps its row only if that row is still the one shown.
      confirmLocalSend(tempId, realTurn.id, tempId in prev.turnsById, realTurn.id in prev.turnsById);
      const opt = prev.turnsById[tempId];
      const nextTurns = { ...prev.turnsById };
      delete nextTurns[tempId];
      const existingReal = nextTurns[realTurn.id];
      const merged = mergeReplacedOptimisticTurn(existingReal, opt, realTurn);
      nextTurns[realTurn.id] = merged;

      const baseOrder = prev.turnOrder.filter((id) => id !== tempId);
      const nextOrder = baseOrder.includes(realTurn.id)
        ? baseOrder
        : [...baseOrder, realTurn.id];

      const turnIsLive =
        (!existingReal || isActiveTurnStatus(existingReal.status)) &&
        isActiveTurnStatus(merged.status);

      let nextActiveTurnId = prev.activeTurnId;
      let nextStatus = prev.status;
      if (turnIsLive) {
        if (
          prev.activeTurnId === null ||
          prev.activeTurnId === tempId ||
          prev.activeTurnId === realTurn.id
        ) {
          nextActiveTurnId = realTurn.id;
        }
        nextStatus = deriveThreadStatus(
          prev.pendingApprovals,
          prev.pendingQuestions,
          prev.pendingPlan,
          nextActiveTurnId,
          "running",
        );
      } else {
        if (prev.activeTurnId === tempId || prev.activeTurnId === realTurn.id) {
          nextActiveTurnId = null;
        }
        if (
          prev.activeTurnId === tempId ||
          (nextActiveTurnId === null && prev.status === "running")
        ) {
          nextStatus =
            merged.status === "failed"
              ? "error"
              : deriveThreadStatus(
                  prev.pendingApprovals,
                  prev.pendingQuestions,
                  prev.pendingPlan,
                  nextActiveTurnId,
                  "idle",
                );
        }
      }

      return {
        threads: {
          ...store.threads,
          [threadId]: {
            ...prev,
            turnsById: nextTurns,
            turnOrder: nextOrder,
            totalTurns: Math.max(prev.totalTurns, nextOrder.length),
            activeTurnId: nextActiveTurnId,
            status: nextStatus,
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

  markWithdrawn: (threadId, turnId) =>
    set((store) => {
      const prev = store.threads[threadId];
      const turn = prev?.turnsById[turnId];
      if (!prev || !turn) return store;
      const turnsById = { ...prev.turnsById, [turnId]: { ...turn, delivery: "withdrawn" as const } };
      return { threads: { ...store.threads, [threadId]: { ...prev, turnsById } } };
    }),

  forgetThread: (threadId) => {
    useThreadStreamStore.getState().clearThread(threadId);
    set(({ forgotten }) => ({ forgotten: { ...forgotten, [threadId]: (forgotten[threadId] ?? 0) + 1 } }));
  },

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

  reset: () => set({ threads: {}, recentThreadIds: [], activeThreadId: null, besideThreads: {} }),
}));

/**
 * The person lost this thread, and no answer from the server has given it back since. What somebody
 * else wrote in it must not be put anywhere again, also not by an answer that arrives late.
 */
export function isThreadLost(threadId: string): boolean {
  const { forgotten, threads } = useThreadStreamStore.getState();
  return (forgotten[threadId] ?? 0) > 0 && !threads[threadId]?.hydratedThread;
}

/** Taken before a read: false once the thread was forgotten meanwhile, so the answer is dropped. */
export function threadReadGuard(threadId: string): () => boolean {
  const count = () => useThreadStreamStore.getState().forgotten[threadId] ?? 0;
  const before = count();
  return () => count() === before;
}
