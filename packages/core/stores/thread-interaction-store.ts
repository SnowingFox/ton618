import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { personStorage, registerPersonStore } from "../platform/person-storage";
import type { TurnAttachment, TurnReplyRef } from "../protocol/targets";
import { MAX_STORED_QUEUE_CHARS, NO_PASTED, storable, type PastedPart } from "./pasted-parts";
import { isThreadLost } from "./thread-stream-store";

export type ThreadQueuedSteerStatus = "sending" | "queued" | "delivered";

export interface ThreadQueuedSteer {
  id: string;
  text: string;
  /** Which parts of `text` are pasted: Edit shows them as cards again (TON-220). */
  pasted?: readonly PastedPart[];
  attachments?: TurnAttachment[];
  /** Earlier message this steer replies to (TON-316). */
  replyTo?: TurnReplyRef;
  /** Turn the message was sent into. */
  turnId: string | null;
  /** How many identical steers that turn already had when this one was queued. */
  baseline: number;
  /** Server receipt id (absent on older servers that don't return one). */
  steerId?: string;
  status: ThreadQueuedSteerStatus;
  createdAt: number;
  /** Set once the row is leaving the queue (delivered, edited or removed). */
  acknowledgedAt?: number;
  /** An action on this row is in flight. */
  busy?: boolean;
  /** Held client-side while a finishing turn settles (auto-merged & sent once ready). */
  localOnly?: boolean;
  /**
   * Queued before this page showed the thread: restored from storage on a page load, or left
   * from an earlier visit (TON-129). The conversation may have moved on meanwhile in another
   * tab or browser (the turn rewound, the steer consumed or withdrawn), so the row is never
   * sent on its own: it waits while the server says its turn is live, otherwise it goes back
   * to the composer, or is dropped when its turn is gone.
   */
  restored?: boolean;
}

const STEER_STATUS_RANK: Record<ThreadQueuedSteerStatus, number> = {
  sending: 0,
  queued: 1,
  delivered: 2,
};

/** Queued steers older than this are dropped on reload: their turn is long over. */
export const STEER_QUEUE_MAX_AGE_MS = 24 * 60 * 60 * 1000;

/**
 * Cleans a persisted steer queue for a fresh page load (pure; unit-tested):
 * - rows already leaving (acknowledged) or delivered are dropped;
 * - a "sending" row never got its server receipt, so the server may or may not
 *   hold it: it becomes a local row (sent once the thread settles) rather than
 *   being lost or sent twice into the live turn;
 * - row-action flags (`busy`) from the previous page are cleared;
 * - rows older than `STEER_QUEUE_MAX_AGE_MS` are dropped;
 * - every kept row is marked `restored`: it is never auto-sent, because this
 *   browser can't know what happened to the conversation meanwhile (TON-129).
 *   The page settles it against the server once the thread loads
 *   (`settleRestoredSteers`).
 */
export function restorePersistedSteerQueue(
  queue: readonly ThreadQueuedSteer[],
  now: number,
): ThreadQueuedSteer[] {
  const out: ThreadQueuedSteer[] = [];
  for (const item of queue) {
    if (!item || typeof item.id !== "string") continue;
    if (item.acknowledgedAt !== undefined || item.status === "delivered") continue;
    if (now - item.createdAt > STEER_QUEUE_MAX_AGE_MS) continue;
    const { busy: _busy, ...rest } = item;
    if (rest.status === "sending") {
      out.push({
        ...rest,
        status: "queued",
        localOnly: true,
        steerId: undefined,
        restored: true,
      });
    } else {
      out.push({ ...rest, restored: true });
    }
  }
  return out;
}

/** The queues as a reload finds them. */
function storedSteerQueues(
  queues: Record<string, ThreadQueuedSteer[]>,
): Record<string, ThreadQueuedSteer[]> {
  const rows = Object.values(queues).flat();
  const texts = storable(
    rows.map(({ text, pasted = NO_PASTED }) => ({ text, pasted })),
    MAX_STORED_QUEUE_CHARS,
  );
  const stored = new Map(rows.map((row, i) => [row, { ...row, ...texts[i] }]));
  return Object.fromEntries(
    Object.entries(queues).map(([id, queue]) => [id, queue.map((row) => stored.get(row)!)]),
  );
}

