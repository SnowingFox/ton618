import { create } from "zustand";
import {
  createEmptyThreadStreamState,
  type ThreadStreamState,
  type ThreadStreamStore,
} from "./thread-stream-state";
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
