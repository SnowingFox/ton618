import * as React from "react";
import { useThreadStreamStore, type LoadEarlierOptions } from "@ton618/core";
import { toast } from "@ton618/ui";
import { REVEAL_TURN_EVENT, type RevealTurnDetail } from "./transcript-paging";

export const FOCUS_TURN_EVENT = "ton618:focus-turn";

export interface FocusTurnDetail {
  threadId: string;
  turnId: string;
  turnIndex?: number;
}

/** Ask the open thread page to scroll a turn into view (e.g. a flow's original request). */
export function requestFocusTurn(detail: FocusTurnDetail): void {
  window.dispatchEvent(new CustomEvent<FocusTurnDetail>(FOCUS_TURN_EVENT, { detail }));
}

const HIGHLIGHT_MS = 1600;

/** The threads on screen (the page's and the pane's): each answers its own focus requests. */
const onScreen = new Map<string, number>();
/** A focus request for a thread that is not open yet; the next view of it picks it up. */
let pendingFocus: FocusTurnDetail | null = null;
const MAX_PAGES = 30;

function findTurnEl(turnId: string): HTMLElement | null {
  const sel = `[data-turn-id="${typeof CSS !== "undefined" && CSS.escape ? CSS.escape(turnId) : turnId}"]`;
  return document.querySelector<HTMLElement>(sel);
}

const nextFrame = () => new Promise((r) => requestAnimationFrame(() => r(null)));

/**
 * Scroll to a turn when asked (`ton618:focus-turn`): loads the history pages down to the one
 * holding the turn (in as few requests as the server allows when its index is known), renders
 * the transcript down to it, scrolls it to the middle and rings it briefly. A turn that no
 * longer exists (rewound away) leaves the view where it is and says so.
 */
export function useFocusTurn(
  threadId: string | undefined,
  loadEarlier: (options?: LoadEarlierOptions) => Promise<boolean>,
  /** The address's `#turn-…` is about this thread: off in the right pane. */
  followHash = true,
): void {
  const loadRef = React.useRef(loadEarlier);
  loadRef.current = loadEarlier;

  const run = React.useCallback(async (detail: FocusTurnDetail) => {
    // Tells the transcript to render down to the turn, stop following the end and hold its
    // pages still while the jump scrolls there.
    const reveal = () =>
      window.dispatchEvent(
        new CustomEvent<RevealTurnDetail>(REVEAL_TURN_EVENT, {
          detail: { threadId: detail.threadId, turnId: detail.turnId },
        }),
      );
    let revealed = false;
    for (let page = 0; page <= MAX_PAGES; page++) {
      // Wait a frame so freshly loaded or revealed turns are in the DOM.
      await nextFrame();
      const el = findTurnEl(detail.turnId);
      if (el) {
        reveal();
        el.scrollIntoView({ block: "center", behavior: "smooth" });
        el.setAttribute("data-focus-ring", "true");
        window.setTimeout(() => el.removeAttribute("data-focus-ring"), HIGHLIGHT_MS);
        return;
      }
      const stream = useThreadStreamStore.getState().threads[detail.threadId];
      const known = stream?.turnsById[detail.turnId];
      if (known) {
        // Loaded but not rendered yet (above the transcript's rendered pages): render down to it.
        if (!revealed) {
          revealed = true;
          reveal();
        }
        continue;
      }
      const oldest = stream?.oldestTurnIndex ?? stream?.turnsById[stream?.turnOrder[0] ?? ""]?.turnIndex;
      if (!stream?.hasMoreTurns || (detail.turnIndex !== undefined && oldest !== undefined && oldest !== null && detail.turnIndex >= oldest)) {
        break;
      }
      const loaded = await loadRef.current(
        detail.turnIndex !== undefined ? { untilTurnIndex: detail.turnIndex } : undefined,
      );
      if (!loaded) {
        await new Promise((r) => window.setTimeout(r, 120));
      }
    }
    toast("The original message is no longer in this thread");
  }, []);

  React.useEffect(() => {
    const onFocus = (e: Event) => {
      const detail = (e as CustomEvent<FocusTurnDetail>).detail;
      if (!detail?.turnId) return;
      if (detail.threadId !== threadId) {
        // Opening it first: run once a view of that thread is mounted.
        if (!onScreen.has(detail.threadId)) pendingFocus = detail;
        return;
      }
      void run(detail);
    };
    window.addEventListener(FOCUS_TURN_EVENT, onFocus);
    return () => window.removeEventListener(FOCUS_TURN_EVENT, onFocus);
  }, [threadId, run]);

  React.useEffect(() => {
    if (!threadId) return;
    onScreen.set(threadId, (onScreen.get(threadId) ?? 0) + 1);
    return () => {
      const left = (onScreen.get(threadId) ?? 1) - 1;
      if (left > 0) onScreen.set(threadId, left);
      else onScreen.delete(threadId);
    };
  }, [threadId]);

  React.useEffect(() => {
    const detail = pendingFocus;
    if (!detail || detail.threadId !== threadId) return;
    pendingFocus = null;
    // Give the transcript a moment to hydrate after navigation.
    const id = window.setTimeout(() => void run(detail), 400);
    return () => window.clearTimeout(id);
  }, [threadId, run]);

  React.useEffect(() => {
    if (!threadId || !followHash) return;
    const fromHash = (): FocusTurnDetail | null => {
      const hash = window.location.hash;
      if (!hash.startsWith("#turn-")) return null;
      let turnId = hash.slice("#turn-".length);
      try {
        turnId = decodeURIComponent(turnId);
      } catch {
        return null;
      }
      return turnId ? { threadId, turnId } : null;
    };
    let timer: number | undefined;
    const focusHash = () => {
      const detail = fromHash();
      if (!detail) return;
      if (timer !== undefined) window.clearTimeout(timer);
      timer = window.setTimeout(() => void run(detail), 400);
    };
    focusHash();
    window.addEventListener("hashchange", focusHash);
    return () => {
      if (timer !== undefined) window.clearTimeout(timer);
      window.removeEventListener("hashchange", focusHash);
    };
  }, [threadId, run, followHash]);
}
