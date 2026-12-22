import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { SizeFollower, springAtRest, springStep, type BoxSize, type SpringValue } from "./follow-size";

/* TON-389: one way to follow a size that keeps changing. */

const run = (from: SpringValue, target: number, seconds: number, steps: number) => {
  const out = [from];
  for (let i = 0; i < steps; i += 1) out.push(springStep(out.at(-1)!, target, seconds / steps));
  return out;
};

describe("the spring", () => {
  test("starts slowly, never passes its target and comes to rest", () => {
    const path = run({ value: 0, speed: 0 }, 100, 0.6, 36).map((s) => s.value);
    const steps = path.slice(1).map((v, i) => v - path[i]!);
    expect(steps[0]!).toBeLessThan(Math.max(...steps) * 0.75);
    expect(Math.max(...path)).toBeLessThanOrEqual(100);
    expect(steps.every((d) => d >= 0)).toBe(true);
    expect(springAtRest(run({ value: 0, speed: 0 }, 100, 0.6, 36).at(-1)!, 100)).toBe(true);
  });

  test("one slow frame lands where many short ones do", () => {
    const slow = springStep({ value: 0, speed: 0 }, 100, 0.1);
    const fast = run({ value: 0, speed: 0 }, 100, 0.1, 12).at(-1)!;
    expect(slow.value).toBeCloseTo(fast.value, 6);
    expect(slow.speed).toBeCloseTo(fast.speed, 6);
  });
});

describe("SizeFollower", () => {
  const g = globalThis as Record<string, unknown>;
  const saved = { raf: g.requestAnimationFrame, caf: g.cancelAnimationFrame };
  let queue = new Map<number, (t: number) => void>();
  let clock = 0;
  let ids = 0;
  const frame = (ms = 16) => {
    clock += ms;
    const due = [...queue.values()];
    queue = new Map();
    for (const cb of due) cb(clock);
  };
  beforeEach(() => {
    queue = new Map();
    clock = 1000;
    g.requestAnimationFrame = (cb: (t: number) => void) => (queue.set(++ids, cb), ids);
    g.cancelAnimationFrame = (id: number) => queue.delete(id);
  });
  afterEach(() => {
    g.requestAnimationFrame = saved.raf;
    g.cancelAnimationFrame = saved.caf;
  });

  test("a target that changes in the middle keeps the size and the speed on screen", () => {
    const seen: BoxSize[] = [];
    const follow = new SizeFollower({ width: 100, height: 20 }, (s) => seen.push(s));
    follow.to({ width: 100, height: 60 });
    for (let i = 0; i < 6; i += 1) frame();
    const [a, b] = seen.slice(-2);
    follow.to({ width: 100, height: 100 });
    frame();
    const step = seen.at(-1)!.height - b!.height;
    expect(step).toBeGreaterThan((b!.height - a!.height) * 0.9);
    expect(step).toBeLessThan((b!.height - a!.height) * 2.5);
  });

  test("ends exactly on its target and then runs no more frames", () => {
    let size: BoxSize = { width: 0, height: 0 };
    let rested = 0;
    const follow = new SizeFollower({ width: 50, height: 20 }, (s) => (size = s), () => (rested += 1));
    follow.to({ width: 212.796875, height: 60.5 });
    for (let i = 0; i < 80; i += 1) frame();
    expect(size).toEqual({ width: 212.796875, height: 60.5 });
    expect([rested, queue.size, follow.moving]).toEqual([1, 0, false]);
    follow.to({ width: 212.796875, height: 60.5 });
    expect(queue.size).toBe(0);
  });

  test("a jump is instant", () => {
    const seen: BoxSize[] = [];
    const follow = new SizeFollower({ width: 50, height: 20 }, (s) => seen.push(s));
    follow.to({ width: 90, height: 20 });
    frame();
    follow.jump({ width: 300, height: 40 });
    expect(seen.at(-1)).toEqual({ width: 300, height: 40 });
    expect(queue.size).toBe(0);
  });
});

describe("a size to come", () => {
  test("is the same whenever it is asked for between two steps", () => {
    const frames: ((now: number) => void)[] = [];
    const g = globalThis as { requestAnimationFrame?: unknown; cancelAnimationFrame?: unknown };
    const saved = [g.requestAnimationFrame, g.cancelAnimationFrame];
    g.requestAnimationFrame = (run: (now: number) => void) => frames.push(run);
    g.cancelAnimationFrame = () => undefined;
    try {
      const follower = new SizeFollower({ width: 0, height: 0 }, () => undefined);
      follower.to({ width: 100, height: 40 });
      const start = performance.now();
      frames.shift()!(start);
      const until = start + 50;
      const first = follower.sizeAt(until);
      while (performance.now() < start + 8);
      expect(follower.sizeAt(until)).toEqual(first);
      // And it is where the steps on the way arrive.
      for (let at = 10; at <= 50; at += 10) frames.shift()!(start + at);
      expect(follower.sizeAt(until).width).toBeCloseTo(first.width, 6);
      expect(first.width).toBeGreaterThan(20);
      follower.stop();
    } finally {
      [g.requestAnimationFrame, g.cancelAnimationFrame] = saved;
    }
  });
});
