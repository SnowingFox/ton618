import { describe, expect, test } from "bun:test";
import {
  TRANSCRIPT_PAGE_TURNS,
  earlierThresholdPx,
  initialWindowStartId,
  nextEarlierAction,
  resolveWindowStart,
  revealedWindowStart,
} from "./transcript-paging";

/*
 * TON-152: "滚动快有些内容加载不出来…按页来分吧". The transcript used to virtualize whole turns, so
 * a fast scroll landed on turns that were not measured or mounted yet and showed blank space.
 * Now loaded turns render as plain DOM, a page at a time: these pin how pages are chosen.
 */

const ids = (n: number) => Array.from({ length: n }, (_, i) => `turn-${i + 1}`);

describe("the rendered window", () => {
  test("a thread opens on its latest page", () => {
    const turns = ids(40);
    const startId = initialWindowStartId(turns);
    expect(startId).toBe(`turn-${40 - TRANSCRIPT_PAGE_TURNS + 1}`);
    expect(resolveWindowStart(turns, startId)).toBe(40 - TRANSCRIPT_PAGE_TURNS);
  });

  test("a short thread renders every turn", () => {
    expect(initialWindowStartId(ids(3))).toBe("turn-1");
    expect(resolveWindowStart(ids(3), "turn-1")).toBe(0);
    expect(initialWindowStartId([])).toBeNull();
    expect(resolveWindowStart([], null)).toBe(0);
  });

  test("the window is kept by turn id: new turns and fetched pages never shift it", () => {
    const turns = ids(12);
    const startId = initialWindowStartId(turns)!;
    const start = resolveWindowStart(turns, startId);
    // A new turn at the end
    expect(resolveWindowStart([...turns, "turn-13"], startId)).toBe(start);
    // A fetched page lands above: the same turn stays first on screen
    const older = ["turn-a", "turn-b", "turn-c", "turn-d", "turn-e", "turn-f"];
    expect(resolveWindowStart([...older, ...turns], startId)).toBe(start + older.length);
  });

  test("a first turn that was rewound away falls back to the latest page", () => {
    expect(resolveWindowStart(ids(20), "gone")).toBe(20 - TRANSCRIPT_PAGE_TURNS);
    expect(resolveWindowStart(ids(2), "gone")).toBe(0);
  });

  test("revealing adds one page above, down to the first turn", () => {
    const turns = ids(20);
    expect(revealedWindowStart(turns, 14)).toEqual({ start: 8, id: "turn-9" });
    expect(revealedWindowStart(turns, 3)).toEqual({ start: 0, id: null });
  });

  test("a jump renders every page down to its turn, with one turn of context above", () => {
    const turns = ids(60);
    expect(revealedWindowStart(turns, 54, 10)).toEqual({ start: 9, id: "turn-10" });
    expect(revealedWindowStart(turns, 54, 0)).toEqual({ start: 0, id: null });
    // Already rendered: nothing moves
    expect(revealedWindowStart(turns, 54, 57).start).toBe(54);
  });
});

describe("loading earlier turns", () => {
  const base = {
    clientHeight: 800,
    windowStart: 0,
    hasMoreTurns: true,
    canFetch: true,
    fetchInFlight: false,
    now: 10_000,
    retryAt: 0,
  };

  test("starts two viewports before the top, so the page is there when the user is", () => {
    expect(earlierThresholdPx(800)).toBe(1600);
    expect(earlierThresholdPx(300)).toBe(1200);
    expect(nextEarlierAction({ ...base, scrollTop: 1600 })).toBe("fetch");
    expect(nextEarlierAction({ ...base, scrollTop: 1601 })).toBeNull();
  });

  test("renders a page already in memory before fetching one", () => {
    expect(nextEarlierAction({ ...base, scrollTop: 0, windowStart: 6 })).toBe("reveal");
    expect(nextEarlierAction({ ...base, scrollTop: 0, windowStart: 6, hasMoreTurns: false })).toBe(
      "reveal",
    );
  });

  test("one fetch at a time; nothing left on the server means nothing to do", () => {
    expect(nextEarlierAction({ ...base, scrollTop: 0, fetchInFlight: true })).toBeNull();
    expect(nextEarlierAction({ ...base, scrollTop: 0, hasMoreTurns: false })).toBeNull();
    expect(nextEarlierAction({ ...base, scrollTop: 0, canFetch: false })).toBeNull();
  });

  test("after a failed fetch, scrolling asks again once the retry wait is over", () => {
    expect(nextEarlierAction({ ...base, scrollTop: 0, retryAt: 11_000 })).toBeNull();
    expect(nextEarlierAction({ ...base, scrollTop: 0, retryAt: 10_000 })).toBe("fetch");
  });
});
