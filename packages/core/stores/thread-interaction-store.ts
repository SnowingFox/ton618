import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";
import type { TurnAttachment } from "../protocol/targets";

export type ThreadQueuedSteerStatus = "sending" | "queued" | "delivered";

export interface ThreadQueuedSteer {
  id: string;
  text: string;
  attachments?: TurnAttachment[];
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
 * - rows older than `STEER_QUEUE_MAX_AGE_MS` are dropped.
 * "queued" rows (the server holds them) are kept as-is; the page's existing
 * delivered / undelivered checks settle them once the stream loads.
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
      out.push({ ...rest, status: "queued", localOnly: true, steerId: undefined });
    } else {
      out.push(rest);
    }
  }
  return out;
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

      enqueueSteer: (threadId, item) =>
        set((state) => {
          const prev = state.steerQueueByThread[threadId] ?? [];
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
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state) => ({
        // Messages waiting as "Next step" must survive a page reload.
        steerQueueByThread: state.steerQueueByThread,
      }),
      merge: (persisted, current) => {
        // Only the steer queue is kept; older saves may still hold the removed /btw lists.
        const saved = (persisted ?? {}) as Partial<ThreadInteractionState>;
        return {
          ...current,
          steerQueueByThread: restorePersistedSteerQueues(
            saved.steerQueueByThread,
            Date.now(),
          ),
        };
      },
    },
  ),
);
