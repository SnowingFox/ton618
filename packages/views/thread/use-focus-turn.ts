import * as React from "react";
import { useThreadStreamStore } from "@ton618/core";
import { toast } from "@ton618/ui";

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

/** A focus request for a thread that is not open yet; the next page for it picks it up. */
let pendingFocus: FocusTurnDetail | null = null;
const MAX_PAGES = 30;

function findTurnEl(turnId: string): HTMLElement | null {
  const sel = `[data-turn-id="${typeof CSS !== "undefined" && CSS.escape ? CSS.escape(turnId) : turnId}"]`;
  return document.querySelector<HTMLElement>(sel);
}

/**
 * Scroll to a turn when asked (`ton618:focus-turn`): pages older history in until the turn is
 * loaded, scrolls it to the middle of the transcript and rings it briefly. A turn that no
 * longer exists (rewound away) leaves the view where it is and says so.
 */
export function useFocusTurn(threadId: string | undefined, loadEarlier: () => Promise<boolean>): void {
  const loadRef = React.useRef(loadEarlier);
  loadRef.current = loadEarlier;

  const run = React.useCallback(async (detail: FocusTurnDetail) => {
    for (let page = 0; page <= MAX_PAGES; page++) {
      // Wait a frame so freshly loaded turns are in the DOM.
      await new Promise((r) => requestAnimationFrame(() => r(null)));
      const el = findTurnEl(detail.turnId);
      if (el) {
        el.scrollIntoView({ block: "center", behavior: "smooth" });
        el.setAttribute("data-focus-ring", "true");
        window.setTimeout(() => el.removeAttribute("data-focus-ring"), HIGHLIGHT_MS);
        return;
      }
      const stream = useThreadStreamStore.getState().threads[detail.threadId];
      const known = stream?.turnsById[detail.turnId];
      if (known) {
        // Loaded but not rendered yet (virtualised/hidden): try again next frame.
        continue;
      }
      const oldest = stream?.oldestTurnIndex ?? stream?.turnsById[stream?.turnOrder[0] ?? ""]?.turnIndex;
      if (!stream?.hasMoreTurns || (detail.turnIndex !== undefined && oldest !== undefined && oldest !== null && detail.turnIndex >= oldest)) {
        break;
      }
      const loaded = await loadRef.current();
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
        // Navigating there first: run once that thread's page is mounted.
        pendingFocus = detail;
        return;
      }
      void run(detail);
    };
    window.addEventListener(FOCUS_TURN_EVENT, onFocus);
    return () => window.removeEventListener(FOCUS_TURN_EVENT, onFocus);
  }, [threadId, run]);

  React.useEffect(() => {
    const detail = pendingFocus;
    if (!detail || detail.threadId !== threadId) return;
    pendingFocus = null;
    // Give the transcript a moment to hydrate after navigation.
    const id = window.setTimeout(() => void run(detail), 400);
    return () => window.clearTimeout(id);
  }, [threadId, run]);
}
