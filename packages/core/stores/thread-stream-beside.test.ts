import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import type { ThreadDetail } from "../protocol/targets";
import { MAX_RETAINED_THREADS, useThreadStreamStore } from "./thread-stream-store";

const detail = (id: string) =>
  ({ thread: { id, title: id, status: "idle" }, turns: [], blocks: [], latestSeq: 1 }) as unknown as ThreadDetail;

describe("a thread shown beside the page (TON-219)", () => {
  const store = () => useThreadStreamStore.getState();
  const open = (id: string) => {
    store().setActiveThread(id);
    store().hydrate(id, detail(id));
  };
  const openMany = (prefix: string) => {
    for (let i = 0; i < MAX_RETAINED_THREADS + 3; i += 1) open(`${prefix}${i}`);
  };
  beforeEach(() => store().reset());

  it("stays in memory until every view of it is closed", () => {
    open("beside");
    const close = store().showBeside("beside");
    const closeSecond = store().showBeside("beside");
    openMany("t");
    assert.ok("beside" in store().threads);
    close();
    close(); // Closing twice counts once: the other view still shows it.
    openMany("u");
    assert.ok("beside" in store().threads);
    closeSecond();
    open("next");
    assert.ok(!("beside" in store().threads));
    assert.deepEqual(store().besideThreads, {});
  });
});
