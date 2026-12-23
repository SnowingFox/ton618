import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it as test } from "node:test";
import { whenSeen } from "./ad-view";

const MS = 60;
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const real = { observer: globalThis.IntersectionObserver, document: globalThis.document };

let page: EventTarget & { visibilityState: string };
let show: (ratio: number) => void;
let pending: Array<{ intersectionRatio: number }>;
let connected: boolean;

beforeEach(() => {
  page = Object.assign(new EventTarget(), { visibilityState: "visible" });
  pending = [];
  connected = false;
  globalThis.document = page as unknown as Document;
  globalThis.IntersectionObserver = class {
    constructor(callback: (entries: unknown[]) => void) {
      show = (ratio) => callback([{ intersectionRatio: ratio }]);
    }
    observe() { connected = true; }
    disconnect() { connected = false; }
    takeRecords() { return pending; }
  } as unknown as typeof IntersectionObserver;
});
afterEach(() => {
  globalThis.IntersectionObserver = real.observer;
  globalThis.document = real.document;
});
const tab = (state: "visible" | "hidden") => {
  page.visibilityState = state;
  page.dispatchEvent(new Event("visibilitychange"));
};
const watch = () => {
  const seen = { count: 0 };
  return Object.assign(seen, { stop: whenSeen({} as Element, () => (seen.count += 1), MS) });
};

describe("whenSeen", () => {
  test("once, after half of it was on screen long enough", async () => {
    const seen = watch();
    show(0.5);
    await wait(MS / 3);
    assert.equal(seen.count, 0);
    await wait(MS * 2);
    assert.equal(seen.count, 1);
    assert.equal(connected, false);
    tab("hidden");
    tab("visible");
    await wait(MS * 2);
    assert.equal(seen.count, 1);
  });
  test("never in a tab that stays hidden, or with less than half on screen", async () => {
    const seen = watch();
    show(0.49);
    await wait(MS * 2);
    tab("hidden");
    show(1);
    await wait(MS * 2);
    assert.equal(seen.count, 0);
  });
  test("leaving the tab or scrolling away starts the time again", async () => {
    const seen = watch();
    show(1);
    await wait(MS / 2);
    tab("hidden");
    await wait(MS * 2);
    assert.equal(seen.count, 0);
    tab("visible");
    await wait(MS / 2);
    show(0.1);
    await wait(MS * 2);
    assert.equal(seen.count, 0);
    show(1);
    await wait(MS * 2);
    assert.equal(seen.count, 1);
  });
  test("checks once more at the end, and does nothing after it was stopped", async () => {
    const late = watch();
    pending = [{ intersectionRatio: 0 }];
    show(1);
    await wait(MS * 2);
    assert.equal(late.count, 0);
    pending = [];
    const stopped = watch();
    show(1);
    stopped.stop();
    await wait(MS * 2);
    assert.equal(stopped.count, 0);
  });
});
