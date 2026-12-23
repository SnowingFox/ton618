import assert from "node:assert/strict";
import { after, beforeEach, describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { createMemorySnapshotCache } from "../platform/snapshot-cache";
import type { AuthMe } from "../protocol/auth";
import type { ChatBlock } from "../protocol/blocks";
import type { ThreadDetail, TurnRecord } from "../protocol/targets";
import { queryKeys } from "../queries/keys";
import {
  bindThreadSnapshots,
  clearThreadSnapshots,
  discardThreadSnapshot,
  hydrateThreadFromSnapshot,
} from "../queries/thread-snapshots";
import {
  buildThreadSnapshot,
  shouldAskAgain,
  shouldHydrateFromServer,
  threadSnapshotScope,
} from "./thread-snapshot";
import { useThreadStreamStore } from "./thread-stream-store";
import { useWorkspaceStore } from "./workspace-store";

const TID = "thr_snap";
const API = "http://127.0.0.1:8618";

function turn(n: number, overrides: Partial<TurnRecord> = {}): TurnRecord {
  return {
    id: `turn_${n}`,
    threadId: TID,
    turnIndex: n,
    userMessage: `prompt ${n}`,
    harness: "claude-code",
    modelKey: "m",
    routeId: "r",
    status: "completed",
    startedAt: `2026-12-01T00:0${n % 10}:00Z`,
    completedAt: `2026-12-01T00:0${n % 10}:30Z`,
    ...overrides,
  } as TurnRecord;
}

function text(n: number, seq: number): ChatBlock {
  return {
    id: `blk_${n}_${seq}`,
    threadId: TID,
    turnId: `turn_${n}`,
    kind: "text",
    seq,
    content: `answer ${n}`,
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
  } as ChatBlock;
}

function detailWith(turnNumbers: number[], overrides: Partial<ThreadDetail> = {}): ThreadDetail {
  return {
    thread: {
      id: TID,
      targetId: "tgt",
      cwd: "/tmp",
      title: "Snapshot thread",
      harness: "claude-code",
      modelKey: "m",
      routeId: "r",
      status: "idle",
      lastActivityAt: "2026-12-01T00:00:00Z",
      createdAt: "2026-12-01T00:00:00Z",
      updatedAt: "2026-12-01T00:00:00Z",
    },
    turns: turnNumbers.map((n) => turn(n)),
    blocks: turnNumbers.map((n) => text(n, n * 10)),
    latestSeq: Math.max(0, ...turnNumbers.map((n) => n * 10)),
    totalTurns: Math.max(0, ...turnNumbers),
    hasMoreTurns: (turnNumbers[0] ?? 1) > 1,
    oldestTurnIndex: turnNumbers[0],
    liveActive: false,
    ...overrides,
  } as ThreadDetail;
}

function streamState() {
  return useThreadStreamStore.getState().threads[TID];
}

describe("buildThreadSnapshot", () => {
  beforeEach(() => useThreadStreamStore.getState().reset());

  it("keeps the last N server turns, never optimistic ones, and compacts attachments", () => {
    const detail = detailWith([1, 2, 3, 4, 5, 6, 7, 8]);
    const bigImage = `data:image/png;base64,${"A".repeat(6000)}`;
    detail.turns[7] = turn(8, {
      attachments: [
        { id: "att_big", kind: "image", name: "a.png", dataUrl: bigImage },
        { id: "att_small", kind: "image", name: "b.png", dataUrl: "data:image/png;base64,AAAA" },
        { id: "att_file", kind: "file", name: "c.mov", dataUrl: `data:video/quicktime;base64,${"B".repeat(6000)}` },
      ],
    });
    useThreadStreamStore.getState().hydrate(TID, detail);
    useThreadStreamStore.getState().addOptimisticTurn(TID, turn(99, { id: "optimistic-1", status: "running" }));

    const snap = buildThreadSnapshot(streamState()!, detail, { maxTurns: 6, apiBaseUrl: API });
    assert.ok(snap);
    assert.deepEqual(
      snap.turns.map((t) => t.id),
      ["turn_3", "turn_4", "turn_5", "turn_6", "turn_7", "turn_8"],
    );
    assert.ok(snap.blocks.every((b) => b.turnId !== "turn_1" && b.turnId !== "turn_2"));
    assert.equal(snap.oldestTurnIndex, 3);
    assert.equal(snap.totalTurns, 8);
    assert.equal(snap.hasMoreTurns, true);
    assert.equal(snap.latestSeq, 80);
    assert.equal(snap.liveActive, false);
    const atts = snap.turns[5]!.attachments!;
    assert.equal(atts[0]!.dataUrl, `${API}/api/threads/${TID}/attachments/att_big`);
    assert.equal(atts[1]!.dataUrl, "data:image/png;base64,AAAA");
    assert.equal(atts[2]!.dataUrl, undefined);
    // The live store state is untouched
    assert.equal(streamState()!.turnsById.turn_8!.attachments![0]!.dataUrl, bigImage);
  });

  it("never persists a thread as running", () => {
    const detail = detailWith([1], { thread: { ...detailWith([1]).thread, status: "running" } });
    useThreadStreamStore.getState().hydrate(TID, detail);
    const snap = buildThreadSnapshot(streamState()!, detail);
    assert.equal(snap?.thread.status, "idle");
    assert.equal(snap?.liveActive, false);
  });

  it("scopes by server, user and workspace and needs a user", () => {
    assert.equal(threadSnapshotScope(`${API}/`, "u1", "w1"), `${API}|u1|w1`);
    assert.notEqual(threadSnapshotScope(API, "u1", "w1"), threadSnapshotScope(API, "u2", "w1"));
    assert.notEqual(threadSnapshotScope(API, "u1", "w1"), threadSnapshotScope(API, "u1", "w2"));
    assert.equal(threadSnapshotScope(API, undefined, "w1"), null);
  });
});

describe("hydrating from a snapshot", () => {
  beforeEach(() => useThreadStreamStore.getState().reset());

  it("a newer-looking snapshot never blocks the server state after a rewind", () => {
    // Snapshot saved before the thread was rewound elsewhere: turns 1-5, seq 50
    const snapshot = detailWith([1, 2, 3, 4, 5]);
    useThreadStreamStore.getState().hydrate(TID, snapshot, { fromSnapshot: true });
    assert.equal(streamState()?.hydratedFromSnapshot, true);
    assert.equal(streamState()?.lastAppliedSeq, 50);

    // Server after the rewind: turns 1-3 and a lower block seq; latestSeq did not grow
    const server = detailWith([1, 2, 3], { latestSeq: 50 });
    assert.equal(shouldHydrateFromServer(streamState(), server), true);
    useThreadStreamStore.getState().hydrate(TID, server);
    const state = streamState()!;
    assert.deepEqual(state.turnOrder, ["turn_1", "turn_2", "turn_3"]);
    assert.ok(!("turn_4" in state.turnsById));
    assert.ok(state.blockOrder.every((id) => !id.startsWith("blk_4") && !id.startsWith("blk_5")));
    assert.equal(state.hydratedFromSnapshot, undefined);

    // From here on the normal seq gate applies
    assert.equal(shouldHydrateFromServer(state, server), false);
    assert.equal(shouldHydrateFromServer(state, { ...server, latestSeq: 51 }), true);
  });

  it("an answer read before a turn started never takes that turn away; the server is asked again", () => {
    const store = useThreadStreamStore.getState();
    const before = detailWith([1]);
    store.hydrate(TID, before);
    store.applyEvent(TID, before.latestSeq + 1, "2026-12-01T00:05:00Z", { type: "turn_started", turnId: "turn_2", userMessage: "next" });
    const state = streamState()!;
    assert.equal(shouldHydrateFromServer(state, before), false);
    assert.equal(shouldAskAgain(state, before), true);
    // One that says the same about the running turn needs no other read.
    assert.equal(shouldAskAgain(state, { ...before, liveActive: true, activeTurnId: "turn_2" }), false);
    // An answer as new as the stream still settles a turn whose end was missed.
    const ended = { ...before, latestSeq: state.lastAppliedSeq };
    assert.equal(shouldHydrateFromServer(state, ended), true);
    assert.equal(shouldAskAgain(state, ended), false);
  });

  it("server data replacing a snapshot keeps optimistic turns and drops snapshot history", () => {
    useThreadStreamStore.getState().hydrate(TID, detailWith([4, 5, 6]), { fromSnapshot: true });
    useThreadStreamStore.getState().addOptimisticTurn(TID, turn(7, { id: "optimistic-7", status: "running" }));
    useThreadStreamStore.getState().hydrate(TID, detailWith([5, 6]));
    assert.deepEqual(streamState()!.turnOrder, ["turn_5", "turn_6", "optimistic-7"]);
  });

  it("reuses unchanged snapshot objects so settled turns don't re-render", () => {
    useThreadStreamStore.getState().hydrate(TID, detailWith([1, 2]), { fromSnapshot: true });
    const before = streamState()!;
    useThreadStreamStore.getState().hydrate(TID, detailWith([1, 2]));
    const after = streamState()!;
    assert.equal(after.turnsById.turn_1, before.turnsById.turn_1);
    assert.equal(after.blocksById.blk_1_10, before.blocksById.blk_1_10);
  });

  it("keeps the hydrated thread record so a captain paints as a chat before its detail (TON-345)", () => {
    const snap = detailWith([1], { thread: { ...detailWith([1]).thread, isCaptain: true, captainKind: "workstream" } });
    useThreadStreamStore.getState().hydrate(TID, snap, { fromSnapshot: true });
    assert.equal(streamState()?.hydratedThread?.isCaptain, true);
    assert.equal(streamState()?.hydratedThread?.captainKind, "workstream");
    // The server detail replaces it with its own record.
    useThreadStreamStore.getState().hydrate(TID, detailWith([1]));
    assert.equal(streamState()?.hydratedThread?.isCaptain, undefined);
  });
});

describe("hydrateThreadFromSnapshot", () => {
  const me = { kind: "user", userId: "u1", workspaceId: "w1", signedIn: true } as AuthMe;
  let queryClient: QueryClient;
  let unbind: () => void = () => {};

  beforeEach(() => {
    unbind();
    useThreadStreamStore.getState().reset();
    useWorkspaceStore.setState({ activeWorkspaceId: "w1" });
    queryClient = new QueryClient();
  });

  after(() => {
    unbind();
    useThreadStreamStore.getState().reset();
    useWorkspaceStore.setState({ activeWorkspaceId: null });
  });

  async function seed(cache = createMemorySnapshotCache()) {
    const scope = threadSnapshotScope(API, "u1", "w1")!;
    await cache.put(scope, TID, detailWith([1, 2, 3]), 30);
    return cache;
  }

  it("paints a thread with no in-memory state from disk", async () => {
    const cache = await seed();
    unbind = bindThreadSnapshots(cache, queryClient, API);
    queryClient.setQueryData(queryKeys.auth.me(), me);
    assert.equal(await hydrateThreadFromSnapshot(TID), true);
    assert.deepEqual(streamState()!.turnOrder, ["turn_1", "turn_2", "turn_3"]);
    assert.equal(streamState()!.hydratedFromSnapshot, true);
  });

  it("does nothing for another user, or without a known identity", async () => {
    const cache = await seed();
    unbind = bindThreadSnapshots(cache, queryClient, API);
    queryClient.setQueryData(queryKeys.auth.me(), { ...me, userId: "u2" });
    assert.equal(await hydrateThreadFromSnapshot(TID), false);
    assert.equal(streamState(), undefined);
  });

  it("never overwrites state that arrived first", async () => {
    const cache = await seed();
    unbind = bindThreadSnapshots(cache, queryClient, API);
    queryClient.setQueryData(queryKeys.auth.me(), me);
    useThreadStreamStore.getState().hydrate(TID, detailWith([1, 2, 3, 4]));
    assert.equal(await hydrateThreadFromSnapshot(TID), false);
    assert.equal(streamState()!.turnOrder.length, 4);
    assert.equal(streamState()!.hydratedFromSnapshot, undefined);
  });

  it("discard and sign-out clear stored snapshots", async () => {
    const cache = await seed();
    unbind = bindThreadSnapshots(cache, queryClient, API);
    queryClient.setQueryData(queryKeys.auth.me(), me);
    discardThreadSnapshot(TID);
    assert.equal(await hydrateThreadFromSnapshot(TID), false);

    await seed(cache);
    clearThreadSnapshots();
    assert.equal(await hydrateThreadFromSnapshot(TID), false);
  });
});
