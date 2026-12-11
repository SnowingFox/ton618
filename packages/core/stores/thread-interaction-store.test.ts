import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import { getCoreStorageAdapter } from "../platform/storage";
import {
  STEER_QUEUE_MAX_AGE_MS,
  clearBtwInFlight,
  markBtwInFlight,
  restorePersistedSteerQueue,
  useThreadInteractionStore,
  type ThreadQueuedSteer,
} from "./thread-interaction-store";

describe("useThreadInteractionStore", () => {
  beforeEach(() => {
    useThreadInteractionStore.getState().reset();
  });

  it("persists and hydrates /btw entries without duplicating or losing in-flight items", () => {
    const store = useThreadInteractionStore.getState();

    store.addPendingBtw("t1", {
      id: "local-1",
      question: "Why no subagent?",
      status: "pending",
      createdAt: "2026-12-10T06:00:00.000Z",
    });
    markBtwInFlight("local-1");

    // Reconcile while in-flight keeps it pending
    store.reconcileStalePendingBtw("t1");
    assert.equal(
      useThreadInteractionStore.getState().btwByThread.t1?.[0]?.status,
      "pending",
    );

    // Server returns an earlier completed /btw entry
    store.hydrateBtw("t1", [
      {
        id: "srv-0",
        threadId: "t1",
        question: "Earlier Q",
        answer: "Earlier A",
        model: "claude-opus-5-5",
        durationMs: 1200,
        createdAt: "2026-12-10T05:50:00.000Z",
      },
    ]);

    const afterHydrate = useThreadInteractionStore.getState().btwByThread.t1 ?? [];
    assert.deepEqual(
      afterHydrate.map((e) => e.id),
      ["srv-0", "local-1"],
    );

    // Resolve the in-flight item with server ID
    clearBtwInFlight("local-1");
    store.resolveBtw("t1", "local-1", {
      id: "srv-1",
      threadId: "t1",
      question: "Why no subagent?",
      answer: "Subagent was launched right after.",
      model: "claude-opus-5-5",
      durationMs: 2400,
      createdAt: "2026-12-10T06:00:05.000Z",
    });

    const resolved = useThreadInteractionStore.getState().btwByThread.t1 ?? [];
    assert.equal(resolved.length, 2);
    assert.equal(resolved[1]?.id, "srv-1");
    assert.equal(resolved[1]?.status, "done");
    assert.equal(resolved[1]?.answer, "Subagent was launched right after.");

    // Re-hydrating same server entries does not duplicate
    store.hydrateBtw("t1", [
      {
        id: "srv-0",
        threadId: "t1",
        question: "Earlier Q",
        answer: "Earlier A",
        createdAt: "2026-12-10T05:50:00.000Z",
      },
      {
        id: "srv-1",
        threadId: "t1",
        question: "Why no subagent?",
        answer: "Subagent was launched right after.",
        createdAt: "2026-12-10T06:00:05.000Z",
      },
    ]);
    assert.equal(useThreadInteractionStore.getState().btwByThread.t1?.length, 2);
  });

  it("reconciles orphaned pending /btw entries after cold reload", () => {
    const store = useThreadInteractionStore.getState();
    store.addPendingBtw("t1", {
      id: "orphan-1",
      question: "Lost in reload",
      status: "pending",
      createdAt: "2026-12-10T06:00:00.000Z",
    });
    store.reconcileStalePendingBtw("t1");
    const entry = useThreadInteractionStore.getState().btwByThread.t1?.[0];
    assert.equal(entry?.status, "error");
    assert.ok(entry?.error?.includes("Retry"));
  });

  it("updateSteer never regresses delivered status back to queued", () => {
    const store = useThreadInteractionStore.getState();
    store.enqueueSteer("t1", {
      id: "q-1",
      text: "merge now",
      turnId: "turn-1",
      baseline: 0,
      status: "sending",
      createdAt: 1000,
    });

    store.updateSteer("t1", "q-1", {
      status: "delivered",
      acknowledgedAt: 1100,
    });

    store.updateSteer("t1", "q-1", {
      status: "queued",
      steerId: "srv-steer-1",
      turnId: "turn-1",
    });

    const item = useThreadInteractionStore.getState().steerQueueByThread.t1?.[0];
    assert.equal(item?.status, "delivered");
    assert.equal(item?.acknowledgedAt, 1100);
    assert.equal(item?.steerId, "srv-steer-1");
  });

  it("persists the steer queue so Next-step messages survive a page reload", async () => {
    const store = useThreadInteractionStore.getState();
    const now = Date.now();
    store.enqueueSteer("t1", {
      id: "held-1",
      text: "after this, also update the docs",
      turnId: "turn-9",
      baseline: 0,
      status: "queued",
      steerId: "srv-1",
      createdAt: now,
    });

    // Simulate a reload: keep what was saved, wipe in-memory state (which also
    // saves the wipe), put the saved copy back, then rehydrate like a fresh page.
    const storage = getCoreStorageAdapter();
    const saved = storage.getItem("ton618.thread-interactions");
    assert.ok(saved?.includes("after this, also update the docs"));
    useThreadInteractionStore.setState({ steerQueueByThread: {} });
    storage.setItem("ton618.thread-interactions", saved!);
    await useThreadInteractionStore.persist.rehydrate();

    const restored = useThreadInteractionStore.getState().steerQueueByThread.t1;
    assert.equal(restored?.length, 1);
    assert.equal(restored?.[0]?.text, "after this, also update the docs");
    assert.equal(restored?.[0]?.steerId, "srv-1");
    assert.equal(restored?.[0]?.status, "queued");
  });
});

describe("restorePersistedSteerQueue", () => {
  const base = (over: Partial<ThreadQueuedSteer>): ThreadQueuedSteer => ({
    id: "x",
    text: "msg",
    turnId: "turn-1",
    baseline: 0,
    status: "queued",
    createdAt: 1_000_000,
    ...over,
  });

  it("keeps server-held rows, turns unconfirmed sends local, drops settled and stale rows", () => {
    const now = 1_000_000 + 5_000;
    const out = restorePersistedSteerQueue(
      [
        base({ id: "held", steerId: "srv-1", busy: true }),
        base({ id: "sending", status: "sending", steerId: "srv-2" }),
        base({ id: "local", localOnly: true }),
        base({ id: "delivered", status: "delivered" }),
        base({ id: "leaving", acknowledgedAt: 1_000_100 }),
        base({ id: "ancient", createdAt: now - STEER_QUEUE_MAX_AGE_MS - 1 }),
      ],
      now,
    );

    assert.deepEqual(
      out.map((q) => q.id),
      ["held", "sending", "local"],
    );
    const held = out.find((q) => q.id === "held");
    assert.equal(held?.busy, undefined);
    assert.equal(held?.steerId, "srv-1");
    const sending = out.find((q) => q.id === "sending");
    assert.equal(sending?.status, "queued");
    assert.equal(sending?.localOnly, true);
    assert.equal(sending?.steerId, undefined);
  });
});
