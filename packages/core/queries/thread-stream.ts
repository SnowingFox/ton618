import {
  useQueryClient,
} from "@tanstack/react-query";
import {
  useCallback,
  useEffect,
  useRef,
} from "react";
import {
  ThreadWSClient,
  type WSConnectionStatus,
} from "../api/ws-client";
import {
  usePlatform,
} from "../platform/context";
import type {
  WSClientMessage,
  WSServerMessage,
} from "../protocol/events";
import type {
  ThreadDetail,
} from "../protocol/targets";
import {
  shouldAskAgain,
  shouldHydrateFromServer,
} from "../stores/thread-snapshot";
import {
  threadReadGuard,
  useThreadStreamStore,
  type ThreadStreamState,
} from "../stores/thread-stream-store";
import {
  queryKeys,
} from "./keys";
import {
  discardThreadSnapshot,
  hydrateThreadFromSnapshot,
  scheduleThreadSnapshot,
} from "./thread-snapshots";
import {
  useThreadInteractionStore,
} from "../stores/thread-interaction-store";
import {
  createFrameBatcher,
} from "./frame-batcher";
import {
  isThreadRefusal,
} from "./thread-access-loss";
import {
  helloDisagreesWithDetail,
} from "./thread-live-status";
import {
  useThread,
} from "./threads";

/**
 * Events that end or start a turn, or need the user, apply at once instead of waiting for
 * the frame batch: the query cache flips its live flag in the same message handler.
 */
const FLUSH_NOW_EVENTS: ReadonlySet<string> = new Set([
  "turn_started",
  "turn_completed",
  "turn_failed",
  "turn_cancelled",
  "thread_rewound",
  "approval_requested",
  "question_requested",
  "plan_proposed",
]);

/** How long after a failed read a chat that can't catch up is asked for again. No socket is open to tell. */
const RELOAD_AGAIN_MS = 5_000;

export interface UseThreadStreamResult {
  detail: ThreadDetail | undefined;
  stream: ThreadStreamState | undefined;
  wsStatus: WSConnectionStatus;
  isLoading: boolean;
  /** The thread detail is being (re)fetched: what the page holds may be out of date. */
  isFetching: boolean;
  error: Error | null;
  send: (message: WSClientMessage) => boolean;
}

export interface UseThreadStreamOptions {
  /**
   * The thread is shown beside the page's own thread (a side thread in the panel, TON-163): it
   * streams the same way but doesn't become the store's active thread.
   */
  secondary?: boolean;
}

