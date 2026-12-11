import { describe, expect, test } from "bun:test";
import { PIN_THRESHOLD_PX, nextPinnedState } from "./scroll-pin";

describe("nextPinnedState", () => {
  test("reaching the bottom pins, whoever scrolled", () => {
    expect(nextPinnedState({ pinned: false, distFromBottom: 0, userScrolling: false })).toBe(true);
    expect(
      nextPinnedState({ pinned: false, distFromBottom: PIN_THRESHOLD_PX - 1, userScrolling: true }),
    ).toBe(true);
  });

  test("layout and measurement scrolls never unpin a thread that opened at the bottom", () => {
    expect(nextPinnedState({ pinned: true, distFromBottom: 4200, userScrolling: false })).toBe(true);
  });

  test("a user scroll away from the bottom unpins, and stays unpinned while reading", () => {
    expect(nextPinnedState({ pinned: true, distFromBottom: 500, userScrolling: true })).toBe(false);
    expect(nextPinnedState({ pinned: false, distFromBottom: 500, userScrolling: false })).toBe(false);
  });

  test("scrolling upward unpins immediately even within PIN_THRESHOLD_PX so live updates never yank back", () => {
    expect(
      nextPinnedState({
        pinned: true,
        distFromBottom: 24,
        userScrolling: true,
        userScrollingUp: true,
      }),
    ).toBe(false);
    expect(
      nextPinnedState({
        pinned: false,
        distFromBottom: 0,
        userScrolling: true,
        userScrollingUp: true,
      }),
    ).toBe(true);
  });
});
