import * as React from "react";
import type { LoadEarlierOptions } from "@ton618/core";
import { TRANSCRIPT_PAGE_TURNS } from "./transcript-paging";

/**
 * Earlier turns that draw nothing (TON-357). A captain's history can hold long runs of background
 * turns, each a zero-height row, so a page of them brings nothing to look at. The transcript keeps
 * loading until something shows, each time asking for twice as many turns, and says "loading" the
 * whole way instead of switching between the spinner and the button on every page.
 */

/** Rendered turns at the top of the transcript that draw nothing. */
export function quietRowsOnTop(scroller: HTMLElement): number {
  const rows = scroller.querySelectorAll("[data-transcript-turn]");
  let n = 0;
  while (n < rows.length && rows[n]!.firstElementChild?.hasAttribute("data-quiet")) n += 1;
  return n;
}

/**
 * What to ask for next: one page normally (undefined), or twice the quiet run so far, down to a turn
 * index (the server caps one request at 50 turns).
 */
export function quietHistoryRequest(scroller: HTMLElement | null, oldestIndex: number): LoadEarlierOptions | undefined {
  const page = (scroller ? quietRowsOnTop(scroller) : 0) * 2;
  return page > TRANSCRIPT_PAGE_TURNS ? { untilTurnIndex: Math.max(1, oldestIndex - page) } : undefined;
}

export interface QuietHistory {
  /** Loading goes on by itself: show the loading row, not the button. */
  searching: boolean;
  /** Nothing in the whole transcript shows yet: keep the first-load placeholder up. */
  blank: boolean;
}

const SETTLED: QuietHistory = { searching: false, blank: false };

/**
 * Whether the transcript is still looking for an earlier turn that shows something. Read from the
 * committed rows before paint, so the loading row and the placeholder never blink between pages.
 * `failed` hands the button back: a page that didn't arrive is retried, not spun on.
 */
export function useQuietHistory({ scrollRef, hasEarlier, failed, wantsEarlier, deps }: {
  scrollRef: React.RefObject<HTMLDivElement | null>;
  hasEarlier: boolean;
  failed: boolean;
  wantsEarlier: (el: HTMLElement) => boolean;
  deps: React.DependencyList;
}): QuietHistory {
  const [state, setState] = React.useState(SETTLED);
  React.useLayoutEffect(() => {
    const el = scrollRef.current;
    const quiet = el && hasEarlier && !failed ? quietRowsOnTop(el) : 0;
    const searching = quiet > 0 && wantsEarlier(el!);
    const blank = searching && quiet === el!.querySelectorAll("[data-transcript-turn]").length;
    setState((prev) => (prev.searching === searching && prev.blank === blank ? prev : { searching, blank }));
    // eslint-disable-next-line react-hooks/exhaustive-deps -- re-read when the rendered pages change
  }, [hasEarlier, failed, ...deps]);
  return state;
}
