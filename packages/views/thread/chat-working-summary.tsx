import * as React from "react";
import { Brain, ChevronRight, Files, Terminal } from "lucide-react";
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

function Elapsed({ since }: { since: number }) {
  const now = useNow();
  return <DurationRoll ms={Math.max(0, now - since)} />;
}

export function ChatWorkingSummary({ blocks, startedAtMs }: {
  blocks: readonly ChatBlock[];
  startedAtMs?: number;
}) {
  const { summary, activities } = React.useMemo(() => chatActivity(blocks), [blocks]);
  const [open, setOpen] = React.useState(false);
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
            <ol className="mt-1 flex max-h-[min(40dvh,20rem)] flex-col gap-2 overflow-y-auto border-t-[0.5px] border-border-1 px-0.5 pt-2.5">
              {activities.map(({ id, label, kind, since }) => {
                const Icon = kind === "thinking" ? Brain : kind === "files" ? Files : Terminal;
                return (
                  <li key={id} className="flex items-center gap-2 text-caption text-muted-foreground-1">
                    <Icon aria-hidden className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <span>{label}{since !== undefined && Number.isFinite(since) && <> for <Elapsed since={since} /></>}</span>
                  </li>
                );
              })}
            </ol>
          </CollapsibleContent>
        </Collapsible>
      )}
    </div>
  );
}
