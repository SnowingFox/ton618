import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { createHoverIntent } from "./hover-intent";

function fakeTimers() {
  let now = 0;
  let nextId = 1;
  const pending = new Map<number, { at: number; fn: () => void }>();
  return {
    timers: {
      setTimeout: (fn: () => void, ms: number) => {
        const id = nextId++;
        pending.set(id, { at: now + ms, fn });
        return id;
      },
      clearTimeout: (handle: unknown) => {
        pending.delete(handle as number);
      },
    },
    advance(ms: number) {
      now += ms;
      for (const [id, t] of [...pending]) {
        if (t.at <= now) {
          pending.delete(id);
          t.fn();
        }
      }
    },
    pendingCount: () => pending.size,
  };
}

describe("createHoverIntent", () => {
  test("fires only after the pointer rests for the delay", () => {
    const clock = fakeTimers();
    const fired: string[] = [];
    const intent = createHoverIntent((k) => fired.push(k), 150, clock.timers);
    intent.enter("a");
    clock.advance(149);
    assert.deepEqual(fired, []);
    clock.advance(1);
    assert.deepEqual(fired, ["a"]);
  });

  test("sweeping across rows fetches nothing until one row is rested on", () => {
    const clock = fakeTimers();
    const fired: string[] = [];
    const intent = createHoverIntent((k) => fired.push(k), 150, clock.timers);
    for (const key of ["a", "b", "c", "d"]) {
      intent.enter(key);
      clock.advance(40);
      intent.leave(key);
    }
    clock.advance(1000);
    assert.deepEqual(fired, []);
    intent.enter("e");
    clock.advance(150);
    assert.deepEqual(fired, ["e"]);
  });

  test("moving to another row restarts the wait for that row", () => {
    const clock = fakeTimers();
    const fired: string[] = [];
    const intent = createHoverIntent((k) => fired.push(k), 150, clock.timers);
    intent.enter("a");
    clock.advance(100);
    intent.enter("b");
    clock.advance(100);
    assert.deepEqual(fired, []);
    clock.advance(50);
    assert.deepEqual(fired, ["b"]);
    assert.equal(clock.pendingCount(), 0);
  });

  test("a stale leave for another row does not cancel the pending one", () => {
    const clock = fakeTimers();
    const fired: string[] = [];
    const intent = createHoverIntent((k) => fired.push(k), 150, clock.timers);
    intent.enter("b");
    intent.leave("a");
    clock.advance(150);
    assert.deepEqual(fired, ["b"]);
  });

  test("cancel drops the pending fire", () => {
    const clock = fakeTimers();
    const fired: string[] = [];
    const intent = createHoverIntent((k) => fired.push(k), 150, clock.timers);
    intent.enter("a");
    intent.cancel();
    clock.advance(500);
    assert.deepEqual(fired, []);
  });
});
