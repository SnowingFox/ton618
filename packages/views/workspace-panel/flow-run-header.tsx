import * as React from "react";
import type { Flow } from "@ton618/core";
import { DotGridLoader, DurationRoll, cn, formatDuration } from "@ton618/ui";

/*
 * A run's header (TON-157/158): the title, then one plain progress bar filled to done/total, the
 * done count and the elapsed time. No per-step colors and no count badge: the run glyph on the
 * left already says when it needs the owner (「右上角的数字去掉，以及进度条改成单纯的进度条吧」).
 * The quoted request and the FL code live in the run hover.
 */

const MONO = "font-mono text-[11px] leading-4 tabular-nums";

/** One track filled to done/total, in one neutral color. */
export function RunProgress({ done, total }: { done: number; total: number }): React.JSX.Element {
  const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;
  return (
    <span
      data-slot="run-progress"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={total}
      aria-valuenow={done}
      aria-label={`${done} of ${total} steps done`}
      className="relative block h-1 w-full max-w-[168px] min-w-[72px] overflow-hidden rounded-full bg-secondary"
    >
      <span
        data-slot="run-progress-fill"
        className="absolute inset-y-0 left-0 rounded-full bg-foreground/45 transition-[width] duration-300 motion-reduce:transition-none"
        style={{ width: `${pct}%` }}
      />
    </span>
  );
}

export function RunHeader({
  flow,
  finished,
  live,
  ms,
}: {
  flow: Flow;
  finished: boolean;
  /** A job of this run is being worked on right now: the loader beside the time. */
  live: boolean;
  ms: number;
}): React.JSX.Element {
  const p = flow.progress;
  const done = p.done + (p.cancelled ?? 0);
  return (
    <div data-slot="run-header" className="flex min-w-0 flex-col gap-2 in-data-[slot=flows-overview]:gap-0.5">
      <span className={cn("min-w-0 truncate text-label font-medium", finished ? "text-muted-foreground-1" : "text-foreground")}>{flow.title}</span>
      <div className="flex min-w-0 items-center gap-2.5">
        <RunProgress done={done} total={p.total} />
        <span data-slot="run-done" className={cn(MONO, "shrink-0 text-muted-foreground-2")}>
          {done}/{p.total}
        </span>
        <span className="h-3 w-px shrink-0 bg-border-2" aria-hidden="true" />
        <span className={cn(MONO, "inline-flex shrink-0 items-center gap-1.5 text-muted-foreground-3")}>
          {live && <DotGridLoader size={9} label="Working" className="shrink-0 text-muted-foreground-2" />}
          {finished ? <span>{formatDuration(ms)}</span> : <DurationRoll ms={ms} />}
        </span>
        {/* TON-350: all finished, but a person reopened it, so only a person closes it. Quiet word. */}
        {!finished && flow.awaitingClose && (
          <span
            data-slot="run-awaiting-close"
            title="Every step is finished. You reopened this flow, so ton618 will not close it; close it when it is done."
            className="shrink-0 truncate text-caption text-muted-foreground-3"
          >
            ready to close
          </span>
        )}
      </div>
    </div>
  );
}
