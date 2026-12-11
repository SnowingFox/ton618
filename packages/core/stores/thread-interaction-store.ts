import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { createCoreZustandStorage } from "../platform/storage";
import type { BtwAnswer } from "../protocol/fleet";
import type { TurnAttachment } from "../protocol/targets";

export interface ThreadBtwEntry {
  id: string;
  question: string;
  answer?: string;
  model?: string;
  durationMs?: number;
  status: "pending" | "done" | "error";
  error?: string;
  createdAt: string;
}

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

const MAX_BTW_PER_THREAD = 50;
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

/** Tracks currently in-flight /btw requests in this runtime (never persisted). */
const inFlightBtwIds = new Set<string>();

export function markBtwInFlight(id: string): void {
  inFlightBtwIds.add(id);
}

export function clearBtwInFlight(id: string): void {
  inFlightBtwIds.delete(id);
}

export function isBtwInFlight(id: string): boolean {
  return inFlightBtwIds.has(id);
}

export interface ThreadInteractionState {
  btwByThread: Record<string, ThreadBtwEntry[]>;
  /** Settled /btw entries the user has looked at (drives the activity pill). */
  btwSeenByThread: Record<string, string[]>;
  steerQueueByThread: Record<string, ThreadQueuedSteer[]>;
}

export interface ThreadInteractionActions {
  // /btw actions
  addPendingBtw: (threadId: string, entry: ThreadBtwEntry) => void;
  resolveBtw: (threadId: string, localId: string, answer: BtwAnswer) => void;
  failBtw: (threadId: string, localId: string, error: string) => void;
  markBtwPending: (threadId: string, id: string) => void;
  dismissBtw: (threadId: string, id: string) => void;
  clearBtw: (threadId: string) => void;
  hydrateBtw: (threadId: string, serverEntries: readonly BtwAnswer[]) => void;
  reconcileStalePendingBtw: (threadId: string) => void;
  /** Mark the thread's settled /btw entries as seen (the user opened the panel). */
  markBtwSeen: (threadId: string) => void;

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

export const EMPTY_BTW_ENTRIES: readonly ThreadBtwEntry[] = [];
export const EMPTY_BTW_SEEN: readonly string[] = [];
export const EMPTY_STEER_QUEUE: readonly ThreadQueuedSteer[] = [];

function trimBtwList(entries: ThreadBtwEntry[]): ThreadBtwEntry[] {
  if (entries.length <= MAX_BTW_PER_THREAD) return entries;
  return entries.slice(entries.length - MAX_BTW_PER_THREAD);
}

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
      btwByThread: {},
      btwSeenByThread: {},
      steerQueueByThread: {},

      addPendingBtw: (threadId, entry) =>
        set((state) => {
          const prev = state.btwByThread[threadId] ?? [];
          return {
            btwByThread: {
              ...state.btwByThread,
              [threadId]: trimBtwList([...prev, entry]),
            },
          };
        }),

      resolveBtw: (threadId, localId, res) =>
        set((state) => {
          const prev = state.btwByThread[threadId] ?? [];
          let found = false;
          const next = prev.map((item) => {
            if (item.id !== localId) return item;
            found = true;
            return {
              ...item,
              id: res.id || item.id,
              status: "done" as const,
              answer: res.answer,
              model: res.model,
              durationMs: res.durationMs,
              error: undefined,
              createdAt: res.createdAt || item.createdAt,
            };
          });
          if (!found) {
            next.push({
              id: res.id || localId,
              question: res.question,
              answer: res.answer,
              model: res.model,
              durationMs: res.durationMs,
              status: "done",
              createdAt: res.createdAt || new Date().toISOString(),
            });
          }
          return {
            btwByThread: {
              ...state.btwByThread,
              [threadId]: trimBtwList(next),
            },
          };
        }),

      failBtw: (threadId, localId, error) =>
        set((state) => {
          const prev = state.btwByThread[threadId] ?? [];
          return {
            btwByThread: {
              ...state.btwByThread,
              [threadId]: prev.map((item) =>
                item.id === localId
                  ? { ...item, status: "error" as const, error }
                  : item,
              ),
            },
          };
        }),

      markBtwPending: (threadId, id) =>
        set((state) => {
          const prev = state.btwByThread[threadId] ?? [];
          return {
            btwByThread: {
              ...state.btwByThread,
              [threadId]: prev.map((item) =>
                item.id === id
                  ? { ...item, status: "pending" as const, error: undefined }
                  : item,
              ),
            },
          };
        }),