function restorePersistedSteerQueues(
  queues: Record<string, ThreadQueuedSteer[]> | undefined,
  now: number,
): Record<string, ThreadQueuedSteer[]> {
  const out: Record<string, ThreadQueuedSteer[]> = {};
  for (const [threadId, queue] of Object.entries(queues ?? {})) {
    if (!Array.isArray(queue)) continue;
    const restored = restorePersistedSteerQueue(queue, now);
    if (restored.length > 0) out[threadId] = restored;
  }
  return out;
}

export interface ThreadInteractionState {
  steerQueueByThread: Record<string, ThreadQueuedSteer[]>;
}

export interface ThreadInteractionActions {
  // Steer queue actions
  enqueueSteer: (threadId: string, item: ThreadQueuedSteer) => void;
  updateSteer: (
    threadId: string,
    id: string,
    patch: Partial<ThreadQueuedSteer>,
  ) => void;
  setSteerQueue: (
    threadId: string,
    updater:
      | ThreadQueuedSteer[]
      | ((prev: ThreadQueuedSteer[]) => ThreadQueuedSteer[]),
  ) => void;
  removeSteer: (threadId: string, id: string) => void;
  /**
   * The thread page opened: rows queued before it showed the thread (an earlier visit, or
   * this tab while another one rewound) must be checked against the server before anything
   * is sent (TON-129).
   */
  markSteersRestored: (threadId: string) => void;
  /**
   * Forget queued messages sent into turns that no longer exist (the conversation was
   * rewound past them, here or elsewhere): they must never be sent again (TON-129).
   */
  dropSteersForTurns: (threadId: string, turnIds: readonly string[]) => void;
  /**
   * Queued messages the server withdrew (`steer_cancelled`, possibly from another tab) leave
   * the queue: they play the exit animation and are never sent.
   */
  dismissSteerIds: (threadId: string, steerIds: readonly string[], now: number) => void;
  clearThreadInteractions: (threadId: string) => void;
  reset: () => void;
}

export type ThreadInteractionStore = ThreadInteractionState &
  ThreadInteractionActions;

export const EMPTY_STEER_QUEUE: readonly ThreadQueuedSteer[] = [];

function mergeSteerPatch(
  item: ThreadQueuedSteer,
  patch: Partial<ThreadQueuedSteer>,
): ThreadQueuedSteer {
  const nextStatus =
    patch.status && STEER_STATUS_RANK[patch.status] < STEER_STATUS_RANK[item.status]
      ? item.status
      : (patch.status ?? item.status);
  const nextAcknowledgedAt =
    item.acknowledgedAt !== undefined
      ? item.acknowledgedAt
      : patch.acknowledgedAt;
  return {
    ...item,
    ...patch,
    status: nextStatus,
    acknowledgedAt: nextAcknowledgedAt,
  };
}

