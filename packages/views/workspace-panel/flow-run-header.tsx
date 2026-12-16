import * as React from "react";
import type { Flow, FlowStep } from "@ton618/core";
import { DotGridLoader, DurationRoll, cn, formatDuration } from "@ton618/ui";
import { FLOW_STATUS_LABEL, topoSteps } from "./flow-model";

/*
 * A run's header (TON-157, the owner's pick of four designs): the title, then a segmented bar
 * with one segment per step in its status color, the done count and the elapsed time. The quoted
 * request and the FL code live in the run hover. Less text, more shape.
 */

const MONO = "font-mono text-[11px] leading-4 tabular-nums";

/** Segment fill per step status: the same hues as the status glyphs. */
export const SEGMENT_BG: Record<FlowStep["status"], string> = {
  done: "bg-complete",
  in_review: "bg-success",
  in_progress: "bg-warning-fg",
  needs_you: "bg-destructive",
  todo: "bg-muted-foreground-3/35",
  cancelled: "bg-muted-foreground-3/20",
};

/** One thin segment per step, in plan order, colored by the step's status. */
export function RunSegments({ steps }: { steps: readonly FlowStep[] }): React.JSX.Element {
  const ordered = React.useMemo(() => topoSteps(steps), [steps]);
  return (
    <span data-slot="run-segments" className="flex h-1.5 w-full max-w-[168px] min-w-[72px] items-stretch gap-[2px]">
      {ordered.map((s) => (
        <span
          key={s.key}
          data-segment={s.key}
          data-status={s.status}
          title={`${s.title} · ${FLOW_STATUS_LABEL[s.status] ?? s.status}`}
          className={cn("flex-1 rounded-[1.5px]", SEGMENT_BG[s.status], s.status === "todo" && s.waiting && "opacity-60")}
        />
      ))}
    </span>
  );
}

export function RunHeader({
  flow,
  finished,
  live,
  ms,
  badge,
}: {
  flow: Flow;
  finished: boolean;
  /** A job of this run is being worked on right now: the loader beside the time. */
  live: boolean;
  ms: number;
  /** The needs-you count, beside the title. */
  badge?: React.ReactNode;
}): React.JSX.Element {
  const p = flow.progress;
  const done = p.done + (p.cancelled ?? 0);
  return (
    <div data-slot="run-header" className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 items-center gap-2">
        <span className={cn("min-w-0 truncate text-label font-medium", finished ? "text-muted-foreground-1" : "text-foreground")}>{flow.title}</span>
        {badge}
      </div>
      <div className="flex min-w-0 items-center gap-2.5">
        <RunSegments steps={flow.steps} />
        <span data-slot="run-done" className={cn(MONO, "shrink-0 text-muted-foreground-2")}>
          {done}/{p.total}
        </span>
        <span className="h-3 w-px shrink-0 bg-border-2" aria-hidden="true" />
        <span className={cn(MONO, "inline-flex shrink-0 items-center gap-1.5 text-muted-foreground-3")}>
          {live && <DotGridLoader size={9} label="Working" className="shrink-0 text-muted-foreground-2" />}
          {finished ? <span>{formatDuration(ms)}</span> : <DurationRoll ms={ms} />}
        </span>
      </div>
    </div>
  );
}
