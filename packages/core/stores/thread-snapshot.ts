import type { PlatformSnapshotCache } from "../platform/types";
import type { ChatBlock } from "../protocol/blocks";
import type { ThreadDetail, TurnAttachment, TurnRecord } from "../protocol/targets";
import type { ThreadStreamState } from "./thread-stream-store";

/** Turns kept in a persisted snapshot (matches the default detail window). */
export const SNAPSHOT_MAX_TURNS = 6;
/** Inline data URLs longer than this are swapped for the attachment endpoint. */
const INLINE_ATTACHMENT_MAX_CHARS = 4096;

/**
 * Cache scope: snapshots never leak across servers, accounts or workspaces. Returns
 * null until the signed-in identity is known (nothing is read or written then).
 */
export function threadSnapshotScope(
  apiBaseUrl: string,
  userId: string | null | undefined,
  workspaceId: string | null | undefined,
): string | null {
  if (!userId) return null;
  return `${apiBaseUrl.replace(/\/+$/, "")}|${userId}|${workspaceId ?? ""}`;
}

function isLocalOnlyTurnId(id: string): boolean {
  return id.startsWith("optimistic-");
}

function compactAttachments(
  threadId: string,
  attachments: TurnAttachment[] | undefined,
  apiBaseUrl: string,
): TurnAttachment[] | undefined {
  if (!attachments || attachments.length === 0) return attachments;
  let changed = false;
  const next = attachments.map((att) => {
    const url = att.dataUrl;
    if (!att.id || !url || !url.startsWith("data:") || url.length <= INLINE_ATTACHMENT_MAX_CHARS) {
      return att;
    }
    changed = true;
    return att.kind === "image"
      ? {
          ...att,
          dataUrl: `${apiBaseUrl}/api/threads/${encodeURIComponent(threadId)}/attachments/${encodeURIComponent(att.id)}`,
        }
      : { ...att, dataUrl: undefined };
  });
  return changed ? next : attachments;
}

/**
 * The compact detail window to persist for a thread: the last `maxTurns` server
 * turns and their blocks (never optimistic/local-only turns), large inline
 * attachments swapped for their endpoint, and the server metadata `hydrate` needs.
 * Returns null when there is nothing worth keeping.
 */
export function buildThreadSnapshot(
  state: ThreadStreamState,
  detail: ThreadDetail,
  options: { maxTurns?: number; apiBaseUrl?: string } = {},
): ThreadDetail | null {
  const maxTurns = options.maxTurns ?? SNAPSHOT_MAX_TURNS;
  // Same base the API client resolves attachment paths against (the scope pins it).
  const apiBaseUrl = (options.apiBaseUrl ?? "").replace(/\/+$/, "");
  const threadId = state.threadId;
  const serverTurnIds = state.turnOrder.filter((id) => !isLocalOnlyTurnId(id));
  const keptIds = serverTurnIds.slice(-maxTurns);
  if (keptIds.length === 0) return null;
  const kept = new Set(keptIds);

  const turns: TurnRecord[] = [];
  for (const id of keptIds) {
    const turn = state.turnsById[id];
    if (!turn) continue;
    const attachments = compactAttachments(threadId, turn.attachments, apiBaseUrl);
    turns.push(attachments === turn.attachments ? turn : { ...turn, attachments });
  }

  const blocks: ChatBlock[] = [];
  let maxBlockSeq = 0;
  for (const id of state.blockOrder) {
    const block = state.blocksById[id];
    if (!block || !kept.has(block.turnId)) continue;
    if (block.seq > maxBlockSeq) maxBlockSeq = block.seq;
    if (block.kind === "steer" && block.attachments && block.attachments.length > 0) {
      const attachments = compactAttachments(threadId, block.attachments, apiBaseUrl);
      blocks.push(attachments === block.attachments ? block : { ...block, attachments });
    } else {
      blocks.push(block);
    }
  }

  const totalTurns = Math.max(
    state.totalTurns,
    detail.totalTurns ?? 0,
    serverTurnIds.length,
  );
  const oldestTurnIndex = turns[0]?.turnIndex;
  // Never restore a thread as running: whether a turn is live comes from the server.
  const thread =
    detail.thread.status === "running" ? { ...detail.thread, status: "idle" as const } : detail.thread;

  return {
    thread,
    turns,
    blocks,
    btwEntries: detail.btwEntries,
    liveActive: false,
    latestSeq: Math.max(state.lastAppliedSeq, maxBlockSeq),
    totalTurns,
    hasMoreTurns: totalTurns > turns.length,
    oldestTurnIndex: oldestTurnIndex && oldestTurnIndex > 0 ? oldestTurnIndex : undefined,
    usageTotals: detail.usageTotals,
  };
}

