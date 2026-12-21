import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import type { SteerBlock } from "../protocol/blocks";
import type { ThreadDetail } from "../protocol/targets";
import { useThreadStreamStore } from "./thread-stream-store";

// TON-332 M4: the client cached a steer's attachments under both its steer id and
// "<turnId>:<text>". Once same-sender bursts became separate steers, two steers with the same
// text but different ids both picked up the first one's image (live and on a warm refresh).

const TID = "thr-ton332-m4";
const TURN = "turn-m4";
const IMG = { id: "att-1", kind: "image" as const, name: "a.png", mimeType: "image/png", dataUrl: "/a.png" };

function detail(blocks: SteerBlock[]): ThreadDetail {
  return {
    thread: {
      id: TID,
      targetId: "tgt",
      cwd: "/repo",
      title: "T",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "official",
      effort: "high",
      status: "running",
      lastActivityAt: "2026-12-21T10:00:00Z",
      createdAt: "2026-12-21T10:00:00Z",
      updatedAt: "2026-12-21T10:00:00Z",
    },
    turns: [
      {
        id: TURN,
        threadId: TID,
        userMessage: "go",
        harness: "claude-code",
        modelKey: "claude-opus-5-5",
        routeId: "official",
        status: "running",
        startedAt: "2026-12-21T10:00:00Z",
      },
    ],
    blocks,
    latestSeq: 0,
  };
}

function steerBlock(id: string): SteerBlock | undefined {
  const blk = useThreadStreamStore.getState().threads[TID]?.blocksById[`steer-${id}`];
  return blk?.kind === "steer" ? blk : undefined;
}

describe("steer attachments are keyed by steer id (TON-332 M4)", () => {
  beforeEach(() => useThreadStreamStore.getState().reset());

  it("two identified steers with the same text keep their own attachments, live and on warm refresh", () => {
    const store = useThreadStreamStore.getState();
    store.hydrate(TID, detail([]));
    // The composer remembered the first send's image (by steer id and by turn + text).
    store.rememberSteerAttachments(TID, ["s1", `${TURN}:ok`], [IMG]);
    store.applyEvent(TID, 1, "2026-12-21T10:00:01Z", { type: "turn_steered", turnId: TURN, steerId: "s1", text: "ok", steerText: "ok", attachments: [IMG] });
    store.applyEvent(TID, 2, "2026-12-21T10:00:02Z", { type: "turn_steered", turnId: TURN, steerId: "s2", text: "ok", steerText: "ok" });
    assert.equal(steerBlock("s1")?.attachments?.length, 1);
    assert.deepEqual(steerBlock("s2")?.attachments ?? [], [], "live: s2 must not borrow s1's image");

    // Warm refresh: the server blocks (s1 with its image, s2 without) re-hydrate over the live state.
    store.hydrate(
      TID,
      { ...detail([
        { id: "steer-s1", turnId: TURN, seq: 1, kind: "steer", steerId: "s1", text: "ok", steerText: "ok", attachments: [IMG] },
        { id: "steer-s2", turnId: TURN, seq: 2, kind: "steer", steerId: "s2", text: "ok", steerText: "ok" },
      ]), latestSeq: 2 },
    );
    assert.equal(steerBlock("s1")?.attachments?.length, 1);
    assert.deepEqual(steerBlock("s2")?.attachments ?? [], [], "warm refresh: s2 must not borrow s1's image");
  });

  it("a legacy steer without an id still finds its attachments by turn + text", () => {
    const store = useThreadStreamStore.getState();
    store.hydrate(TID, detail([]));
    store.rememberSteerAttachments(TID, [`${TURN}:legacy`], [IMG]);
    store.applyEvent(TID, 1, "2026-12-21T10:00:01Z", { type: "turn_steered", turnId: TURN, text: "legacy", steerText: "legacy" });
    const blk = useThreadStreamStore.getState().threads[TID]?.blocksById[`steer-${TURN}-1`];
    assert.equal(blk?.kind === "steer" ? blk.attachments?.length : 0, 1);
  });
});
