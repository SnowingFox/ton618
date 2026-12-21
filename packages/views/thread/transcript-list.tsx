import * as React from "react";
import { ArrowDown } from "lucide-react";
import type {
  ChatBlock,
  Thread,
  ThreadStreamState,
  TurnRecord,
} from "@ton618/core";
import { Pressable, cn, DotGridLoader } from "@ton618/ui";
import {
  SCROLL_KEYS,
  SCROLL_UP_KEYS,
  USER_SCROLL_WINDOW_MS,
  nextPinnedState,
} from "./scroll-pin";
import {
  collectThreadTasks,
  selectWaitingHint,
  type ThreadTaskEntry,
} from "./transcript-model";
import {
  EARLIER_RETRY_MS,
  FOCUS_SCROLL_TAIL_MS,
  FOCUS_SETTLE_MS,
  REVEAL_TURN_EVENT,
  earlierThresholdPx,
  initialWindowStartId,
  nextEarlierAction,
  resolveWindowStart,
  revealedWindowStart,
  type RevealTurnDetail,
} from "./transcript-paging";
import { TranscriptSkeleton } from "./transcript-skeleton";
import { TurnView, type TurnViewProps } from "./turn-view";
import { SetupEnvironmentLine } from "./setup-environment-block";
import { WaitingLine } from "./waiting-line";
import {
  resolveSetupAnchor,
  setupEnvironmentView,
  type SetupEnvironmentView,
} from "./setup-environment-model";

const EMPTY_BLOCKS: readonly ChatBlock[] = [];

function sameBlocks(a: readonly ChatBlock[] | undefined, b: readonly ChatBlock[]): boolean {
  if (!a || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) if (a[i] !== b[i]) return false;
  return true;
}

function findTurnRow(scroller: HTMLElement, turnId: string): HTMLElement | null {
  const id = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(turnId) : turnId;
  return scroller.querySelector<HTMLElement>(`[data-transcript-turn="${id}"]`);
}

/**
 * One turn of the transcript as plain DOM: once rendered it stays mounted and painted.
 *
 * No `content-visibility` here: Chrome paints a skipped turn one frame after a scroll lands on
 * it, so a scrollbar drag, Home or End showed empty frames (measured, TON-152). Long outputs
 * and diffs inside a turn keep their own chunked containment (TON-147).
 *
 * `contain: layout` keeps a growing (streaming) turn from invalidating every other loaded turn:
 * with 190 turns loaded, pre-paint per streamed delta went from 90 ms to 6 ms per 1,500 deltas.
 * It clips nothing (unlike paint containment) and does not establish a scroll container, so
 * `position: sticky` bubble action rails still stick against `transcript-scroll` (verified in Chrome, TON-315).
 */
const TURN_ROW_STYLE: React.CSSProperties = { contain: "layout" };

const TranscriptTurnRow = React.memo(function TranscriptTurnRow(
  props: TurnViewProps,
): React.JSX.Element {
  // A cloud turn keeps its own Setup environment block (TON-209): earlier turns show what their
  // sandbox did after a reload, even though the thread's status is only the newest one.
  const ownSetup = props.turn.setupStatus;
  const persistedView = React.useMemo(
    () => (ownSetup && !props.setupView ? setupEnvironmentView(ownSetup, { isCloud: true }) : null),
    [ownSetup, props.setupView],
  );
  return (
    <div data-slot="transcript-turn" data-transcript-turn={props.turn.id} style={TURN_ROW_STYLE}>
      <TurnView {...props} setupView={props.setupView ?? persistedView} />
    </div>
  );
});

interface PrependAnchorProps {
  /** First rendered turn: when it changes, turns were added (or removed) above. */
  firstTurnId: string | undefined;
  scrollRef: React.RefObject<HTMLDivElement | null>;
  /** Called after the scroll position was corrected (so the scroll it causes is ignored). */
  onCorrected: () => void;
  children: React.ReactNode;
}

interface PrependAnchorSnapshot {
  turnId: string;
  top: number;
}

/**
 * Keeps the reading position when a page is added above. Right before React changes the DOM it
 * notes the first turn on screen and where it sits; right after (before paint) it scrolls so
 * that turn sits there again. Taken at commit time, not when the page was asked for, so a scroll
 * made while a page loads is never undone. The browser's own scroll anchoring usually already
 * did the same; this covers what it skips (a scroller sitting at offset 0).
 */