/**
 * The detail was read before events that the stream already shows. Its turns, and whether one runs, are out
 * of date: hydrating it would take away a turn that started meanwhile.
 */
function isOlderAnswer(current: ThreadStreamState, detail: ThreadDetail): boolean {
  return detail.latestSeq < current.lastAppliedSeq;
}

/** An older answer that says something else about a running turn: only a new read can tell. */
export function shouldAskAgain(current: ThreadStreamState | undefined, detail: ThreadDetail): boolean {
  if (!current || current.hydratedFromSnapshot || !isOlderAnswer(current, detail)) return false;
  return detail.liveActive !== undefined && detail.liveActive !== Boolean(current.activeTurnId);
}

/**
 * Should a server detail be hydrated over the current stream state? A refetch only
 * re-hydrates on a newer seq or a live-status change (seqs only grow, a rewind
 * included). State painted from a disk snapshot is always replaced once the server
 * answers, whatever its seq, so a stale snapshot can never hold back server state.
 */
export function shouldHydrateFromServer(
  current: ThreadStreamState | undefined,
  detail: ThreadDetail,
): boolean {
  if (!current) return true;
  if (current.hydratedFromSnapshot) return true;
  if (detail.latestSeq > current.lastAppliedSeq) return true;
  if (isOlderAnswer(current, detail)) return false;
  return detail.liveActive !== undefined && detail.liveActive !== Boolean(current.activeTurnId);
}

export interface ThreadSnapshotWriterOptions {
  cache: PlatformSnapshotCache;
  /** Current scope; writes are dropped while it is null. */
  getScope: () => string | null;
  getState: (threadId: string) => ThreadStreamState | undefined;
  getDetail: (threadId: string) => ThreadDetail | undefined;
  apiBaseUrl: string;
  debounceMs?: number;
  /** Runs the write off the critical path (requestIdleCallback in browsers). */
  schedule?: (fn: () => void) => void;
}

export interface ThreadSnapshotWriter {
  /** Persist the thread soon (debounced, coalesced per thread). */
  request(threadId: string): void;
  /** Drop pending writes for a thread (and its snapshot when `deleteStored`). */
  forget(threadId: string, deleteStored?: boolean): void;
  /** Drop every pending write (sign-out). */
  forgetAll(): void;
}

function defaultSchedule(fn: () => void): void {
  const ric = (globalThis as { requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number })
    .requestIdleCallback;
  if (typeof ric === "function") {
    ric(fn, { timeout: 2000 });
  } else {
    globalThis.setTimeout(fn, 0);
  }
}

export function createThreadSnapshotWriter(
  options: ThreadSnapshotWriterOptions,
): ThreadSnapshotWriter {
  const debounceMs = options.debounceMs ?? 800;
  const schedule = options.schedule ?? defaultSchedule;
  const timers = new Map<string, ReturnType<typeof setTimeout>>();

  const write = (threadId: string) => {
    const scope = options.getScope();
    const state = options.getState(threadId);
    const detail = options.getDetail(threadId);
    if (!scope || !state || !detail) return;
    // A live turn is persisted when it ends; restoring it mid-stream would show a stale "running".
    if (state.activeTurnId || state.hydratedFromSnapshot) return;
    const snapshot = buildThreadSnapshot(state, detail, { apiBaseUrl: options.apiBaseUrl });
    if (!snapshot) return;
    void options.cache.put(scope, threadId, snapshot, snapshot.latestSeq);
  };

  return {
    request(threadId) {
      if (!threadId) return;
      const pending = timers.get(threadId);
      if (pending) clearTimeout(pending);
      timers.set(
        threadId,
        setTimeout(() => {
          timers.delete(threadId);
          schedule(() => write(threadId));
        }, debounceMs),
      );
    },
    forget(threadId, deleteStored = false) {
      const pending = timers.get(threadId);
      if (pending) clearTimeout(pending);
      timers.delete(threadId);
      if (deleteStored) void options.cache.delete(threadId);
    },
    forgetAll() {
      for (const timer of timers.values()) clearTimeout(timer);
      timers.clear();
    },
  };
}
