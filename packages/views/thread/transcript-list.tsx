import * as React from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowDown } from "lucide-react";
import type {
  ChatBlock,
  Thread,
  ThreadStreamState,
  TurnRecord,
} from "@ton618/core";
import { cn, DotGridLoader } from "@ton618/ui";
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
import { TranscriptSkeleton } from "./transcript-skeleton";
import { TurnView } from "./turn-view";
import { SetupEnvironmentLine } from "./setup-environment-block";
import {
  resolveSetupAnchor,
  type SetupEnvironmentView,
} from "./setup-environment-model";

const EMPTY_BLOCKS: readonly ChatBlock[] = [];

function sameBlocks(a: readonly ChatBlock[] | undefined, b: readonly ChatBlock[]): boolean {
  if (!a || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) if (a[i] !== b[i]) return false;
  return true;
}

/**
 * Rough height estimate for one turn before DOM measurement. A realistic estimate
 * lets the virtualizer start near the bottom on thread switch without mounting
 * and Markdown-parsing skipped earlier turns or visibly bouncing across frames.
 */
function estimateTurnHeight(
  turn: TurnRecord | undefined,
  blocks: readonly ChatBlock[],
): number {
  if (!turn) return 220;
  let px = 84;
  if (turn.userMessage) {
    px += Math.min(340, Math.ceil(turn.userMessage.length / 55) * 22 + 28);
  }
  if (turn.attachments && turn.attachments.length > 0) {
    px += 72;
  }
  let hasWork = false;
  let subagentCount = 0;
  let lastTextLen = 0;
  for (const blk of blocks) {
    if (blk.kind === "task" && blk.task.kind === "subagent") {
      subagentCount += 1;
    } else if (blk.kind === "text") {
      lastTextLen = blk.content.length;
    } else if (blk.kind === "steer") {
      px += 68;
    } else if (blk.kind === "error") {
      px += 74;
    } else if (blk.kind === "diff") {
      px += 52;
    } else {
      hasWork = true;
    }
  }
  if (hasWork) px += 44;
  if (subagentCount > 0) px += 32 + subagentCount * 68;
  if (lastTextLen > 0) {
    px += Math.min(900, Math.ceil(lastTextLen / 65) * 22 + 24);
  }
  return Math.max(120, px);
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
  /** Whether older turns exist on the server before the current window. */
  hasMoreTurns?: boolean;
  /** Whether an earlier-turns page fetch is currently in flight. */
  loadingEarlier?: boolean;
  /** Total turns in the thread (used to show remaining count in the top header). */
  totalTurns?: number;
  /** Callback to fetch and prepend the next page of earlier turns. */
  onLoadEarlier?: () => void | Promise<unknown>;
  /** The repository is still being cloned / prepared: the active turn waits for it. */
  waitingForRepo?: string;
  /**
   * The thread's environment setup (TON-88). It is shown as part of the turn it belongs to,
   * below that turn's message, or as the thread's only line while a new thread gets ready.
   * It never sits above the conversation.
   */
  setupView?: SetupEnvironmentView | null;
  /** Thread for the setup line's inline fix. */
  setupThread?: Pick<Thread, "id" | "projectId" | "title">;
  className?: string;
}

