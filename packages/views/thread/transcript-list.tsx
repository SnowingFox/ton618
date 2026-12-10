import * as React from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { ArrowDown } from "lucide-react";
import type {
  ChatBlock,
  ThreadStreamState,
  TurnRecord,
} from "@ton618/core";
import { cn } from "@ton618/ui";
import {
  collectThreadTasks,
  parseTimeMs,
  selectRunningTail,
  type ThreadTaskEntry,
} from "./transcript-model";
import { TurnView } from "./turn-view";

const EMPTY_BLOCKS: readonly ChatBlock[] = [];
const EMPTY_SET: ReadonlySet<string> = new Set();

function sameBlocks(a: readonly ChatBlock[] | undefined, b: readonly ChatBlock[]): boolean {
  if (!a || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) if (a[i] !== b[i]) return false;
  return true;
}

export interface TranscriptListProps {
  threadId: string;
  cwd?: string;
  stream: ThreadStreamState | undefined;
  /**
   * The turn the page treats as running (defaults to the stream's). The page
   * passes null for a turn the server has already left idle.
   */
  activeTurnId?: string | null;
  onOpenDiff?: (filePath?: string) => void;
  /** Called whenever scroll-pin state changes so parent can dock Jump-to-latest cleanly. */
  onPinnedChange?: (pinned: boolean) => void;
  /** Exposes `scrollToBottom` imperatively to the parent bottom dock. */
  scrollToBottomRef?: React.MutableRefObject<
    ((behavior?: ScrollBehavior) => void) | null
  >;
  /** Background tasks of the thread (the page settles stale turns); computed here if absent. */
  tasks?: readonly ThreadTaskEntry[];
  className?: string;
}

export function TranscriptList({
  threadId,
  cwd,
  stream,
  activeTurnId: activeTurnIdProp,
  onOpenDiff,
  onPinnedChange,
  scrollToBottomRef,
  tasks: tasksProp,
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

  // Live background work renders at the bottom of the newest turn
  const tasks = React.useMemo(
    () => tasksProp ?? collectThreadTasks(stream),
    [tasksProp, stream],
  );
  const lastTurn = turns[turns.length - 1];
  const runningTail = React.useMemo(
    () =>
      selectRunningTail(
        turns.map((t) => t.id),
        tasks,
        {
          activeTurnId,
          turnStartedAtMs: parseTimeMs(lastTurn?.startedAt),
        },
      ),
    [turns, tasks, activeTurnId, lastTurn?.startedAt],
  );
  const continuedSignature = runningTail
    ? Array.from(runningTail.blockIds).sort().join("|")
    : "";
  const continuedBelow = React.useMemo<ReadonlySet<string>>(
    () => (continuedSignature ? new Set(continuedSignature.split("|")) : EMPTY_SET),
    [continuedSignature],
  );

  const virtualizer = useVirtualizer({
    count: turns.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 240,
    overscan: 4,
    getItemKey: (index) => turns[index]?.id ?? index,
  });

  const updatePinned = React.useCallback((next: boolean) => {
    setPinnedToBottom((prev) => (prev === next ? prev : next));
  }, []);

  // Notify the parent after commit — never from inside a setState updater, which
  // would update ThreadPage while TranscriptList is rendering.
  React.useEffect(() => {
    onPinnedChange?.(pinnedToBottom);
  }, [pinnedToBottom, onPinnedChange]);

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

  const handleScroll = React.useCallback(() => {
    const el = scrollRef.current;
    if (!el) return;
    const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (restoringRef.current) return;
    updatePinned(distFromBottom < 80);
    captureCenterAnchor();
  }, [updatePinned, captureCenterAnchor]);

  React.useEffect(() => {
    const el = scrollRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    let lastWidth = el.clientWidth;
    let raf = 0;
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
      window.cancelAnimationFrame(raf);
      restoringRef.current = true;
      restore();
      raf = window.requestAnimationFrame(() => {
        restore();
        raf = window.requestAnimationFrame(() => {
          restore();
          restoringRef.current = false;
        });
      });
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
      window.cancelAnimationFrame(raf);
      restoringRef.current = false;
    };
  }, []);

  // Reset pinned state cleanly when switching threads
  React.useEffect(() => {
    updatePinned(true);
  }, [threadId, updatePinned]);

  // Stick to bottom as new events stream in
  const lastSeq = stream?.lastAppliedSeq ?? 0;
  React.useEffect(() => {
    if (!pinnedToBottom) return;
    const raf = window.requestAnimationFrame(() => {
      const el = scrollRef.current;
      if (el) {
        el.scrollTop = el.scrollHeight;
      }
    });
    return () => window.cancelAnimationFrame(raf);
  }, [pinnedToBottom, lastSeq, turns.length, continuedSignature]);

  // Content can grow after its row is measured (images loading, diagrams rendering);
  // stay at the bottom when it does.
  const contentRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    const el = scrollRef.current;
    const content = contentRef.current;
    if (!el || !content || typeof ResizeObserver === "undefined") return;
    let lastHeight = content.offsetHeight;
    const observer = new ResizeObserver(() => {
      const height = content.offsetHeight;
      const grew = height > lastHeight;
      lastHeight = height;
      if (grew && pinnedRef.current) el.scrollTop = el.scrollHeight;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, []);

  return (
    <div className={cn("relative flex min-h-0 flex-1 flex-col", className)}>
      <div
        ref={scrollRef}
        onScroll={handleScroll}
        onPointerDownCapture={(event) => captureAnchor(event.target as Element)}
        data-slot="transcript-scroll"
        className="min-h-0 flex-1 overflow-y-auto px-3 sm:px-5"
      >
        <div ref={contentRef} className="mx-auto flex w-full max-w-[740px] flex-col pb-14">
          {turns.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-20 text-center text-caption text-muted-foreground-2">
              No messages in this thread yet. Send a prompt below to get started.
            </div>
          ) : (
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
                      cwd={cwd}
                      turn={turn}
                      blocks={turnBlocks}
                      isActiveTurn={turn.id === activeTurnId}
                      threadBusy={activeTurnId !== null}
                      onOpenDiff={onOpenDiff}
                      continuedBelow={continuedBelow}
                      isLatestTurn={isLatest}
                      runningTail={isLatest ? runningTail : null}
                      allTasks={isLatest && runningTail ? tasks : undefined}
                    />
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>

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
