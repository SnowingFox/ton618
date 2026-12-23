import * as React from "react";
import { useThreadStreamStore, type LoadEarlierOptions } from "@ton618/core";
import { toast } from "@ton618/ui";
import { REVEAL_TURN_EVENT, type RevealTurnDetail } from "./transcript-paging";

export const FOCUS_TURN_EVENT = "ton618:focus-turn";

export interface FocusTurnDetail {
  threadId: string;
  /** The turn, or one message of it: `<turn>/<steer id>` or `<turn>/answer`. */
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

/** The message a ref names inside its turn; the turn itself when it is not drawn. */
function findMessageEl(turn: HTMLElement, part: string): HTMLElement {
  if (!part) return turn;
  const parts = turn.querySelectorAll<HTMLElement>("[data-message-part]");
  const hits = [...parts].filter((el) => (el.dataset.messagePart ?? "").split(" ").includes(part));
  return hits.at(-1) ?? turn;
}

const nextFrame = () => new Promise((r) => requestAnimationFrame(() => r(null)));
/** The transcript's moment to draw what was just loaded. */
const SETTLE_MS = 400;
const settle = () => new Promise((r) => window.setTimeout(r, SETTLE_MS));

/**
 * Scroll to a turn when asked (`ton618:focus-turn`): loads the history pages down to the one
 * holding the turn (in as few requests as the server allows when its index is known), renders
 * the transcript down to it, scrolls it to the middle and rings it briefly. A turn that no
 * longer exists (rewound away) leaves the view where it is and says so.
 */
export function useFocusTurn(
  threadId: string | undefined,
  loadEarlier: (options?: LoadEarlierOptions) => Promise<boolean>,
  { loaded, followHash = true }: {
    /** The server's current answer for the thread is here. Until then no turn counts as missing. */
    loaded: boolean;
    /** The address's `#turn-…` is about this thread: off in the right pane. */
    followHash?: boolean;
  },
): void {
  const loadRef = React.useRef(loadEarlier);
  loadRef.current = loadEarlier;
  const loadedRef = React.useRef(false);
  const onLoaded = React.useRef<(() => void)[]>([]);
  // An effect, so the answer is in the stream store (the caller's stream hook runs before this one).
  React.useEffect(() => {
    loadedRef.current = loaded;
    if (loaded) for (const go of onLoaded.current.splice(0)) go();
  }, [loaded, threadId]);
  // Counts the threads this view has shown: a jump belongs to one and ends with it.
  const visit = React.useRef(0);
  React.useEffect(() => () => {
    visit.current += 1;
    onLoaded.current = [];
  }, [threadId]);

  const run = React.useCallback(async (request: FocusTurnDetail) => {
    const [turnId = "", part = ""] = request.turnId.split("/");
    const detail = { ...request, turnId };
    // Tells the transcript to render down to the turn, stop following the end and hold its
    // pages still while the jump scrolls there.
    const reveal = () =>
      window.dispatchEvent(
        new CustomEvent<RevealTurnDetail>(REVEAL_TURN_EVENT, {
          detail: { threadId: detail.threadId, turnId: detail.turnId },
        }),
      );
    let revealed = false;
    const mine = visit.current;
    for (let page = 0; page <= MAX_PAGES; page++) {
      // Wait a frame so freshly loaded or revealed turns are in the DOM.
      await nextFrame();
      if (visit.current !== mine) return;
      const turnEl = findTurnEl(detail.turnId);
      if (turnEl) {
        reveal();
        const el = findMessageEl(turnEl, part);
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
      // A copy from the browser's cache can't load older turns; the server's answer replaces it (TON-396).
      if (!stream?.hasMoreTurns || stream.hydratedFromSnapshot || (detail.turnIndex !== undefined && oldest !== undefined && oldest !== null && detail.turnIndex >= oldest)) {
        if (loadedRef.current) break;
        await new Promise<void>((go) => onLoaded.current.push(go));
        await settle();
        continue;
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
    const id = window.setTimeout(() => void run(detail), SETTLE_MS);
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
      timer = window.setTimeout(() => void run(detail), SETTLE_MS);
    };
    focusHash();
    window.addEventListener("hashchange", focusHash);
    return () => {
      if (timer !== undefined) window.clearTimeout(timer);
      window.removeEventListener("hashchange", focusHash);
    };
  }, [threadId, run, followHash]);
}
