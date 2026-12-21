import * as React from "react";
import { ChevronRight } from "lucide-react";
import type { ChatBlock } from "@ton618/core";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  DurationRoll,
  Pressable,
  TextShimmer,
} from "@ton618/ui";
import { useNow } from "../machines/use-live-ui";
import { chatActivity } from "./chat-working-model";
import { ChatWorkingTrace } from "./chat-working-trace";

function Elapsed({ since }: { since: number }) {
  const now = useNow();
  return <DurationRoll ms={Math.max(0, now - since)} />;
}

/**
 * The one live line of a running chat turn: "Working · Ran 2 commands ›". Expanding it shows the
 * transcript's own step trace for the turn (TON-335), not a second summary list. The rows mount
 * only while open, so a collapsed summary never builds the trace (TON-147).
 */
export function ChatWorkingSummary({ threadId, cwd, blocks, startedAtMs, onOpenDiff, onUrlClick, onFileClick }: {
  threadId: string;
  cwd?: string;
  blocks: readonly ChatBlock[];
  startedAtMs?: number;
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick?: (url: string) => void;
  onFileClick?: (path: string, opts?: { isDir?: boolean }) => void;
}) {
  const { summary, activities } = React.useMemo(() => chatActivity(blocks), [blocks]);
  const [open, setOpen] = React.useState(false);
  const [rowsMounted, setRowsMounted] = React.useState(false);
  if (open && !rowsMounted) setRowsMounted(true);
  React.useEffect(() => {
    if (open || !rowsMounted) return;
    const timer = window.setTimeout(() => setRowsMounted(false), 220);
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
  const label = (
    <>
      <TextShimmer tone="secondary" className="shrink-0 font-medium leading-5">Working</TextShimmer>
      <span aria-hidden="true">·</span>
      {summary
        ? <span className="truncate tabular-nums" title={summary}>{summary}</span>
        : <Elapsed since={startedAtMs ?? mountedAt} />}
    </>
  );
  const row = "flex min-h-7 max-w-full items-center gap-1.5 rounded-md px-0.5 text-left";
  return (
    <div ref={summaryRef} data-slot="chat-working-summary" className="min-w-0 max-w-full scroll-mb-12 text-[12.5px] leading-5 text-muted-foreground-2">
      {activities.length === 0 ? <div className={row}>{label}</div> : (
        <Collapsible open={open} onOpenChange={setOpen}>
          <CollapsibleTrigger render={<Pressable type="button" className={row + " hover:text-foreground"} />}>
            {label}
            <ChevronRight aria-hidden className={`size-3.5 shrink-0 transition-transform motion-reduce:transition-none ${open ? "rotate-90" : ""}`} />
          </CollapsibleTrigger>
          <CollapsibleContent
            ref={panelRef}
            className="h-[var(--collapsible-panel-height)] overflow-hidden transition-[height,opacity] duration-200 ease-out data-[ending-style]:h-0 data-[starting-style]:h-0 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-reduce:transition-none">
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
        </Collapsible>
      )}
    </div>
  );
}