class PrependScrollAnchor extends React.Component<PrependAnchorProps> {
  override getSnapshotBeforeUpdate(prevProps: PrependAnchorProps): PrependAnchorSnapshot | null {
    if (!prevProps.firstTurnId || prevProps.firstTurnId === this.props.firstTurnId) return null;
    const el = this.props.scrollRef.current;
    if (!el) return null;
    const elTop = el.getBoundingClientRect().top;
    const rows = el.querySelectorAll<HTMLElement>("[data-transcript-turn]");
    for (let i = 0; i < rows.length; i += 1) {
      const rect = rows[i]!.getBoundingClientRect();
      if (rect.bottom > elTop + 1) {
        return { turnId: rows[i]!.dataset.transcriptTurn!, top: rect.top - elTop };
      }
    }
    return null;
  }

  override componentDidUpdate(
    _prevProps: PrependAnchorProps,
    _prevState: unknown,
    snapshot: PrependAnchorSnapshot | null,
  ): void {
    const el = this.props.scrollRef.current;
    if (!snapshot || !el) return;
    const node = findTurnRow(el, snapshot.turnId);
    if (!node) return;
    const delta = node.getBoundingClientRect().top - el.getBoundingClientRect().top - snapshot.top;
    if (Math.abs(delta) > 0.5) {
      el.scrollTop += delta;
      this.props.onCorrected();
    }
  }

  override render(): React.ReactNode {
    return this.props.children;
  }
}

export interface TranscriptListProps {
  threadId: string;
  targetId?: string;
  isCloud?: boolean;
  cwd?: string;
  stream: ThreadStreamState | undefined;
  /**
   * The turn the page treats as running (defaults to the stream's). The page
   * passes null for a turn the server has already left idle.
   */
  activeTurnId?: string | null;
  onOpenDiff?: (filePath?: string) => void;
  onOpenFile?: (path: string, opts?: { isDir?: boolean }) => void;
  /** Called whenever scroll-pin state changes so parent can dock Jump-to-latest cleanly. */
  onPinnedChange?: (pinned: boolean) => void;
  /** Exposes `scrollToBottom` imperatively to the parent bottom dock. */
  scrollToBottomRef?: React.MutableRefObject<
    ((behavior?: ScrollBehavior) => void) | null
  >;
  /** Background tasks of the thread (the page settles stale turns); computed here if absent. */
  tasks?: readonly ThreadTaskEntry[];
  /** Whether older turns exist on the server before the loaded ones. */
  hasMoreTurns?: boolean;
  /** Whether an earlier-turns page fetch is currently in flight. */
  loadingEarlier?: boolean;
  /** Total turns in the thread (used to show remaining count in the top header). */
  totalTurns?: number;
  /**
   * Fetches and prepends the next page of earlier turns. Resolving to `false` means no page
   * came back (an error, or not possible yet); scrolling asks again after a short wait.
   */
  onLoadEarlier?: () => void | Promise<unknown>;
  /** The repository is still being cloned / prepared: the active turn waits for it. */
  waitingForRepo?: string;
  /**
   * The thread's environment setup (TON-88). It is shown as part of the turn it belongs to,
   * below that turn's message, or as the thread's only line while a new thread gets ready.
   * It never sits above the conversation.
   */
  setupView?: SetupEnvironmentView | null;
  /**
   * The thread, for its last line while it sleeps until a wake-up ("Waiting until 9:00 · Stop",
   * TON-168). Absent = no waiting line.
   */
  waitingThread?: Pick<Thread, "id" | "waiting" | "status">;
  /** Thread for the setup line's inline fix. */
  setupThread?: Pick<Thread, "id" | "projectId" | "title">;
  /**
   * A quiet last line about the thread's cloud sandbox once it is idle ("Sandbox paused ·
   * resumes on next message", TON-204). Shown only while no turn runs.
   */
  cloudIdleLine?: React.ReactNode;
  className?: string;
}