export function useThreadStream(
  threadId: string | undefined,
  options?: UseThreadStreamOptions,
): UseThreadStreamResult {
  const platform = usePlatform();
  const queryClient = useQueryClient();
  const threadQuery = useThread(threadId);
  const stream = useThreadStreamStore((state) =>
    threadId ? state.threads[threadId] : undefined,
  );
  const clientRef = useRef<ThreadWSClient | null>(null);
  const secondary = Boolean(options?.secondary);

  // The thread on screen is never evicted from memory; opening it bumps its recency.
  useEffect(() => {
    if (!threadId) return;
    if (secondary) return useThreadStreamStore.getState().showBeside(threadId);
    useThreadStreamStore.getState().setActiveThread(threadId);
    return () => {
      if (useThreadStreamStore.getState().activeThreadId === threadId) {
        useThreadStreamStore.getState().setActiveThread(null);
      }
    };
  }, [threadId, secondary]);

  // No in-memory state yet: paint the persisted snapshot while the network loads.
  // The server detail then replaces it whatever its seq (shouldHydrateFromServer).
  useEffect(() => {
    if (!threadId || threadQuery.data) return;
    if (useThreadStreamStore.getState().threads[threadId]) return;
    void hydrateThreadFromSnapshot(threadId);
    // Only on thread switch; a later snapshot read could never win against live data.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId]);

  useEffect(() => {
    if (!threadId || !threadQuery.data) return;
    const current = useThreadStreamStore.getState().threads[threadId];
    // Avoid rebuilding the entire thread state on equal-seq background refetches;
    // only re-hydrate on first load, newer seqs, live-status divergence, or over a snapshot.
    if (shouldHydrateFromServer(current, threadQuery.data)) {
      useThreadStreamStore.getState().hydrate(threadId, threadQuery.data);
      scheduleThreadSnapshot(threadId);
    } else if (shouldAskAgain(current, threadQuery.data)) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(threadId), exact: true });
    }
  }, [threadId, threadQuery.data, queryClient]);

  // The server could not load the thread: never leave disk state standing in for it
  // (the page shows the error), and forget it for good when the thread is gone.
  const loadError = threadQuery.error;
  const loadedBefore = threadQuery.data !== undefined;
  useEffect(() => {
    if (!threadId || !loadError) return;
    const current = useThreadStreamStore.getState().threads[threadId];
    if (!current?.hydratedFromSnapshot) return;
    if (loadedBefore) {
      // The server gave this chat before, and it is only too old to catch up: it stays, and is asked for again.
      const again = setTimeout(() => void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(threadId), exact: true }), RELOAD_AGAIN_MS);
      return () => clearTimeout(again);
    }
    useThreadStreamStore.getState().clearThread(threadId);
    const status = (loadError as { status?: unknown }).status;
    if (status === 403 || status === 404) discardThreadSnapshot(threadId);
  }, [threadId, loadError, loadedBefore, queryClient]);

  // The WS resumes from the stream's seq, so it waits until server state replaced a
  // snapshot (one effect after the detail lands): never resume from disk state.
  const snapshotOnly = useThreadStreamStore((state) =>
    threadId ? Boolean(state.threads[threadId]?.hydratedFromSnapshot) : false,
  );
  const readyToStream =
    Boolean(threadId) && !threadQuery.isPending && !snapshotOnly && !isThreadRefusal(threadQuery.error);
  // A thread that was forgotten and given back starts over on a new socket.
  const forgotten = useThreadStreamStore((state) => (threadId ? state.forgotten[threadId] : undefined));

  useEffect(() => {
    if (!threadId || !readyToStream) return;

    const stillTheirs = threadReadGuard(threadId);
    const initialSeq =
      useThreadStreamStore.getState().threads[threadId]?.lastAppliedSeq ?? 0;

    const client = new ThreadWSClient({
      wsBaseUrl: platform.wsBaseUrl,
      getAuthToken: platform.getAuthToken,
      threadId,
      initialAfterSeq: initialSeq,
      getAfterSeq: () =>
        useThreadStreamStore.getState().threads[threadId]?.lastAppliedSeq ?? 0,
    });
    clientRef.current = client;

    // Coalesce WS replays and delta storms into one atomic store commit per animation frame
    // (TON-147): applied per message, a fast stream re-rendered the transcript 1,000+ times
    // a second. Turn boundaries flush at once so the page never sees a turn end late.
    const batcher = createFrameBatcher<{
      seq: number;
      ts: string;
      event: Extract<WSServerMessage, { type: "event" }>["event"];
    }>((batch) => {
      if (stillTheirs()) useThreadStreamStore.getState().applyEventsBatch(threadId, batch);
    });

    const unsubStatus = client.onStatusChange((status) => {
      if (stillTheirs()) useThreadStreamStore.getState().setWsStatus(threadId, status);
    });
    const unsubMsg = client.onMessage((msg) => {
      if (msg.type === "event") {
        batcher.push({ seq: msg.seq, ts: msg.ts, event: msg.event });
        if (FLUSH_NOW_EVENTS.has(msg.event.type)) batcher.flush();
      } else {
        useThreadStreamStore.getState().applyServerMessage(threadId, msg);
        if (msg.type === "error" && msg.code === "forbidden") {
          // The server cut this socket off the thread: ask whether it is still theirs to see.
          void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(threadId), exact: true });
        }
        if (msg.type === "error" && msg.code === "events_shortened") {
          // Away for longer than the server keeps every event: load the thread again instead of
          // catching up. The socket closes meanwhile and opens again from the new answer.
          useThreadStreamStore.getState().replaceWithNextAnswer(threadId);
          void queryClient.invalidateQueries({ queryKey: queryKeys.threads.detail(threadId), exact: true });
        }
        if (msg.type === "hello") {
          // The server says, on every (re)subscribe, which turn is live on the thread right
          // now. Keep the detail's live flag in step with it: a client that missed
          // turn_started (hot reload, a dropped socket, a wake while the tab slept) otherwise
          // showed a running thread with no loading at all (TON-138).
          const prev = queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail(threadId));
          if (helloDisagreesWithDetail(prev, msg.activeTurnId)) {
            void queryClient.invalidateQueries({
              queryKey: queryKeys.threads.detail(threadId),
              exact: true,
            });
          }
        }
        return;
      }
      const eventType = msg.event.type;
      if (eventType === "turn_started") {
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(threadId),
          (prev) =>
            prev
              ? {
                  ...prev,
                  liveActive: true,
                  activeTurnId: msg.event.turnId,
                  thread: {
                    ...prev.thread,
                    status: "running",
                    lastTurnId: msg.event.turnId,
                  },
                }
              : prev,
        );
      } else if (
        eventType === "turn_completed" ||
        eventType === "turn_failed" ||
        eventType === "turn_cancelled"
      ) {
        const nextStatus =
          eventType === "turn_failed" ? "error" : "idle";
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(threadId),
          (prev) =>
            prev
              ? {
                  ...prev,
                  liveActive: false,
                  activeTurnId: undefined,
                  thread: {
                    ...prev.thread,
                    status: nextStatus,
                  },
                }
              : prev,
        );
        // Context window changes after every turn; refresh lazily.
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.context(threadId),
        });
        // Persist the finished turn (after the batch above lands in the store).
        scheduleThreadSnapshot(threadId);
      } else if (eventType === "turn_usage") {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.context(threadId),
        });
      } else if (eventType === "thread_rewound") {
        // Rewound (here or in another tab / browser): queued messages sent into the removed
        // turns must never be sent again (TON-129). Overwrite the persisted window too.
        const ev = msg.event;
        useThreadInteractionStore
          .getState()
          .dropSteersForTurns(threadId, [ev.turnId, ...(ev.removedTurnIds ?? [])]);
        scheduleThreadSnapshot(threadId);
      } else if (eventType === "steer_cancelled") {
        // Withdrawn on the server (possibly from another tab): never send it from here.
        const ev = msg.event;
        if (ev.steerId) {
          useThreadInteractionStore
            .getState()
            .dismissSteerIds(threadId, [ev.steerId], Date.now());
        }
      }
    });

    client.connect();

    return () => {
      // What already arrived still lands (the socket resumes after the store's seq).
      batcher.flush();
      batcher.dispose();
      unsubStatus();
      unsubMsg();
      client.close();
      if (clientRef.current === client) {
        clientRef.current = null;
      }
    };
  }, [platform.wsBaseUrl, platform.getAuthToken, queryClient, readyToStream, threadId, forgotten]);

  const send = useCallback((message: WSClientMessage): boolean => {
    return clientRef.current?.send(message) ?? false;
  }, []);

  return {
    detail: threadQuery.data,
    stream,
    wsStatus: stream?.wsStatus ?? "idle",
    isLoading: threadQuery.isLoading,
    isFetching: threadQuery.isFetching,
    error: threadQuery.error,
    send,
  };
}