const AUTO_LOAD_TOP_THRESHOLD_PX = 220;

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
  setupView,
  setupThread,
  className,
}: TranscriptListProps): React.JSX.Element {
  const scrollRef = React.useRef<HTMLDivElement>(null);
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

  // Per-turn block arrays keep their identity while their blocks are unchanged,
  // so memoized TurnViews for settled turns skip re-rendering on each event.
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
  const hint = React.useMemo(
    () => selectWaitingHint(turns.map((t) => t.id), tasks),
    [turns, tasks],
  );
  const hintSubagents = hint?.subagents ?? 0;
  const hintShells = hint?.shells ?? 0;
  const hintTurnId = hint?.turnId;
  // Stable identity so the memoized TurnView only re-renders when the counts change
  const waitingHint = React.useMemo(
    () =>
      hintTurnId ? { turnId: hintTurnId, subagents: hintSubagents, shells: hintShells } : null,
    [hintTurnId, hintSubagents, hintShells],
  );

  // Estimate initial scroll offset near the bottom so virtualizer immediately
  // renders only the trailing turns on mount instead of mounting top-of-thread turns.
  const initialEstimatedOffset = React.useMemo(() => {
    let sum = 0;
    for (const t of turns) {
      sum += estimateTurnHeight(t, blocksByTurn.get(t.id) ?? EMPTY_BLOCKS);
    }
    return Math.max(0, sum - 600);
    // Intentionally computed once per mounted TranscriptList (keyed by threadId).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const virtualizer = useVirtualizer({
    count: turns.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) => {
      const turn = turns[index];
      return estimateTurnHeight(
        turn,
        turn ? (blocksByTurn.get(turn.id) ?? EMPTY_BLOCKS) : EMPTY_BLOCKS,
      );
    },
    initialOffset: initialEstimatedOffset,
    overscan: 3,
    getItemKey: (index) => turns[index]?.id ?? index,
  });

  // Hide the scroll viewport for the 1–2 frames while initial virtualizer
  // measurements settle at the bottom, preventing any visible jump/twitch on switch.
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

  // Scroll anchor: keeps what the user was looking at (or just clicked) in
  // place when the column width changes, e.g. when the side view opens.
  const anchorRef = React.useRef<{ node: Element; offset: number } | null>(null);
  const pinnedRef = React.useRef(true);
  pinnedRef.current = pinnedToBottom;
  const restoringRef = React.useRef(false);
  const widthRestoreRafRef = React.useRef(0);

  // Zero-jump scroll preservation across earlier-turn prepends.
  const prependSnapshotRef = React.useRef<{
    prevFirstTurnId: string;
    prevScrollHeight: number;
    prevScrollTop: number;
    anchorTurnId?: string;
    anchorTop?: number;
  } | null>(null);
  const prevFirstTurnIdRef = React.useRef<string | undefined>(turns[0]?.id);
  const prevTurnsLenForPrependRef = React.useRef<number>(turns.length);
  const prevScrollHeightRef = React.useRef<number>(0);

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

  const triggerLoadEarlier = React.useCallback(() => {
    if (!hasMoreTurns || loadingEarlier || !onLoadEarlier) return;
    pinnedRef.current = false;
    updatePinned(false);
    const el = scrollRef.current;
    const firstTurnId = turns[0]?.id;
    if (el && firstTurnId) {
      let anchorTurnId: string | undefined;
      let anchorTop: number | undefined;
      const elRect = el.getBoundingClientRect();
      const nodes = el.querySelectorAll<HTMLElement>("[data-turn-id]");
      for (let i = 0; i < nodes.length; i += 1) {
        const node = nodes[i]!;
        const rect = node.getBoundingClientRect();
        if (rect.bottom > elRect.top + 4) {
          anchorTurnId = node.dataset.turnId;
          anchorTop = rect.top - elRect.top;
          break;
        }
      }
      prependSnapshotRef.current = {
        prevFirstTurnId: firstTurnId,
        prevScrollHeight: el.scrollHeight,
        prevScrollTop: el.scrollTop,
        anchorTurnId,
        anchorTop,
      };
    }
    void onLoadEarlier();
  }, [hasMoreTurns, loadingEarlier, onLoadEarlier, turns, updatePinned]);

  // Only a scroll the user caused (wheel, touch, keys, scrollbar drag) may unpin.
  // Measurement and image-load scrolls must not, or a thread opens far from the end.
  const userScrollUntilRef = React.useRef(0);
  const userScrollUpUntilRef = React.useRef(0);
  const lastScrollTopRef = React.useRef(0);
  const lastPinnedHeightRef = React.useRef(0);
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
    prevScrollHeightRef.current = el.scrollHeight;
    const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (restoringRef.current || !landedRef.current) return;
    const now = Date.now();
    const userScrolling = now < userScrollUntilRef.current;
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
    if (!nextPinned) scheduleCenterAnchor();
    if (
      landedRef.current &&
      !nextPinned &&
      hasMoreTurns &&
      !loadingEarlier &&
      onLoadEarlier &&
      el.scrollTop < AUTO_LOAD_TOP_THRESHOLD_PX
    ) {
      triggerLoadEarlier();
    }
  }, [
    updatePinned,
    scheduleCenterAnchor,
    hasMoreTurns,
    loadingEarlier,
    onLoadEarlier,
    triggerLoadEarlier,
  ]);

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
      // Turn rows re-measure a frame later; restore after both settle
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

  // Synchronously adjust scrollTop before paint whenever earlier turns are prepended
  // at index 0 so the user's reading position never jumps a pixel.
  const firstTurnId = turns[0]?.id;
  const prevPrependThreadIdRef = React.useRef<string>(threadId);
  React.useLayoutEffect(() => {
    const el = scrollRef.current;
    const sameThread = prevPrependThreadIdRef.current === threadId;
    prevPrependThreadIdRef.current = threadId;

    const prevFirst = prevFirstTurnIdRef.current;
    const prevLen = prevTurnsLenForPrependRef.current;
    prevFirstTurnIdRef.current = firstTurnId;
    prevTurnsLenForPrependRef.current = turns.length;

    if (!sameThread) {
      prependSnapshotRef.current = null;
      if (el) prevScrollHeightRef.current = el.scrollHeight;
      return;
    }

    const snap = prependSnapshotRef.current;
    const prependedAtHead =
      Boolean(firstTurnId && prevFirst && firstTurnId !== prevFirst && turns.length > prevLen);

    if (el && prependedAtHead && !pinnedRef.current) {
      restoringRef.current = true;
      let adjusted = false;
      if (snap?.anchorTurnId && snap.anchorTop !== undefined) {
        const anchorNode = el.querySelector<HTMLElement>(
          `[data-turn-id="${CSS.escape ? CSS.escape(snap.anchorTurnId) : snap.anchorTurnId}"]`,
        );
        if (anchorNode) {
          const elRect = el.getBoundingClientRect();
          const newTop = anchorNode.getBoundingClientRect().top - elRect.top;
          const delta = newTop - snap.anchorTop;
          if (Math.abs(delta) > 0.5) {
            el.scrollTop += delta;
          }
          adjusted = true;
        } else {
          // Anchor shifted out of the virtualized window: scroll directly to its new index
          // and re-apply its prior viewport top offset cleanly.
          const newIdx = turns.findIndex((t) => t.id === snap.anchorTurnId);
          if (newIdx >= 0) {
            virtualizer.scrollToIndex(newIdx, { align: "start" });
            if (snap.anchorTop > 0) {
              el.scrollTop = Math.max(0, el.scrollTop - snap.anchorTop);
            }
            adjusted = true;
          }
        }
      }
      if (!adjusted) {
        const prevHeight = snap?.prevScrollHeight ?? prevScrollHeightRef.current;
        const delta = el.scrollHeight - prevHeight;
        if (delta > 0) {
          el.scrollTop += delta;
        }
      }
      lastScrollTopRef.current = el.scrollTop;
      prevScrollHeightRef.current = el.scrollHeight;
      prependSnapshotRef.current = null;
      window.requestAnimationFrame(() => {
        restoringRef.current = false;
      });
    } else if (el) {
      prevScrollHeightRef.current = el.scrollHeight;
      if (!loadingEarlier) {
        prependSnapshotRef.current = null;
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId, firstTurnId, turns.length, loadingEarlier]);

  // Switching threads (or a cold open): pin, cancel any leftover width-restore frames,
  // and jump straight to the latest message before paint.
  const landedForThreadRef = React.useRef<string | null>(null);
  const hasTurns = turns.length > 0;
  React.useLayoutEffect(() => {
    window.cancelAnimationFrame(widthRestoreRafRef.current);
    widthRestoreRafRef.current = 0;
    restoringRef.current = false;
    prependSnapshotRef.current = null;
    updatePinned(true);
    pinnedRef.current = true;
    userScrollUntilRef.current = 0;
    userScrollUpUntilRef.current = 0;
    lastPinnedHeightRef.current = 0;
    if (landedForThreadRef.current !== threadId) {
      if (hasTurns) {
        landedRef.current = false;
        setLanded(false);
      } else {
        landedRef.current = true;
        setLanded(true);
      }
    }
    const el = scrollRef.current;
    if (el) {
      if (turns.length > 0) {
        virtualizer.scrollToIndex(turns.length - 1, { align: "end" });
      }
      el.scrollTop = el.scrollHeight;
      lastScrollTopRef.current = el.scrollTop;
      lastPinnedHeightRef.current = el.scrollHeight;
      prevScrollHeightRef.current = el.scrollHeight;
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [threadId, updatePinned]);

  // Keep landing on the bottom inside useLayoutEffect until initial virtualizer
  // row measurements settle, avoiding any opacity-100 -> opacity-0 -> opacity-100 blink.
  React.useLayoutEffect(() => {
    if (!hasTurns) {
      landedRef.current = true;
      setLanded(true);
      return;
    }
    if (landedForThreadRef.current === threadId) {
      landedRef.current = true;
      setLanded(true);
      return;
    }
    landedForThreadRef.current = threadId;
    landedRef.current = false;
    setLanded(false);
    const initialEl = scrollRef.current;
    if (initialEl && pinnedRef.current) {
      if (turns.length > 0) {
        virtualizer.scrollToIndex(turns.length - 1, { align: "end" });
      }
      initialEl.scrollTop = initialEl.scrollHeight;
      lastScrollTopRef.current = initialEl.scrollTop;
      lastPinnedHeightRef.current = initialEl.scrollHeight;
      prevScrollHeightRef.current = initialEl.scrollHeight;
    }
    let raf = 0;
    let frames = 0;
    let lastHeight = -1;
    let stableFrames = 0;
    // Hard safety cap so content is always visible within ~90ms even if images keep resizing.
    const revealTimer = window.setTimeout(() => {
      landedRef.current = true;
      setLanded(true);
    }, 90);
    const settle = () => {
      const el = scrollRef.current;
      if (!el || !pinnedRef.current || Date.now() < userScrollUntilRef.current) {
        landedRef.current = true;
        setLanded(true);
        return;
      }
      el.scrollTop = el.scrollHeight;
      lastScrollTopRef.current = el.scrollTop;
      lastPinnedHeightRef.current = el.scrollHeight;
      prevScrollHeightRef.current = el.scrollHeight;
      stableFrames = el.scrollHeight === lastHeight ? stableFrames + 1 : 0;
      lastHeight = el.scrollHeight;
      frames += 1;
      if (stableFrames >= 2 || frames >= 12) {
        landedRef.current = true;
        setLanded(true);
        return;
      }
      raf = window.requestAnimationFrame(settle);
    };
    raf = window.requestAnimationFrame(settle);
    return () => {
      window.clearTimeout(revealTimer);
      window.cancelAnimationFrame(raf);
    };
  }, [threadId, hasTurns]);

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

  // Content can grow OR shrink after rows measure/settle (images loading, markdown
  // collapsing, diagrams rendering); keep pinned cleanly on any height change via a single rAF.
  const contentRef = React.useRef<HTMLDivElement>(null);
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
        prevScrollHeightRef.current = el.scrollHeight;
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

  const remainingEarlierCount =
    totalTurns !== undefined && totalTurns > turns.length
      ? totalTurns - turns.length
      : null;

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
              {hasMoreTurns && (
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
                    <button
                      type="button"
                      onClick={triggerLoadEarlier}
                      className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border border-border-2/80 bg-transparent px-2.5 text-caption text-muted-foreground-1 transition-colors hover:bg-secondary/70 hover:text-foreground"
                    >
                      <span>Load earlier turns</span>
                      {remainingEarlierCount !== null && remainingEarlierCount > 0 && (
                        <span className="font-mono text-micro text-muted-foreground-3 tabular-nums">
                          ({remainingEarlierCount})
                        </span>
                      )}
                    </button>
                  )}
                </div>
              )}
              <div
                style={{
                  height: `${virtualizer.getTotalSize()}px`,
                  position: "relative",
                  width: "100%",
                }}
              >
                {virtualizer.getVirtualItems().map((vRow) => {
                  const turn = turns[vRow.index];
                  if (!turn) return null;
                  const turnBlocks = blocksByTurn.get(turn.id) ?? EMPTY_BLOCKS;
                  const isLatest = vRow.index === turns.length - 1;

                  return (
                    <div
                      key={vRow.key}
                      data-index={vRow.index}
                      data-turn-id={turn.id}
                      ref={virtualizer.measureElement}
                      style={{
                        position: "absolute",
                        top: 0,
                        left: 0,
                        width: "100%",
                        transform: `translateY(${vRow.start}px)`,
                      }}
                    >
                      <TurnView
                        threadId={threadId}
                        targetId={targetId}
                        isCloud={isCloud}
                        cwd={cwd}
                        turn={turn}
                        blocks={turnBlocks}
                        isActiveTurn={turn.id === activeTurnId}
                        threadBusy={activeTurnId !== null}
                        onOpenDiff={onOpenDiff}
                        onOpenFile={onOpenFile}
                        isLatestTurn={isLatest}
                        waitingHint={isLatest ? waitingHint : null}
                        waitingForRepo={isLatest ? waitingForRepo : undefined}
                        setupView={turn.id === setupTurnId ? setupView : undefined}
                        setupThread={turn.id === setupTurnId ? setupThread : undefined}
                      />
                    </div>
                  );
                })}
              </div>
              {/* Setup no turn owns (a failed prepare after earlier turns): at the end, never on top */}
              {standaloneSetup}
            </>
          )}
        </div>
      </div>

      {/* Same placeholder as the page's cold load, kept up while rows settle at the bottom */}
      {!landed && (
        <TranscriptSkeleton className="pointer-events-none absolute inset-0 z-[1] bg-panel" />
      )}

      {/* Fallback Jump-to-Latest button only when parent does not manage the dock pill strip */}
      {!onPinnedChange && !pinnedToBottom && turns.length > 0 && (
        <div className="pointer-events-none absolute right-5 bottom-3 z-20 flex justify-end">
          <button
            type="button"
            onClick={() => scrollToBottom("smooth")}
            aria-label="Jump to latest"
            className="pointer-events-auto inline-flex size-7 cursor-pointer items-center justify-center rounded-full border border-border-2 bg-popover/95 text-foreground shadow-overlay backdrop-blur-xs transition-colors hover:bg-card-hover"
          >
            <ArrowDown className="size-3.5" />
          </button>
        </div>
      )}
    </div>
  );
}