      dismissBtw: (threadId, id) =>
        set((state) => {
          const prev = state.btwByThread[threadId] ?? [];
          const next = prev.filter((item) => item.id !== id);
          const nextMap = { ...state.btwByThread };
          if (next.length === 0) {
            delete nextMap[threadId];
          } else {
            nextMap[threadId] = next;
          }
          return { btwByThread: nextMap };
        }),

      clearBtw: (threadId) =>
        set((state) => {
          if (!(threadId in state.btwByThread)) return state;
          const nextMap = { ...state.btwByThread };
          delete nextMap[threadId];
          return { btwByThread: nextMap };
        }),

      hydrateBtw: (threadId, serverEntries) =>
        set((state) => {
          if (serverEntries.length === 0) return state;
          const local = state.btwByThread[threadId] ?? [];
          const byId = new Map<string, ThreadBtwEntry>();
          const seenQA = new Set<string>();

          for (const s of serverEntries) {
            const entry: ThreadBtwEntry = {
              id: s.id,
              question: s.question,
              answer: s.answer,
              model: s.model,
              durationMs: s.durationMs,
              status: "done",
              createdAt: s.createdAt,
            };
            byId.set(entry.id, entry);
            seenQA.add(`${entry.question.trim()}\0${(entry.answer ?? "").trim()}`);
          }

          for (const item of local) {
            if (byId.has(item.id)) continue;
            const qaKey = `${item.question.trim()}\0${(item.answer ?? "").trim()}`;
            if (item.status === "done" && seenQA.has(qaKey)) continue;
            byId.set(item.id, item);
          }

          const merged = trimBtwList(
            Array.from(byId.values()).sort(
              (a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt),
            ),
          );

          return {
            btwByThread: {
              ...state.btwByThread,
              [threadId]: merged,
            },
          };
        }),

      reconcileStalePendingBtw: (threadId) =>
        set((state) => {
          const prev = state.btwByThread[threadId];
          if (!prev || prev.length === 0) return state;
          let changed = false;
          const next = prev.map((item) => {
            if (item.status === "pending" && !inFlightBtwIds.has(item.id)) {
              changed = true;
              return {
                ...item,
                status: "error" as const,
                error: "Request was interrupted — click Retry to ask again.",
              };
            }
            return item;
          });
          if (!changed) return state;
          return {
            btwByThread: {
              ...state.btwByThread,
              [threadId]: next,
            },
          };
        }),

      markBtwSeen: (threadId) =>
        set((state) => {
          const settled = (state.btwByThread[threadId] ?? [])
            .filter((item) => item.status !== "pending")
            .map((item) => item.id);
          const prev = state.btwSeenByThread[threadId] ?? [];
          const next = Array.from(new Set([...prev, ...settled])).slice(
            -MAX_BTW_PER_THREAD * 2,
          );
          if (next.length === prev.length && next.every((id, i) => id === prev[i])) {
            return state;
          }
          return {
            btwSeenByThread: { ...state.btwSeenByThread, [threadId]: next },
          };
        }),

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
          const nextBtw = { ...state.btwByThread };
          const nextSeen = { ...state.btwSeenByThread };
          const nextSteer = { ...state.steerQueueByThread };
          delete nextBtw[threadId];
          delete nextSeen[threadId];
          delete nextSteer[threadId];
          return {
            btwByThread: nextBtw,
            btwSeenByThread: nextSeen,
            steerQueueByThread: nextSteer,
          };
        }),

      reset: () => {
        inFlightBtwIds.clear();
        set({ btwByThread: {}, btwSeenByThread: {}, steerQueueByThread: {} });
      },
    }),
    {
      name: "ton618.thread-interactions",
      storage: createJSONStorage(() => createCoreZustandStorage()),
      partialize: (state) => ({
        btwByThread: state.btwByThread,
        btwSeenByThread: state.btwSeenByThread,
        // Messages waiting as "Next step" must survive a page reload.
        steerQueueByThread: state.steerQueueByThread,
      }),
      merge: (persisted, current) => {
        const saved = (persisted ?? {}) as Partial<ThreadInteractionState>;
        return {
          ...current,
          ...saved,
          steerQueueByThread: restorePersistedSteerQueues(
            saved.steerQueueByThread,
            Date.now(),
          ),
        };
      },
    },
  ),
);
