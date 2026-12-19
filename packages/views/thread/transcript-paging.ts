import { DEFAULT_THREAD_WINDOW_TURNS } from "@galaxia/core";

/**
 * Page-based transcript (TON-152). Loaded turns render as plain DOM, page by page: a thread
 * opens on its latest page, and scrolling up first renders earlier pages already in memory,
 * then fetches older ones from the server. Nothing rendered is ever unmounted or skipped, so a
 * fast scroll never lands on content that still has to be measured or mounted.
 */

/** Turns per page, both rendered from memory and fetched (the thread's open window). */
export const TRANSCRIPT_PAGE_TURNS = DEFAULT_THREAD_WINDOW_TURNS;

/** Asks the open transcript to render down to a loaded turn and stop following the end. */
export const REVEAL_TURN_EVENT = "galaxia:reveal-turn";

export interface RevealTurnDetail {
  threadId: string;
  turnId: string;
}

/** After a page fetch that brought nothing (an error), scrolling waits this long to ask again. */
export const EARLIER_RETRY_MS = 1_500;

/** While a jump to a turn scrolls there, no page is added above (it would move the target). */
export const FOCUS_SETTLE_MS = 1_200;

/** A jump's smooth scroll keeps that hold while it moves, until this long after its last step. */
export const FOCUS_SCROLL_TAIL_MS = 400;

/**
 * How close to the top (px) the previous page is started. Two viewports ahead means it is
 * usually rendered or fetched before the user gets there; a fast fling that still reaches the
 * top sees the "Loading earlier turns" row above the turns, never empty space.
 */
export function earlierThresholdPx(clientHeight: number): number {
  return Math.max(1200, clientHeight * 2);
}

/** First rendered turn when a thread opens: the first turn of its latest page. */
export function initialWindowStartId(turnIds: readonly string[]): string | null {
  return turnIds[Math.max(0, turnIds.length - TRANSCRIPT_PAGE_TURNS)] ?? null;
}

/**
 * Index of the first rendered turn. The window is kept by turn id, so turns appended at the end
 * and pages prepended from the server never shift what is on screen. A start turn that no
 * longer exists (rewound away) falls back to the latest page.
 */
export function resolveWindowStart(
  turnIds: readonly string[],
  windowStartId: string | null,
): number {
  if (windowStartId === null) return 0;
  const idx = turnIds.indexOf(windowStartId);
  return idx >= 0 ? idx : Math.max(0, turnIds.length - TRANSCRIPT_PAGE_TURNS);
}

/**
 * Window start after rendering one more page above `start`, or down to the turn before
 * `targetIdx` (a jump keeps one turn of context above its target). `id` null renders all.
 */
export function revealedWindowStart(
  turnIds: readonly string[],
  start: number,
  targetIdx?: number,
): { start: number; id: string | null } {
  const next =
    targetIdx === undefined
      ? Math.max(0, start - TRANSCRIPT_PAGE_TURNS)
      : Math.max(0, Math.min(start, targetIdx - 1));
  return { start: next, id: next === 0 ? null : (turnIds[next] ?? null) };
}

export type EarlierAction = "reveal" | "fetch" | null;

/**
 * What to do about earlier turns after a scroll or a commit (pure; unit-tested): render the
 * previous page from memory, fetch it from the server, or nothing.
 */
export function nextEarlierAction(params: {
  scrollTop: number;
  clientHeight: number;
  /** Index of the first rendered turn (> 0: earlier turns are loaded but not rendered yet). */
  windowStart: number;
  hasMoreTurns: boolean;
  canFetch: boolean;
  fetchInFlight: boolean;
  now: number;
  retryAt: number;
}): EarlierAction {
  if (params.scrollTop > earlierThresholdPx(params.clientHeight)) return null;
  if (params.windowStart > 0) return "reveal";
  if (!params.hasMoreTurns || !params.canFetch || params.fetchInFlight) return null;
  return params.now < params.retryAt ? null : "fetch";
}

