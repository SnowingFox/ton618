import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import {
  clearBtwInFlight,
  markBtwInFlight,
  useThreadInteractionStore,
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
});
