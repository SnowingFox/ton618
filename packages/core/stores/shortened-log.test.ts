import assert from "node:assert/strict";
import { afterEach, describe, it } from "node:test";
import type { ChatBlock } from "../protocol/blocks";
import type { ThreadDetail, TurnRecord } from "../protocol/targets";
import { useThreadStreamStore } from "./thread-stream-store";

// The page was away for longer than the server keeps every event (TON-562). What it holds of a turn that ended
// meanwhile is half of it, and its events are gone: only the server's next answer has the rest.

const turn = (n: number) => ({ id: `t${n}`, threadId: "th", turnIndex: n, userMessage: `Go ${n}`, status: "completed" }) as TurnRecord;
const text = (n: number, content: string) => ({ id: `b${n}`, turnId: `t${n}`, seq: n, kind: "text", content }) as ChatBlock;
const detail = (turns: number[], blocks: ChatBlock[], latestSeq: number, extra: Partial<ThreadDetail> = {}) =>
  ({ thread: { id: "th" }, turns: turns.map(turn), blocks, latestSeq, ...extra }) as unknown as ThreadDetail;
const store = () => useThreadStreamStore.getState();
const texts = () => store().threads["th"]!.blockOrder.map((id) => (store().threads["th"]!.blocksById[id] as { content?: string }).content);

describe("a thread whose log was shortened", () => {
  afterEach(() => store().clearThread("th"));

  it("stays on screen, and the next answer replaces all of it", () => {
    store().hydrate("th", detail([1, 2], [text(1, "One"), text(2, "Tw")], 20));
    store().markTooOldToCatchUp("th");
    assert.deepEqual(texts(), ["One", "Tw"]);
    assert.equal(store().threads["th"]!.hydratedFromSnapshot, undefined); // the server gave it: it is no copy from disk
    store().hydrate("th", detail([2, 3], [text(2, "Two"), text(3, "Three")], 20, { hasMoreTurns: true, oldestTurnIndex: 2, totalTurns: 3 }));
    assert.deepEqual(texts(), ["Two", "Three"]);
    assert.equal(store().threads["th"]!.tooOldToCatchUp, undefined);
  });

  it("does nothing for a thread that is not there", () => {
    store().markTooOldToCatchUp("other");
    assert.equal("other" in store().threads, false);
  });
});
