import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import { closePersonStorage, openPersonStorage, personStorage } from "../platform/person-storage";
import {
  STEER_QUEUE_MAX_AGE_MS,
  restorePersistedSteerQueue,
  useThreadInteractionStore,
  type ThreadQueuedSteer,
} from "./thread-interaction-store";

describe("useThreadInteractionStore", () => {
  beforeEach(() => {
    useThreadInteractionStore.getState().reset();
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
    openPersonStorage("ana", null);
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
    const saved = personStorage.getItem("ton618.thread-interactions");
    assert.ok(saved?.includes("after this, also update the docs"));
    useThreadInteractionStore.setState({ steerQueueByThread: {} });
    personStorage.setItem("ton618.thread-interactions", saved!);
    await useThreadInteractionStore.persist.rehydrate();

    const restored = useThreadInteractionStore.getState().steerQueueByThread.t1;
    assert.equal(restored?.length, 1);
    assert.equal(restored?.[0]?.text, "after this, also update the docs");
    assert.equal(restored?.[0]?.steerId, "srv-1");
    assert.equal(restored?.[0]?.status, "queued");
    // Restored rows are settled against the server, never sent on their own (TON-129).
    assert.equal(restored?.[0]?.restored, true);
    closePersonStorage("ana");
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
    assert.ok(out.every((q) => q.restored === true));
  });
});