export function TranscriptList({
  threadId,
  targetId,
  isCloud = false,
  cwd,
  stream,
  activeTurnId: activeTurnIdProp,
  onOpenDiff,
  onOpenFile,
  onPinnedChange,
  scrollToBottomRef,
  tasks: tasksProp,
  hasMoreTurns = false,
  loadingEarlier = false,
  totalTurns,
  onLoadEarlier,
  waitingForRepo,
  waitingThread,
  setupView,
  setupThread,
  cloudIdleLine,
  className,
}: TranscriptListProps): React.JSX.Element {
  const scrollRef = React.useRef<HTMLDivElement>(null);
  const contentRef = React.useRef<HTMLDivElement>(null);
  const activeTurnId =
    activeTurnIdProp === undefined ? (stream?.activeTurnId ?? null) : activeTurnIdProp;
  const [pinnedToBottom, setPinnedToBottom] = React.useState(true);

  const turns = React.useMemo<TurnRecord[]>(() => {
    if (!stream) return [];
    const list: TurnRecord[] = [];
    for (const id of stream.turnOrder) {
      const turn = stream.turnsById[id];
      if (turn) list.push(turn);
    }
    return list;
  }, [stream]);
  const turnIds = React.useMemo(() => turns.map((t) => t.id), [turns]);

  // Per-turn block arrays keep their identity while their blocks are unchanged,
  // so memoized rows for settled turns skip re-rendering on each event.
  const blocksCacheRef = React.useRef<Map<string, ChatBlock[]>>(new Map());
  const blocksByTurn = React.useMemo(() => {
    const map = new Map<string, ChatBlock[]>();
    if (!stream) return map;
    for (const blockId of stream.blockOrder) {
      const blk = stream.blocksById[blockId];
      if (!blk) continue;
      const arr = map.get(blk.turnId);
      if (arr) {
        arr.push(blk);
      } else {
        map.set(blk.turnId, [blk]);
      }
    }
    const prev = blocksCacheRef.current;
    for (const [turnId, arr] of map) {
      const cached = prev.get(turnId);
      if (cached && sameBlocks(cached, arr)) map.set(turnId, cached);
    }
    blocksCacheRef.current = map;
    return map;
  }, [stream]);

  // Running subagents stay in their own turn; the newest turn only carries a
  // "Waiting for N subagents" hint while the agent idles on them
  const tasks = React.useMemo(
    () => tasksProp ?? collectThreadTasks(stream),
    [tasksProp, stream],
  );
  const hint = React.useMemo(() => selectWaitingHint(turnIds, tasks), [turnIds, tasks]);
  const hintSubagents = hint?.subagents ?? 0;
  const hintShells = hint?.shells ?? 0;
  const hintTurnId = hint?.turnId;
  // Stable identity so the memoized TurnView only re-renders when the counts change
  const waitingHint = React.useMemo(
    () =>
      hintTurnId ? { turnId: hintTurnId, subagents: hintSubagents, shells: hintShells } : null,
    [hintTurnId, hintSubagents, hintShells],
  );

  // ---- Pages -------------------------------------------------------------------------------
  // The first rendered turn, by id: a thread opens on its latest page, and each earlier page is
  // added above when the user scrolls near the top. Rendered turns are never removed, so what
  // the user has seen stays in the DOM (TON-152). The component is keyed by thread.
  const [windowStartId, setWindowStartId] = React.useState<string | null>(() =>
    initialWindowStartId(turnIds),
  );
  // Rendered from `windowStart` down. Turns fetched or loaded above it wait there (the "Load
  // earlier turns" row) until a page is revealed: nothing appears above without anchoring.
  const windowStart = resolveWindowStart(turnIds, windowStartId);
  const visibleTurns = windowStart > 0 ? turns.slice(windowStart) : turns;
  const windowStartRef = React.useRef(windowStart);
  windowStartRef.current = windowStart;
  const turnIdsRef = React.useRef(turnIds);
  turnIdsRef.current = turnIds;

  // Shown until the first layout settles at the bottom (one or two frames).
  const [landed, setLanded] = React.useState(() => turns.length === 0);
  const landedRef = React.useRef(landed);
  landedRef.current = landed;

  const updatePinned = React.useCallback((next: boolean) => {
    setPinnedToBottom((prev) => (prev === next ? prev : next));
  }, []);

  // Notify the parent after commit — never from inside a setState updater, and
  // suppress transient unpinned flips while initial landing is still settling.
  React.useEffect(() => {
    if (!landed && !pinnedToBottom) return;
    onPinnedChange?.(pinnedToBottom);
  }, [landed, pinnedToBottom, onPinnedChange]);

  const pinnedRef = React.useRef(true);
  pinnedRef.current = pinnedToBottom;
  const restoringRef = React.useRef(false);
  const widthRestoreRafRef = React.useRef(0);
  const lastPinnedHeightRef = React.useRef(0);
  const lastScrollTopRef = React.useRef(0);

  const scrollToBottom = React.useCallback(
    (behavior: ScrollBehavior = "smooth") => {
      const el = scrollRef.current;
      if (!el) return;
      el.scrollTo({ top: el.scrollHeight, behavior });
      updatePinned(true);
    },
    [updatePinned],
  );

  React.useEffect(() => {
    if (scrollToBottomRef) {
      scrollToBottomRef.current = scrollToBottom;
      return () => {
        scrollToBottomRef.current = null;
      };
    }
    return undefined;
  }, [scrollToBottom, scrollToBottomRef]);

  const firstVisibleId = visibleTurns[0]?.id;
  const onAnchorCorrected = React.useCallback(() => {
    const el = scrollRef.current;
    if (el) lastScrollTopRef.current = el.scrollTop;
    restoringRef.current = true;
    window.requestAnimationFrame(() => {
      restoringRef.current = false;
    });
  }, []);

  // Keep the window on the same first turn by id; a start that went away (rewound) moves to
  // the latest page, and a thread that started empty starts at its first turn.
  const normalizedStartId = turns.length > 0 ? (turnIds[windowStart] ?? null) : null;
  React.useLayoutEffect(() => {
    if (normalizedStartId !== windowStartId) setWindowStartId(normalizedStartId);
  }, [normalizedStartId, windowStartId]);

  // ---- Earlier pages ------------------------------------------------------------------------
  const loadingEarlierRef = React.useRef(loadingEarlier);
  loadingEarlierRef.current = loadingEarlier;
  const hasMoreTurnsRef = React.useRef(hasMoreTurns);
  hasMoreTurnsRef.current = hasMoreTurns;
  const onLoadEarlierRef = React.useRef(onLoadEarlier);
  onLoadEarlierRef.current = onLoadEarlier;
  const earlierRetryAtRef = React.useRef(0);
  const fetchInFlightRef = React.useRef(false);
  /** A jump to a turn is scrolling there: adding pages above would move its target. */
  const focusUntilRef = React.useRef(0);

  /** Set by the "Load earlier turns" button: render the fetched page wherever the user is. */
  const revealOnArrivalRef = React.useRef(false);

  const revealEarlierPage = React.useCallback((targetIdx?: number) => {
    const ids = turnIdsRef.current;
    const start = windowStartRef.current;
    if (start <= 0) return;
    const next = revealedWindowStart(ids, start, targetIdx);
    if (next.start >= start) return;
    setWindowStartId(next.id ?? ids[0] ?? null);
  }, []);

  // After a failed fetch the button stays at the top and one retry is scheduled (the user may
  // not scroll again while sitting at the top); it only fetches if they are still there.
  const retryTimerRef = React.useRef(0);
  const maybeLoadEarlierRef = React.useRef<() => void>(() => undefined);
  React.useEffect(() => () => window.clearTimeout(retryTimerRef.current), []);
  const fetchEarlierPage = React.useCallback(() => {
    const load = onLoadEarlierRef.current;
    if (!load || fetchInFlightRef.current) return;
    fetchInFlightRef.current = true;
    const failed = () => {
      earlierRetryAtRef.current = Date.now() + EARLIER_RETRY_MS;
      window.clearTimeout(retryTimerRef.current);
      retryTimerRef.current = window.setTimeout(() => maybeLoadEarlierRef.current(), EARLIER_RETRY_MS);
    };
    void Promise.resolve(load())
      .then((loaded) => {
        if (loaded === false) failed();
      }, failed)
      .finally(() => {
        fetchInFlightRef.current = false;
      });
  }, []);

  /**
   * Whether the user is within reach of the earlier turns: near the top while reading, or on a
   * transcript too short to scroll (there would be no scroll to ask for them). Never while a
   * jump to a turn scrolls there.
   */
  const wantsEarlier = React.useCallback((el: HTMLElement): boolean => {
    if (!landedRef.current || Date.now() < focusUntilRef.current) return false;
    if (pinnedRef.current && el.scrollHeight > el.clientHeight + 1) return false;
    return el.scrollTop <= earlierThresholdPx(el.clientHeight);
  }, []);

  /** Render or fetch the previous page once the user is within reach of the top. */
  const maybeLoadEarlier = React.useCallback(() => {
    const el = scrollRef.current;
    if (!el || !wantsEarlier(el)) return;
    const action = nextEarlierAction({
      scrollTop: el.scrollTop,
      clientHeight: el.clientHeight,
      windowStart: windowStartRef.current,
      hasMoreTurns: hasMoreTurnsRef.current,
      canFetch: Boolean(onLoadEarlierRef.current),
      fetchInFlight: fetchInFlightRef.current || loadingEarlierRef.current,
      now: Date.now(),
      retryAt: earlierRetryAtRef.current,
    });
    if (action === "reveal") revealEarlierPage();
    else if (action === "fetch") fetchEarlierPage();
  }, [wantsEarlier, revealEarlierPage, fetchEarlierPage]);
  maybeLoadEarlierRef.current = maybeLoadEarlier;

  // A fetched page lands above the rendered turns. When the user is still within reach of the
  // top (or asked for it with the button) it is rendered before the frame paints, so the
  // loader row is followed by the page itself, never by a flash of the button. Once per page:
  // further pages chain through the effect below, one per frame.
  const firstLoadedId = turnIds[0];
  const prevFirstLoadedIdRef = React.useRef(firstLoadedId);
  React.useLayoutEffect(() => {
    if (prevFirstLoadedIdRef.current === firstLoadedId) return;
    prevFirstLoadedIdRef.current = firstLoadedId;
    const el = scrollRef.current;
    const asked = revealOnArrivalRef.current;
    revealOnArrivalRef.current = false;
    if (!el || windowStartRef.current <= 0) return;
    if (asked || wantsEarlier(el)) revealEarlierPage();
  }, [firstLoadedId, wantsEarlier, revealEarlierPage]);

  // A page that came in or rendered without pushing the user out of reach of the top chains the
  // next one: a fling or a drag to the top keeps loading until there is room above.
  React.useEffect(() => {
    if (loadingEarlier || !landed) return;
    const raf = window.requestAnimationFrame(() => maybeLoadEarlier());
    return () => window.cancelAnimationFrame(raf);
  }, [landed, firstVisibleId, turns.length, loadingEarlier, hasMoreTurns, maybeLoadEarlier]);

  // A jump to an older turn (link, flow request): render every page down to it.
  React.useEffect(() => {
    const onReveal = (e: Event) => {
      const detail = (e as CustomEvent<RevealTurnDetail>).detail;
      if (!detail || detail.threadId !== threadId) return;
      const idx = turnIdsRef.current.indexOf(detail.turnId);
      if (idx < 0) return;
      focusUntilRef.current = Date.now() + FOCUS_SETTLE_MS;
      pinnedRef.current = false;
      updatePinned(false);
      if (idx < windowStartRef.current) revealEarlierPage(idx);
    };
    window.addEventListener(REVEAL_TURN_EVENT, onReveal);
    return () => window.removeEventListener(REVEAL_TURN_EVENT, onReveal);
  }, [threadId, revealEarlierPage, updatePinned]);

  // Scroll anchor: keeps what the user was looking at (or just clicked) in
  // place when the column width changes, e.g. when the side view opens.
  const anchorRef = React.useRef<{ node: Element; offset: number } | null>(null);

  const captureAnchor = React.useCallback((node: Element | null) => {
    const el = scrollRef.current;
    if (!el || !node || !el.contains(node)) return;
    anchorRef.current = {
      node,
      offset: node.getBoundingClientRect().top - el.getBoundingClientRect().top,
    };
  }, []);

  const captureCenterAnchor = React.useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    captureAnchor(
      document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2),
    );
  }, [captureAnchor]);

  const anchorRafRef = React.useRef(0);
  const scheduleCenterAnchor = React.useCallback(() => {
    if (anchorRafRef.current) return;
    anchorRafRef.current = window.requestAnimationFrame(() => {
      anchorRafRef.current = 0;
      if (!pinnedRef.current) captureCenterAnchor();
    });
  }, [captureCenterAnchor]);
  React.useEffect(
    () => () => {
      window.cancelAnimationFrame(anchorRafRef.current);
      anchorRafRef.current = 0;
    },
    [],
  );

  // Only a scroll the user caused (wheel, touch, keys, scrollbar drag) may unpin.
  // Layout and image-load scrolls must not, or a thread opens far from the end.
  const userScrollUntilRef = React.useRef(0);
  const userScrollUpUntilRef = React.useRef(0);
  const markUserScroll = React.useCallback((windowMs: number, upward = false) => {
    const until = Date.now() + windowMs;
    userScrollUntilRef.current = Math.max(userScrollUntilRef.current, until);
    if (upward) {
      userScrollUpUntilRef.current = Math.max(userScrollUpUntilRef.current, until);
    }
  }, []);

  const handleScroll = React.useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const prevTop = lastScrollTopRef.current;
    lastScrollTopRef.current = el.scrollTop;
    const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (restoringRef.current || !landedRef.current) return;
    const now = Date.now();
    const userScrolling = now < userScrollUntilRef.current;
    if (now < focusUntilRef.current && !userScrolling) {
      // A jump to a turn is scrolling there (smoothly, possibly across the whole thread): it
      // never re-pins, even when it starts next to the end, and the hold lasts while it moves.
      focusUntilRef.current = Math.max(focusUntilRef.current, now + FOCUS_SCROLL_TAIL_MS);
      pinnedRef.current = false;
      updatePinned(false);
      scheduleCenterAnchor();
      return;
    }
    const userScrollingUp =
      now < userScrollUpUntilRef.current || (userScrolling && el.scrollTop < prevTop - 1);
    const nextPinned = nextPinnedState({
      pinned: pinnedRef.current,
      distFromBottom,
      userScrolling,
      userScrollingUp,
    });
    pinnedRef.current = nextPinned;
    updatePinned(nextPinned);
    // The anchor only matters while unpinned (pinned restores to the bottom), and the hit
    // test forces layout: skip it while pinned, and take at most one per frame (TON-46).
    if (!nextPinned) {
      scheduleCenterAnchor();
      maybeLoadEarlier();
    }
  }, [updatePinned, scheduleCenterAnchor, maybeLoadEarlier]);

  React.useEffect(() => {
    const el = scrollRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    let lastWidth = el.clientWidth;
    const restore = () => {
      if (pinnedRef.current) {
        el.scrollTop = el.scrollHeight;
        return;
      }
      const anchor = anchorRef.current;
      if (!anchor || !anchor.node.isConnected) return;
      const delta =
        anchor.node.getBoundingClientRect().top -
        el.getBoundingClientRect().top -
        anchor.offset;
      if (Math.abs(delta) > 1) el.scrollTop += delta;
    };
    const observer = new ResizeObserver(() => {
      if (el.clientWidth === lastWidth) return;
      lastWidth = el.clientWidth;
      // Text reflows over the next frames (images, code blocks); restore after both settle
      window.cancelAnimationFrame(widthRestoreRafRef.current);
      restoringRef.current = true;
      restore();
      widthRestoreRafRef.current = window.requestAnimationFrame(() => {
        restore();
        widthRestoreRafRef.current = window.requestAnimationFrame(() => {
          restore();
          restoringRef.current = false;
        });
      });
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
      window.cancelAnimationFrame(widthRestoreRafRef.current);
      widthRestoreRafRef.current = 0;
      restoringRef.current = false;
    };
  }, [threadId]);

  // Opening the thread (the list is keyed by thread): pin and land on the latest message
  // before paint, then follow the bottom for a few frames while images and code settle.
  const hasTurns = turns.length > 0;
  const landedForThreadRef = React.useRef(false);
  React.useLayoutEffect(() => {
    if (!hasTurns) {
      landedRef.current = true;
      setLanded(true);
      return;
    }
    if (landedForThreadRef.current) {
      landedRef.current = true;
      setLanded(true);
      return;
    }
    pinnedRef.current = true;
    updatePinned(true);
    const initialEl = scrollRef.current;
    if (initialEl) {
      initialEl.scrollTop = initialEl.scrollHeight;
      lastScrollTopRef.current = initialEl.scrollTop;
      lastPinnedHeightRef.current = initialEl.scrollHeight;
    }
    let raf = 0;
    let frames = 0;
    let lastHeight = -1;
    let stableFrames = 0;
    let revealTimer = 0;
    const reveal = () => {
      window.clearTimeout(revealTimer);
      window.cancelAnimationFrame(raf);
      // Mark landed only once reveal actually runs: React StrictMode runs cleanup
      // right after mount, cancelling timers before the second pass.
      landedForThreadRef.current = true;
      landedRef.current = true;
      setLanded(true);
    };
    // Hard safety cap so content is always visible within ~90ms even if images keep resizing.
    revealTimer = window.setTimeout(reveal, 90);
    const settle = () => {
      const el = scrollRef.current;
      if (!el || !pinnedRef.current || Date.now() < userScrollUntilRef.current) {
        reveal();
        return;
      }
      el.scrollTop = el.scrollHeight;
      lastScrollTopRef.current = el.scrollTop;
      lastPinnedHeightRef.current = el.scrollHeight;
      stableFrames = el.scrollHeight === lastHeight ? stableFrames + 1 : 0;
      lastHeight = el.scrollHeight;
      frames += 1;
      if (stableFrames >= 2 || frames >= 12) {
        reveal();
        return;
      }
      raf = window.requestAnimationFrame(settle);
    };
    raf = window.requestAnimationFrame(settle);
    return () => {
      window.clearTimeout(revealTimer);
      window.cancelAnimationFrame(raf);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hasTurns]);

  // Stick to bottom as new events stream in, only when content actually grew
  // (never yank the viewport on height-neutral subagent ticks or mid-user-scroll).
  const lastSeq = stream?.lastAppliedSeq ?? 0;
  const prevTurnCountRef = React.useRef(turns.length);
  const prevWaitingHintRef = React.useRef(waitingHint);
  React.useEffect(() => {
    const turnCountGrew = turns.length > prevTurnCountRef.current;
    const hintChanged = waitingHint !== prevWaitingHintRef.current;
    prevTurnCountRef.current = turns.length;
    prevWaitingHintRef.current = waitingHint;
    if (!pinnedToBottom) return;
    const raf = window.requestAnimationFrame(() => {
      const el = scrollRef.current;
      if (!el || !pinnedRef.current || Date.now() < userScrollUntilRef.current) return;
      const grew = el.scrollHeight > lastPinnedHeightRef.current;
      if (grew || turnCountGrew || hintChanged) {
        el.scrollTop = el.scrollHeight;
        lastPinnedHeightRef.current = el.scrollHeight;
      }
    });
    return () => window.cancelAnimationFrame(raf);
  }, [pinnedToBottom, lastSeq, turns.length, waitingHint]);

  // Content can grow OR shrink after it lays out (images loading, markdown collapsing,
  // diagrams rendering); keep pinned cleanly on any height change via a single rAF.
  React.useEffect(() => {
    const el = scrollRef.current;
    const content = contentRef.current;
    if (!el || !content || typeof ResizeObserver === "undefined") return;
    let lastHeight = content.offsetHeight;
    let pinRaf = 0;
    const observer = new ResizeObserver(() => {
      const height = content.offsetHeight;
      if (Math.abs(height - lastHeight) <= 0.5) return;
      lastHeight = height;
      if (!pinnedRef.current || Date.now() < userScrollUntilRef.current) return;
      if (pinRaf) return;
      pinRaf = window.requestAnimationFrame(() => {
        pinRaf = 0;
        if (!pinnedRef.current || Date.now() < userScrollUntilRef.current) return;
        el.scrollTop = el.scrollHeight;
        lastScrollTopRef.current = el.scrollTop;
        lastPinnedHeightRef.current = el.scrollHeight;
      });
    });
    observer.observe(content);
    return () => {
      observer.disconnect();
      if (pinRaf) {
        window.cancelAnimationFrame(pinRaf);
        pinRaf = 0;
      }
    };
  }, [threadId]);

  // Earlier turns: those loaded but not rendered yet, plus those still on the server.
  const remainingEarlierCount =
    totalTurns !== undefined && totalTurns > visibleTurns.length
      ? totalTurns - visibleTurns.length
      : windowStart > 0
        ? windowStart
        : null;
  const hasEarlier = windowStart > 0 || hasMoreTurns;

  // Setup belongs to a turn (shown under its message) or stands alone at the end of the
  // thread (a new thread getting ready before its first message, or a failed prepare).
  const setupAnchor = React.useMemo(
    () => resolveSetupAnchor(setupView, turns, activeTurnId),
    [setupView, turns, activeTurnId],
  );
  const setupTurnId = setupAnchor?.kind === "turn" ? setupAnchor.turnId : null;
  const standaloneSetup =
    setupView && setupAnchor?.kind === "standalone" ? (
      <div
        data-slot="transcript-setup-environment"
        className={cn(
          "flex flex-col px-[var(--conversation-text-inset)]",
          turns.length === 0 ? "pt-3" : "pb-3",
        )}
      >
        <SetupEnvironmentLine view={setupView} thread={setupThread} />
      </div>
    ) : null;

  const handleLoadEarlierClick = React.useCallback(() => {
    pinnedRef.current = false;
    updatePinned(false);
    if (windowStartRef.current > 0) {
      revealEarlierPage();
    } else if (hasMoreTurnsRef.current) {
      earlierRetryAtRef.current = 0;
      revealOnArrivalRef.current = true;
      fetchEarlierPage();
    }
  }, [updatePinned, revealEarlierPage, fetchEarlierPage]);

  const lastIndex = turns.length - 1;
  const threadBusy = activeTurnId !== null;

  return (
    <div className={cn("relative flex min-h-0 flex-1 flex-col", className)}>
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        onWheel={(event) => {
          const upward = event.deltaY < 0;
          markUserScroll(USER_SCROLL_WINDOW_MS.wheel, upward);
          if (upward) {
            const el = scrollRef.current;
            if (el && el.scrollHeight > el.clientHeight) {
              pinnedRef.current = false;
              updatePinned(false);
            }
          }
        }}
        onTouchMove={() => markUserScroll(USER_SCROLL_WINDOW_MS.touch)}
        onTouchEnd={() => markUserScroll(USER_SCROLL_WINDOW_MS.touchEnd)}
        onKeyDown={(event) => {
          if (SCROLL_KEYS.has(event.key)) {
            markUserScroll(USER_SCROLL_WINDOW_MS.key, SCROLL_UP_KEYS.has(event.key));
          }
        }}
        onPointerUp={() => markUserScroll(USER_SCROLL_WINDOW_MS.pointerUp)}
        onPointerDownCapture={(event) => {
          // A press on the scrollbar track/thumb drags the transcript; covers the drag.
          markUserScroll(USER_SCROLL_WINDOW_MS.pointerUp);
          captureAnchor(event.target as Element);
        }}
        data-slot="transcript-scroll"
        className={cn(
          "min-h-0 flex-1 overflow-y-auto px-3 transition-opacity duration-75 sm:px-5",
          landed ? "opacity-100" : "opacity-0",
        )}
      >
        <div ref={contentRef} className="mx-auto flex w-full max-w-[740px] flex-col pt-3 pb-14">
          {turns.length === 0 ? (
            standaloneSetup ?? (
              <div className="flex flex-col items-center justify-center py-20 text-center text-caption text-muted-foreground-2">
                No messages in this thread yet. Send a prompt below to get started.
              </div>
            )
          ) : (
            <>
              {hasEarlier && (
                <div
                  data-slot="transcript-load-earlier"
                  className="mb-3 flex h-8 items-center justify-center"
                >
                  {loadingEarlier ? (
                    <span className="inline-flex items-center gap-2 text-caption text-muted-foreground-2">
                      <DotGridLoader size={10} label="Loading earlier turns" />
                      <span>Loading earlier turns…</span>
                    </span>
                  ) : (
                    <Pressable
                      type="button"
                      onClick={handleLoadEarlierClick}
                      className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border border-border-2/80 bg-transparent px-2.5 text-caption text-muted-foreground-1 transition-colors hover:bg-secondary/70 hover:text-foreground"
                    >
                      <span>Load earlier turns</span>
                      {remainingEarlierCount !== null && remainingEarlierCount > 0 && (
                        <span className="font-mono text-micro text-muted-foreground-3 tabular-nums">
                          ({remainingEarlierCount})
                        </span>
                      )}
                    </Pressable>
                  )}
                </div>
              )}
              <PrependScrollAnchor
                firstTurnId={firstVisibleId}
                scrollRef={scrollRef}
                onCorrected={onAnchorCorrected}
              >
              {/* A block (not flex) column: a growing streaming turn never re-runs flex layout over every loaded row */}
              <div data-slot="transcript-turns">
              {visibleTurns.map((turn, i) => {
                const index = windowStart + i;
                const isLatest = index === lastIndex;
                const isSetupTurn = turn.id === setupTurnId;
                return (
                  <TranscriptTurnRow
                    key={turn.id}
                    threadId={threadId}
                    targetId={targetId}
                    isCloud={isCloud}
                    cwd={cwd}
                    turn={turn}
                    blocks={blocksByTurn.get(turn.id) ?? EMPTY_BLOCKS}
                    isActiveTurn={turn.id === activeTurnId}
                    threadBusy={threadBusy}
                    onOpenDiff={onOpenDiff}
                    onOpenFile={onOpenFile}
                    isLatestTurn={isLatest}
                    waitingHint={isLatest ? waitingHint : null}
                    waitingForRepo={isLatest ? waitingForRepo : undefined}
                    setupView={isSetupTurn ? setupView : undefined}
                    setupThread={isSetupTurn ? setupThread : undefined}
                  />
                );
              })}
              </div>
              </PrependScrollAnchor>
              {/* Setup no turn owns (a failed prepare after earlier turns): at the end, never on top */}
              {standaloneSetup}
              {!threadBusy && cloudIdleLine && (
                <div className="px-[var(--conversation-text-inset)] pt-1">{cloudIdleLine}</div>
              )}
              {/* The thread sleeps until a wake-up: its last line says until when, with Stop */}
              {!threadBusy && waitingThread && <WaitingLine thread={waitingThread} className="mt-1" />}
            </>
          )}
        </div>
      </div>

      {/* Same placeholder as the page's cold load, kept up while the first layout settles */}
      {!landed && (
        <TranscriptSkeleton className="pointer-events-none absolute inset-0 z-[1] bg-panel" />
      )}

      {/* Fallback Jump-to-Latest button only when parent does not manage the dock pill strip */}
      {!onPinnedChange && !pinnedToBottom && turns.length > 0 && (
        <div className="pointer-events-none absolute right-5 bottom-3 z-20 flex justify-end">
          <Pressable
            type="button"
            onClick={() => scrollToBottom("smooth")}
            aria-label="Jump to latest"
            className="pointer-events-auto inline-flex size-7 cursor-pointer items-center justify-center rounded-full border border-border-2 bg-popover/95 text-foreground shadow-overlay backdrop-blur-xs transition-colors hover:bg-card-hover"
          >
            <ArrowDown className="size-3.5" />
          </Pressable>
        </div>
      )}
    </div>
  );
}
