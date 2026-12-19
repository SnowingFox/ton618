import { beforeEach, describe, expect, test } from "bun:test";
import {
  getCoreStorageAdapter,
  restorePersistedSteerQueue,
  useThreadInteractionStore,
  useThreadStreamStore,
  type ChatBlock,
  type StreamEvent,
  type ThreadDetail,
  type TurnRecord,
} from "@galaxia/core";
import {
  findUndeliveredSteers,
  settleRestoredSteers,
  shouldAutoFlushLocalSteers,
  type QueuedSteer,
} from "./steer-queue";

const NOW = 1_000_000;

const steer = (over: Partial<QueuedSteer>): QueuedSteer => ({
  id: "q1",
  text: "G3-STEER delete the scratch branch",
  turnId: "turn-1",
  baseline: 0,
  steerId: "s1",
  status: "queued",
  createdAt: NOW,
  ...over,
});

function turn(id: string, index: number, status: TurnRecord["status"] = "completed"): TurnRecord {
  return {
    id,
    threadId: "th1",
    turnIndex: index,
    userMessage: `message ${index}`,
    harness: "claude-code",
    modelKey: "m",
    routeId: "",
    status,
    startedAt: "2026-12-15T10:00:00Z",
  } as TurnRecord;
}

describe("restored steers are never replayed (TON-129)", () => {
  beforeEach(() => {
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
  });

  test("cross-tab: a steer rewound away in another browser is dropped, never sent", () => {
    // Browser A queued a steer into turn-1 and closed the tab: it sits in localStorage.
    useThreadInteractionStore.getState().enqueueSteer("th1", steer({}));
    const storage = getCoreStorageAdapter();
    const saved = storage.getItem("galaxia.thread-interactions")!;
    expect(saved).toContain("G3-STEER");

    // Browser A opens again: the persisted queue is restored on load.
    const restored = restorePersistedSteerQueue(
      JSON.parse(saved).state.steerQueueByThread.th1,
      NOW + 5_000,
    );
    expect(restored.map((q) => q.restored)).toEqual([true]);

    // Browser B rewound to the first message meanwhile: the server has no turns left.
    const detail: ThreadDetail = {
      thread: { id: "th1", title: "t", status: "idle" } as ThreadDetail["thread"],
      turns: [],
      blocks: [],
      latestSeq: 12,
    };
    // The old automatic path no longer picks it up...
    expect(findUndeliveredSteers(restored, null, null)).toHaveLength(0);
    expect(shouldAutoFlushLocalSteers(restored, { ready: true, isStreaming: false })).toBe(false);
    // ...and settling it against the server drops it: nothing is sent, nothing comes back.
    const known = new Set(detail.turns.map((t) => t.id));
    const settled = settleRestoredSteers(restored, {
      liveActiveTurnId: null,
      turnExists: (id) => known.has(id),
    });
    expect(settled.drop.map((q) => q.id)).toEqual(["q1"]);
    expect(settled.toComposer).toHaveLength(0);
  });

  test("a restored steer whose turn ended goes back to the composer instead of being sent", () => {
    const known = new Set(["turn-1"]);
    const settled = settleRestoredSteers([steer({ restored: true })], {
      liveActiveTurnId: null,
      turnExists: (id) => known.has(id),
    });
    expect(settled.drop).toHaveLength(0);
    expect(settled.toComposer.map((q) => q.id)).toEqual(["q1"]);
  });

  test("a restored steer waits while the server confirms its turn is live", () => {
    const settled = settleRestoredSteers([steer({ restored: true })], {
      liveActiveTurnId: "turn-1",
      turnExists: () => true,
    });
    expect(settled.drop).toHaveLength(0);
    expect(settled.toComposer).toHaveLength(0);
  });

  test("a restored local row (never reached the server) goes back to the composer", () => {
    const local = steer({ restored: true, localOnly: true, steerId: undefined });
    expect(shouldAutoFlushLocalSteers([local], { ready: true, isStreaming: false })).toBe(false);
    const settled = settleRestoredSteers([local], {
      liveActiveTurnId: null,
      turnExists: () => true,
    });
    expect(settled.toComposer.map((q) => q.id)).toEqual(["q1"]);
  });

  test("a restored row with a request in flight is not settled yet", () => {
    const settled = settleRestoredSteers(
      [steer({ restored: true, status: "sending" }), steer({ id: "q2", restored: true, busy: true })],
      { liveActiveTurnId: null, turnExists: () => false },
    );
    expect(settled.drop).toHaveLength(0);
    expect(settled.toComposer).toHaveLength(0);
  });

  test("rows queued in this page are left to the normal flow", () => {
    const settled = settleRestoredSteers([steer({})], {
      liveActiveTurnId: null,
      turnExists: () => false,
    });
    expect(settled.drop).toHaveLength(0);
    expect(settled.toComposer).toHaveLength(0);
    expect(findUndeliveredSteers([steer({})], null).map((q) => q.id)).toEqual(["q1"]);
  });

  test("opening the thread marks rows queued earlier as restored", () => {
    const store = useThreadInteractionStore.getState();
    store.enqueueSteer("th1", steer({}));
    store.enqueueSteer("th1", steer({ id: "leaving", acknowledgedAt: NOW }));
    store.markSteersRestored("th1");
    const queue = useThreadInteractionStore.getState().steerQueueByThread.th1 ?? [];
    expect(queue.find((q) => q.id === "q1")?.restored).toBe(true);
    expect(queue.find((q) => q.id === "leaving")?.restored).toBeUndefined();
  });

  test("thread_rewound and steer_cancelled clear the queue in an open tab", () => {
    const store = useThreadInteractionStore.getState();
    store.enqueueSteer("th1", steer({ id: "a", turnId: "turn-1", steerId: "s-a" }));
    store.enqueueSteer("th1", steer({ id: "b", turnId: "turn-2", steerId: "s-b" }));
    store.enqueueSteer("th1", steer({ id: "c", turnId: "turn-1", steerId: "s-c" }));
    store.dropSteersForTurns("th1", ["turn-2"]);
    store.dismissSteerIds("th1", ["s-c"], NOW + 1);
    const queue = useThreadInteractionStore.getState().steerQueueByThread.th1 ?? [];
    expect(queue.map((q) => q.id)).toEqual(["a", "c"]);
    expect(queue.find((q) => q.id === "c")?.acknowledgedAt).toBe(NOW + 1);
    expect(findUndeliveredSteers(queue, null).map((q) => q.id)).toEqual(["a"]);
  });

  test("a local rewind trims the stream in place instead of clearing it (TON-40)", () => {
    const stream = useThreadStreamStore.getState();
    stream.hydrate("th1", {
      thread: { id: "th1", title: "t", status: "idle" } as ThreadDetail["thread"],
      turns: [turn("turn-1", 1), turn("turn-2", 2)],
      blocks: [
        { kind: "text", id: "b1", turnId: "turn-1", content: "a" } as ChatBlock,
        { kind: "text", id: "b2", turnId: "turn-2", content: "b" } as ChatBlock,
      ],
      latestSeq: 5,
    });
    stream.setWsStatus("th1", "connected");
    stream.removeTurns("th1", ["turn-2"]);
    const after = useThreadStreamStore.getState().threads.th1!;
    expect(after.turnOrder).toEqual(["turn-1"]);
    expect(after.blockOrder).toEqual(["b1"]);
    expect(after.wsStatus).toBe("connected");
    expect(after.lastAppliedSeq).toBe(5);
    // The WS event that follows is a no-op on the trimmed stream.
    stream.applyEventsBatch("th1", [
      {
        seq: 6,
        ts: "2026-12-15T10:00:00Z",
        event: { type: "thread_rewound", turnId: "turn-2", removedTurnIds: ["turn-2"], filesRestored: false } as StreamEvent,
      },
    ]);
    expect(useThreadStreamStore.getState().threads.th1?.turnOrder).toEqual(["turn-1"]);
  });
});
