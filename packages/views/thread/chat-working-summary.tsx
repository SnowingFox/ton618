import * as React from "react";
import { ChevronRight } from "lucide-react";
import type { ChatBlock } from "@ton618/core";
import {
  AutoWidth,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  DurationRoll,
  MOTION_SIZE_MS,
  Pressable,
  StepDetailPartsInline,
  TextRoll,
  cn,
  formatDuration,
  useThrottledValue,
} from "@ton618/ui";
import { chatActivity, msToNextTurnSecond, nextTurnElapsedMs } from "./chat-working-model";
import { ChatWorkingTrace } from "./chat-working-trace";

/**
 * How long the turn has run. Only this element renders each second (TON-147). `role="timer"` is
 * silent for screen readers unless they read the line.
 */
function TurnTime({ since }: { since: number }) {
  const [ms, setMs] = React.useState(() => nextTurnElapsedMs(0, since, Date.now()));
  React.useEffect(() => {
    // A start ahead of this device's clock counts from now instead of standing still.
    const start = Math.min(since, Date.now());
    let timer = 0;
    const tick = () => {
      window.clearTimeout(timer);
      const now = Date.now();
      setMs((shown) => nextTurnElapsedMs(shown, start, now));
      timer = window.setTimeout(tick, msToNextTurnSecond(start, now));
    };
    tick();
    // Background tabs and sleep hold timers back: catch up as soon as the page is seen again.
    document.addEventListener("visibilitychange", tick);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [since]);
  return (
    <span role="timer" aria-label={formatDuration(ms)} className="inline-flex shrink-0">
      <span aria-hidden="true" className="inline-flex">
        <DurationRoll ms={ms} />
      </span>
    </span>
  );
}

/**
 * The one live line of a running chat turn: "Thinking for 8s", then "Working for 1m 12s · Ran 2
 * commands ›" from its first step (TON-375). Expanding it shows the transcript's own step trace
 * for the turn (TON-335), not a second summary list. The rows mount only while open, so a
 * collapsed summary never builds the trace (TON-147).
 */
export function ChatWorkingSummary({ threadId, cwd, blocks, subagentsRun = false, startedAtMs, onOpenDiff, onUrlClick, onFileClick }: {
  threadId: string;
  cwd?: string;
  blocks: readonly ChatBlock[];
  /** Subagents are at work: the captain waits for them, it doesn't think. */
  subagentsRun?: boolean;
  startedAtMs?: number;
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string, opts?: { isDir?: boolean }) => void;
}) {
  const { summary: latestSummary, detail: latestDetail, activities } = React.useMemo(() => chatActivity(blocks), [blocks]);
  // One object per wording, so a burst of steps rolls once and streamed text changes nothing.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const latest = React.useMemo(() => ({ summary: latestSummary, detail: latestDetail }), [latestSummary]);
  const { summary, detail } = useThrottledValue(latest);
  const [open, setOpen] = React.useState(false);
  const [rowsMounted, setRowsMounted] = React.useState(false);
  const expandable = activities.length > 0;
  if (open && !rowsMounted) setRowsMounted(true);
  React.useEffect(() => {
    if (open || !rowsMounted) return;
    const timer = window.setTimeout(() => setRowsMounted(false), MOTION_SIZE_MS + 40);
    return () => window.clearTimeout(timer);
  }, [open, rowsMounted]);
  const summaryRef = React.useRef<HTMLDivElement>(null);
  const panelRef = React.useRef<HTMLDivElement>(null);
  // The transcript temporarily suspends pinning during pointer input. Reveal the
  // fully opened list once, including when reduced motion skips transitionend.
  React.useEffect(() => {
    const summary = summaryRef.current;
    if (!open || !summary || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      const panel = panelRef.current;
      if (!panel || !panel.clientHeight || panel.clientHeight < panel.scrollHeight) return;
      observer.disconnect();
      summary.scrollIntoView({ block: "nearest" });
    });
    observer.observe(summary);
    return () => observer.disconnect();
  }, [open]);
  const [mountedAt] = React.useState(Date.now);
  return (
    <div ref={summaryRef} data-slot="chat-working-summary" className="@container min-w-0 max-w-full scroll-mb-12 text-[12.5px] leading-5 text-muted-foreground-2">
      <Collapsible open={open} onOpenChange={setOpen}>
        {/* The same row for the whole turn, so the word, the time and the counts roll in place.
            The button lies over it: its name holds still while the time ticks. One alpha mask
            sweeps the whole live content (text, rolling digits and inline Lucide icons) together;
            the absolute trigger stays outside the mask so its focus ring is never dimmed (TON-613). */}
        <div className="ton-live-shimmer-row relative flex min-h-7 w-fit max-w-full items-center rounded-md px-0.5">
          <div data-slot="chat-working-live" className="ton-live-shimmer flex min-w-0 max-w-full items-center gap-1.5">
            {/* Capped at the line's width less the chevron: the summary truncates, the time never does */}
            <AutoWidth className="min-w-0" innerClassName="max-w-[calc(100cqw-20px)] gap-1.5">
              <span className="inline-flex shrink-0 items-center whitespace-pre">
                <TextRoll text={summary || subagentsRun ? "Working" : "Thinking"} minHoldMs={0} minWidthText={["Thinking"]} fadeRight={false} className="text-[length:inherit] font-medium" />
                <span>{" for "}</span>
                <TurnTime since={startedAtMs ?? mountedAt} />
              </span>
              {summary && (
                <>
                  <span aria-hidden="true">·</span>
                  {/* Inline parts, so a narrow row cuts mid-text instead of dropping a whole part */}
                  <span aria-hidden="true" data-slot="chat-working-steps" className="min-w-0 truncate tabular-nums">
                    {detail ? <>{detail.action} <StepDetailPartsInline parts={detail.detailParts} className="inline [&>span]:inline [&_svg]:mr-1" /></> : summary}
                  </span>
                </>
              )}
            </AutoWidth>
            {expandable && (
              // Its glyph starts 4px inside its box: without the pull the gap looks wider than the dot's (TON-615)
              <ChevronRight aria-hidden className={`-ml-1 size-3.5 shrink-0 transition-transform motion-reduce:transition-none ${open ? "rotate-90" : ""}`} />
            )}
          </div>
          {expandable && (
            <CollapsibleTrigger render={<Pressable type="button" aria-label={summary ?? "Show steps"} title={summary} className="absolute inset-0 rounded-md" />} />
          )}
        </div>
        {expandable && (
          <CollapsibleContent
            ref={panelRef}
            className="h-[var(--collapsible-panel-height)] overflow-hidden transition-[height,opacity] duration-[var(--motion-size)] ease-[var(--motion-size-ease)] data-[ending-style]:h-0 data-[starting-style]:h-0 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-reduce:transition-none">
            <div className="mt-1 max-h-[min(50dvh,28rem)] overflow-y-auto px-0.5 pt-1">
              {rowsMounted && (
                <ChatWorkingTrace
                  threadId={threadId}
                  cwd={cwd}
                  blocks={blocks}
                  onOpenDiff={onOpenDiff}
                  onUrlClick={onUrlClick}
                  onFileClick={onFileClick}
                />
              )}
            </div>
          </CollapsibleContent>
        )}
      </Collapsible>
    </div>
  );
}