export const useThreadInteractionStore = create<ThreadInteractionStore>()(
  persist(
    (set) => ({
      steerQueueByThread: {},

      enqueueSteer: (threadId, queued) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId] ?? [];
          const item = isThreadLost(threadId) ? { ...queued, replyTo: undefined } : queued;
          return {
            steerQueueByThread: {
              ...state.steerQueueByThread,
              [threadId]: [...prev, item],
            },
          };
        }),

      updateSteer: (threadId, id, patch) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId];
          if (!prev || prev.length === 0) return state;
          let changed = false;
          const next = prev.map((item) => {
            if (item.id !== id) return item;
            changed = true;
            return mergeSteerPatch(item, patch);
          });
          if (!changed) return state;
          return {
            steerQueueByThread: {
              ...state.steerQueueByThread,
              [threadId]: next,
            },
          };
        }),

      setSteerQueue: (threadId, updater) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId] ?? [];
          const next = typeof updater === "function" ? updater(prev) : updater;
          const nextMap = { ...state.steerQueueByThread };
          if (next.length === 0) {
            delete nextMap[threadId];
          } else {
            nextMap[threadId] = next;
          }
          return { steerQueueByThread: nextMap };
        }),

      removeSteer: (threadId, id) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId];
          if (!prev || prev.length === 0) return state;
          const next = prev.filter((item) => item.id !== id);
          const nextMap = { ...state.steerQueueByThread };
          if (next.length === 0) {
            delete nextMap[threadId];
          } else {
            nextMap[threadId] = next;
          }
          return { steerQueueByThread: nextMap };
        }),

      markSteersRestored: (threadId) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId];
          if (!prev || !prev.some((q) => !q.restored && q.acknowledgedAt === undefined)) {
            return state;
          }
          return {
            steerQueueByThread: {
              ...state.steerQueueByThread,
              [threadId]: prev.map((q) =>
                q.restored || q.acknowledgedAt !== undefined ? q : { ...q, restored: true },
              ),
            },
          };
        }),

      dropSteersForTurns: (threadId, turnIds) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId];
          if (!prev || prev.length === 0 || turnIds.length === 0) return state;
          const gone = new Set(turnIds);
          const next = prev.filter((item) => !(item.turnId && gone.has(item.turnId)));
          if (next.length === prev.length) return state;
          const nextMap = { ...state.steerQueueByThread };
          if (next.length === 0) delete nextMap[threadId];
          else nextMap[threadId] = next;
          return { steerQueueByThread: nextMap };
        }),

      dismissSteerIds: (threadId, steerIds, now) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId];
          if (!prev || prev.length === 0 || steerIds.length === 0) return state;
          const gone = new Set(steerIds);
          let changed = false;
          const next = prev.map((item) => {
            if (!item.steerId || !gone.has(item.steerId) || item.acknowledgedAt !== undefined) {
              return item;
            }
            changed = true;
            return { ...item, acknowledgedAt: now, busy: false };
          });
          if (!changed) return state;
          return {
            steerQueueByThread: { ...state.steerQueueByThread, [threadId]: next },
          };
        }),

      clearThreadInteractions: (threadId) =>
        set((state) => {
          const nextSteer = { ...state.steerQueueByThread };
          delete nextSteer[threadId];
          return { steerQueueByThread: nextSteer };
        }),

      reset: () => {
        set({ steerQueueByThread: {} });
      },
    }),
    {
      name: "ton618.thread-interactions",
      storage: createJSONStorage(() => personStorage),
      partialize: (state) => ({
        // Messages waiting as "Next step" must survive a page reload.
        steerQueueByThread: storedSteerQueues(state.steerQueueByThread),
      }),
      merge: (persisted, current) => {
        // Only the steer queue is kept; older saves may still hold the removed /btw lists.
        const saved = (persisted ?? {}) as Partial<ThreadInteractionState>;
        const steerQueueByThread = restorePersistedSteerQueues(saved.steerQueueByThread, Date.now());
        // Queued before the server could say who this is: kept behind the saved ones.
        for (const [threadId, queue] of Object.entries(current.steerQueueByThread)) {
          const known = new Set(steerQueueByThread[threadId]?.map((q) => q.id));
          steerQueueByThread[threadId] = [
            ...(steerQueueByThread[threadId] ?? []),
            ...queue.filter((q) => !known.has(q.id)),
          ];
        }
        return { ...current, steerQueueByThread };
      },
    },
  ),
);

registerPersonStore({
  reset: () => useThreadInteractionStore.getState().reset(),
  load: () => {
    const queued = Object.keys(useThreadInteractionStore.getState().steerQueueByThread).length > 0;
    void useThreadInteractionStore.persist.rehydrate();
    if (queued) useThreadInteractionStore.setState({}); // loading alone saves nothing
  },
});
