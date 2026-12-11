/** Within this many pixels of the bottom the transcript counts as "at the latest message". */
export const PIN_THRESHOLD_PX = 80;

/** How long after a gesture a scroll still counts as the user's (covers touch momentum). */
export const USER_SCROLL_WINDOW_MS = {
  wheel: 400,
  touch: 1000,
  touchEnd: 1500,
  key: 600,
  pointerUp: 400,
} as const;

/**
 * Whether the transcript stays pinned to the latest message after a scroll event (pure;
 * unit-tested). Reaching the bottom always pins. Moving away from the bottom unpins only
 * when the user caused it: rows being measured, images loading, or the virtualizer
 * correcting its offset also fire scroll events, and treating those as "the user scrolled
 * up" is what left threads opening far above the latest message.
 */
export function nextPinnedState(params: {
  pinned: boolean;
  distFromBottom: number;
  userScrolling: boolean;
  /** True when the user explicitly scrolled upward (wheel up / PageUp / ArrowUp). */
  userScrollingUp?: boolean;
}): boolean {
  if (params.userScrollingUp && params.distFromBottom > 4) return false;
  if (params.distFromBottom < PIN_THRESHOLD_PX) return true;
  if (params.userScrolling) return false;
  return params.pinned;
}

/** Keys that scroll the transcript when it has focus. */
export const SCROLL_KEYS: ReadonlySet<string> = new Set([
  "ArrowUp",
  "ArrowDown",
  "PageUp",
  "PageDown",
  "Home",
  "End",
  " ",
]);

/** Keys that scroll the transcript upward. */
export const SCROLL_UP_KEYS: ReadonlySet<string> = new Set([
  "ArrowUp",
  "PageUp",
  "Home",
]);
