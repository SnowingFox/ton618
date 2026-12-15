import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { createFrameBatcher } from "./frame-batcher";

/*
 * TON-147: every stream delta from the thread socket was applied as its own store commit
 * (one per microtask), so a fast model re-rendered the transcript 1,000+ times a second.
 * The batcher coalesces everything that arrives between two frames into one commit.
 */

function fakeFrames() {
  let next = 1;
  const frames = new Map<number, () => void>();
  const timers = new Map<number, () => void>();
  return {
    requestFrame: (cb: () => void) => {
      const id = next++;
      frames.set(id, cb);
      return id;
    },
    cancelFrame: (id: number) => {
      frames.delete(id);
    },
    setTimer: (cb: () => void) => {
      const id = next++;
      timers.set(id, cb);
      return id;
    },
    clearTimer: (id: unknown) => {
      timers.delete(id as number);
    },
    /** Run the frame callbacks scheduled so far (one animation frame). */
    frame() {
      const due = [...frames.values()];
      frames.clear();
      for (const cb of due) cb();
    },
    /** Fire the fallback timers (no frames: hidden tab). */
    timeout() {
      const due = [...timers.values()];
      timers.clear();
      for (const cb of due) cb();
    },
    get pendingFrames() {
      return frames.size;
    },
    get pendingTimers() {
      return timers.size;
    },
  };
}

describe("createFrameBatcher", () => {
  test("a burst of 300 deltas between two frames applies as one batch", () => {
    const env = fakeFrames();
    const batches: number[][] = [];
    const batcher = createFrameBatcher<number>((items) => batches.push(items), env);
    for (let i = 0; i < 300; i += 1) batcher.push(i);
    assert.equal(batches.length, 0);
    assert.equal(env.pendingFrames, 1);
    env.frame();
    assert.equal(batches.length, 1);
    assert.equal(batches[0]?.length, 300);
    assert.equal(batches[0]?.[299], 299);
    // Nothing left scheduled once the frame ran
    assert.equal(env.pendingFrames, 0);
    assert.equal(env.pendingTimers, 0);
  });

  test("300 deltas spread over 12 frames are 12 commits, in order", () => {
    const env = fakeFrames();
    const batches: number[][] = [];
    const batcher = createFrameBatcher<number>((items) => batches.push(items), env);
    for (let i = 0; i < 300; i += 1) {
      batcher.push(i);
      if (i % 25 === 24) env.frame();
    }
    assert.equal(batches.length, 12);
    assert.deepEqual(batches.flat(), Array.from({ length: 300 }, (_, i) => i));
  });

  test("without frames (hidden tab) the fallback timer flushes", () => {
    const env = fakeFrames();
    const batches: string[][] = [];
    const batcher = createFrameBatcher<string>((items) => batches.push(items), env);
    batcher.push("a");
    batcher.push("b");
    env.timeout();
    assert.deepEqual(batches, [["a", "b"]]);
    // The frame that never ran was cancelled
    assert.equal(env.pendingFrames, 0);
  });

  test("flush applies at once (turn boundaries) and dispose drops what is pending", () => {
    const env = fakeFrames();
    const batches: string[][] = [];
    const batcher = createFrameBatcher<string>((items) => batches.push(items), env);
    batcher.push("delta");
    batcher.push("turn_completed");
    batcher.flush();
    assert.deepEqual(batches, [["delta", "turn_completed"]]);
    batcher.flush();
    assert.equal(batches.length, 1);
    batcher.push("late");
    batcher.dispose();
    env.frame();
    env.timeout();
    batcher.push("after dispose");
    env.frame();
    assert.equal(batches.length, 1);
    assert.equal(batcher.size, 0);
  });
});
