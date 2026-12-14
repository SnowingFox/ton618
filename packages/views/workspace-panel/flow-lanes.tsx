import * as React from "react";
import { CornerDownRight, GitPullRequest, MessageSquare } from "lucide-react";
import type { FlowStep } from "@ton618/core";
import { DotGridLoader, DurationRoll, TextShimmer, cn } from "@ton618/ui";
import { useNow } from "../machines/use-live-ui";
import {
  FLOW_MAX_LANES,
  flowStatusMeta,
  layoutFlowLanes,
  stepElapsedMs,
  visibleLane,
  windowFlowRows,
  type FlowLaneRow,
} from "./flow-model";
import { IssueStatusIcon } from "./issue-primitives";

/* Geometry: every row is ROW_H tall; the node sits on the title line (NODE_Y). */
const ROW_H = 44;
const NODE_Y = 13;
const LANE_W = 14;
const GUTTER_PAD = 7;

function laneX(lane: number): number {
  return GUTTER_PAD + visibleLane(lane) * LANE_W;
}

export function gutterWidth(lanes: number): number {
  return GUTTER_PAD * 2 + (Math.min(lanes, FLOW_MAX_LANES) - 1) * LANE_W;
}

/* -------------------------------------------------------------------------- */
/* Node glyph                                                                 */
/* -------------------------------------------------------------------------- */

/** The step's status glyph: issue-style rings, the pixel loader while working. */
export function FlowStepGlyph({ step, size = 14 }: { step: FlowStep; size?: number }): React.JSX.Element {
  const status = step.status;
  // Re-key on status so the glyph cross-fades when the step moves on.
  const inner = (() => {
    switch (status) {
      case "working":
        return <DotGridLoader size={size - 2} label="Working" className="text-foreground/80" />;
      case "review":
        return <IssueStatusIcon status="in_review" size={size} />;
      case "needs_you":
        return <IssueStatusIcon status="needs_you" size={size} />;
      case "failed":
        return <FailedGlyph size={size} />;
      case "done":
        return <IssueStatusIcon status="done" size={size} />;
      case "skipped":
        return <IssueStatusIcon status="cancelled" size={size} />;
      case "blocked":
        return <BlockedGlyph size={size} />;
      case "ready":
        return <IssueStatusIcon status="todo" size={size} className="text-muted-foreground-1" />;
      default:
        return <IssueStatusIcon status="todo" size={size} className="text-muted-foreground-3" />;
    }
  })();
  return (
    <span
      key={status}
      data-status={status}
      className="ton-flow-glyph-in relative inline-flex shrink-0 items-center justify-center"
      style={{ width: size, height: size }}
    >
      {inner}
    </span>
  );
}

/** Failed: a red ring with a cross (the crew thread errored). */
function FailedGlyph({ size }: { size: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 14 14" fill="none" aria-hidden="true" className="shrink-0 text-destructive">
      <circle cx={7} cy={7} r={6} stroke="currentColor" strokeWidth={1.5} />
      <path d="M5 5 L9 9 M9 5 L5 9" stroke="currentColor" strokeWidth={1.5} strokeLinecap="round" />
    </svg>
  );
}

/** Blocked: an amber ring with a short bar (a pause, not an alarm). */
function BlockedGlyph({ size }: { size: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 14 14" fill="none" aria-hidden="true" className="shrink-0 text-warning-fg">
      <circle cx={7} cy={7} r={6} stroke="currentColor" strokeWidth={1.5} />
      <line x1={4.4} y1={7} x2={9.6} y2={7} stroke="currentColor" strokeWidth={1.6} strokeLinecap="round" />
    </svg>
  );
}

/* -------------------------------------------------------------------------- */
/* Gutter                                                                     */
/* -------------------------------------------------------------------------- */

/**
 * One row's slice of the lane graph. Rails run full height for lanes passing by; the step's
 * own lane enters from the top when it has a predecessor and leaves at the bottom when
 * something follows. Forks curve from the node into a new lane; joins curve in from above.
 */
function LaneGutter({
  row,
  lanes,
  liveLanes,
  attention,
}: {
  row: FlowLaneRow;
  lanes: number;
  /** Lanes whose rail leads into a working step (animated). */
  liveLanes: ReadonlySet<number>;
  attention: boolean;
}) {
  const w = gutterWidth(lanes);
  const x = laneX(row.lane);
  const hasIn = row.incoming.includes(row.lane) || row.step.after.length > 0;
  const hasOut = row.outgoing.includes(row.lane);
  const r = 6;
  const meta = flowStatusMeta(row.step.status);
  const railClass = "stroke-border-2";
  const liveInto = row.step.status === "working";
  return (
    <svg
      width={w}
      height={ROW_H}
      viewBox={`0 0 ${w} ${ROW_H}`}
      fill="none"
      aria-hidden="true"
      className="shrink-0 overflow-visible"
      data-slot="flow-gutter"
    >
      {/* Rails passing by (other open branches) */}
      {row.through.map((l) => (
        <line
          key={`t${l}`}
          x1={laneX(l)}
          y1={0}
          x2={laneX(l)}
          y2={ROW_H}
          strokeWidth={1}
          className={cn(railClass, liveLanes.has(l) && "ton-flow-rail-live stroke-foreground/30")}
        />
      ))}
      {/* Own lane: in from above, out below */}
      {hasIn && (
        <line
          x1={x}
          y1={0}
          x2={x}
          y2={NODE_Y - 7}
          strokeWidth={1}
          className={cn(railClass, liveInto && "ton-flow-rail-live stroke-foreground/35")}
        />
      )}
      {hasOut && <line x1={x} y1={NODE_Y + 7} x2={x} y2={ROW_H} strokeWidth={1} className={railClass} />}
      {/* Joins: a lane from the right bends into this node */}
      {row.joinFrom.map((l) => {
        const jx = laneX(l);
        if (jx === x) return null;
        return (
          <path
            key={`j${l}`}
            d={`M ${jx} 0 L ${jx} ${Math.max(0, NODE_Y - r - 2)} Q ${jx} ${NODE_Y} ${jx - r} ${NODE_Y} L ${x + 7} ${NODE_Y}`}
            strokeWidth={1}
            className={cn(railClass, liveInto && "ton-flow-rail-live stroke-foreground/35")}
          />
        );
      })}
      {/* Forks: from this node out to a new lane, then down */}
      {row.forkTo.map((l) => {
        const fx = laneX(l);
        if (fx === x) return null;
        return (
          <path
            key={`f${l}`}
            d={`M ${x + 7} ${NODE_Y} L ${fx - r} ${NODE_Y} Q ${fx} ${NODE_Y} ${fx} ${NODE_Y + r} L ${fx} ${ROW_H}`}
            strokeWidth={1}
            className={cn(railClass, liveLanes.has(l) && "ton-flow-rail-live stroke-foreground/30")}
          />
        );
      })}
      {/* Breathing halo behind a working node, two soft rings when it needs you */}
      {meta.live && <circle cx={x} cy={NODE_Y} r={8.5} className="ton-flow-halo fill-foreground/15" />}
      {attention && row.step.status === "needs_you" && (
        <circle cx={x} cy={NODE_Y} r={7} className="ton-flow-attention stroke-destructive/60" strokeWidth={1} />
      )}
    </svg>
  );
}

/* -------------------------------------------------------------------------- */
/* Row                                                                        */
/* -------------------------------------------------------------------------- */

export interface FlowStepActions {
  onOpenStep?: (step: FlowStep) => void;
  /** Hover action; `anchor` is the button, for a popover. */
  onMessageStep?: (step: FlowStep, anchor: HTMLElement) => void;
}

function StepMeta({ step }: { step: FlowStep }) {
  const parts: React.ReactNode[] = [];
  if (step.thread) {
    parts.push(
      <span key="th" className="inline-flex min-w-0 shrink items-center gap-1" title={step.thread.title}>
        <MessageSquare aria-hidden="true" strokeWidth={1.75} className="size-3 shrink-0 text-muted-foreground-3" />
        <span className="shrink-0 font-mono text-[11px] tabular-nums text-muted-foreground-2">{step.thread.code}</span>
        {step.thread.archived && <span className="text-muted-foreground-3">archived</span>}
      </span>,
    );
  }
  if (step.issue) {
    const sub = step.issue.subIssueCount ? ` ${step.issue.subIssueDoneCount ?? 0}/${step.issue.subIssueCount}` : "";
    parts.push(
      <span key="iss" className="inline-flex shrink-0 items-center gap-1" title={step.issue.title}>
        <IssueStatusIcon status={step.issue.needsYou ? "needs_you" : step.issue.status} size={11} />
        <span className="font-mono text-[11px] tabular-nums text-muted-foreground-2">
          {step.issue.code}
          {sub && <span className="text-muted-foreground-3">{sub}</span>}
        </span>
      </span>,
    );
  }
  const pr = step.prs?.[0];
  if (pr) {
    parts.push(
      <span key="pr" className="inline-flex shrink-0 items-center gap-0.5 tabular-nums text-muted-foreground-2">
        <GitPullRequest aria-hidden="true" className="size-3 text-success" />
        {pr.number ? `#${pr.number}` : "PR"}
      </span>,
    );
  }
  const note = step.note?.trim();
  const waitingOn = step.status === "waiting" && step.after.length > 0 ? `after ${step.after.join(", ")}` : "";
  const tail = note || waitingOn;
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
      {parts.map((p, i) => (
        <React.Fragment key={i}>
          {i > 0 && <span aria-hidden="true" className="text-muted-foreground-3">·</span>}
          {p}
        </React.Fragment>
      ))}
      {tail && (
        <>
          {parts.length > 0 && <span aria-hidden="true" className="text-muted-foreground-3">·</span>}
          <span className="min-w-0 truncate" title={tail}>
            {step.status === "working" && note ? <TextShimmer tone="tertiary">{note}</TextShimmer> : tail}
          </span>
        </>
      )}
    </span>
  );
}

function StepTrailing({ step, now }: { step: FlowStep; now: number }) {
  const meta = flowStatusMeta(step.status);
  if (step.status === "working") {
    const ms = stepElapsedMs(step, now);
    return ms > 0 ? (
      <DurationRoll ms={ms} align="end" className="text-micro text-muted-foreground-2" />
    ) : (
      <span className="text-micro text-muted-foreground-2">{meta.label}</span>
    );
  }
  if (step.status === "waiting" || step.status === "todo") return null;
  return <span className={cn("text-micro", step.status === "ready" ? "text-muted-foreground-2" : meta.tone)}>{meta.label}</span>;
}

function FlowLaneStepRow({
  row,
  lanes,
  liveLanes,
  now,
  actions,
  fresh,
}: {
  row: FlowLaneRow;
  lanes: number;
  liveLanes: ReadonlySet<number>;
  now: number;
  actions: FlowStepActions;
  fresh: boolean;
}) {
  const step = row.step;
  const meta = flowStatusMeta(step.status);
  const x = laneX(row.lane);
  const clickable = Boolean(actions.onOpenStep && (step.thread || step.issue));
  return (
    <div
      data-slot="flow-step-row"
      data-step={step.key}
      data-status={step.status}
      className={cn("group/step relative flex items-stretch", fresh && "ton-row-enter")}
      style={{ height: ROW_H }}
    >
      <div className="relative shrink-0">
        <LaneGutter row={row} lanes={lanes} liveLanes={liveLanes} attention={meta.attention} />
        <span className="absolute" style={{ left: x - 7, top: NODE_Y - 7 }}>
          <FlowStepGlyph step={step} />
        </span>
      </div>
      <div
        role={clickable ? "button" : undefined}
        tabIndex={clickable ? 0 : undefined}
        onClick={clickable ? () => actions.onOpenStep?.(step) : undefined}
        onKeyDown={
          clickable
            ? (e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  actions.onOpenStep?.(step);
                }
              }
            : undefined
        }
        className={cn(
          "flex min-w-0 flex-1 flex-col gap-0.5 rounded-md py-1 pr-1.5 pl-1 outline-none transition-colors",
          clickable && "cursor-pointer hover:bg-secondary/50 focus-visible:bg-secondary/50",
          meta.dim && "opacity-60",
        )}
      >
        <span className="flex min-w-0 items-center gap-2">
          <span
            className={cn(
              "min-w-0 flex-1 truncate text-label",
              meta.attention ? "font-semibold text-foreground" : step.status === "working" ? "font-medium text-foreground" : "text-foreground/90",
              step.status === "skipped" && "line-through decoration-muted-foreground-3/60",
            )}
            title={step.title}
          >
            {step.title}
          </span>
          <span className="flex h-[18px] shrink-0 items-center gap-1">
            {actions.onMessageStep && step.status !== "done" && step.status !== "skipped" && (
              <button
                type="button"
                aria-label={step.thread ? `Message ${step.thread.code ?? "crew"}` : "Ask the captain about this step"}
                title={step.thread ? `Message ${step.thread.code ?? "crew"}` : "Ask the captain"}
                onClick={(e) => {
                  e.stopPropagation();
                  actions.onMessageStep?.(step, e.currentTarget);
                }}
                className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-0 transition-opacity outline-none group-hover/step:opacity-100 hover:bg-card-hover hover:text-foreground focus-visible:opacity-100"
              >
                <CornerDownRight className="size-3" />
              </button>
            )}
            <StepTrailing step={step} now={now} />
          </span>
        </span>
        <StepMeta step={step} />
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Graph                                                                      */
/* -------------------------------------------------------------------------- */

export interface FlowLanesProps extends FlowStepActions {
  steps: readonly FlowStep[];
  /** Fold long flows to the rows around live work (collapsed cards). */
  windowed?: boolean;
  className?: string;
}

/** The lane graph: one fixed-height row per step, rails in a narrow left gutter. */
export function FlowLanes({ steps, windowed = false, className, ...actions }: FlowLanesProps): React.JSX.Element {
  const layout = React.useMemo(() => layoutFlowLanes(steps), [steps]);
  const anyWorking = steps.some((s) => s.status === "working");
  const now = useNow(1000, anyWorking);
  const [expandedGaps, setExpandedGaps] = React.useState<Set<number>>(() => new Set());

  // Rails that lead into a working step pulse: the lane of each working row and the lanes
  // that join into it.
  const liveLanes = React.useMemo(() => {
    const set = new Set<number>();
    for (const row of layout.rows) {
      if (row.step.status !== "working") continue;
      set.add(row.lane);
      for (const l of row.joinFrom) set.add(l);
    }
    return set;
  }, [layout]);

  // Steps that appeared since the last render rise in; first paint never animates.
  const seen = React.useRef<Set<string> | null>(null);
  const fresh = React.useMemo(() => {
    const prev = seen.current;
    const out = new Set<string>();
    if (prev) for (const s of steps) if (!prev.has(s.key)) out.add(s.key);
    return out;
  }, [steps]);
  React.useEffect(() => {
    seen.current = new Set(steps.map((s) => s.key));
  }, [steps]);

  const slots = React.useMemo(
    () => (windowed ? windowFlowRows(layout.rows) : layout.rows.map((row) => ({ kind: "row" as const, row }))),
    [windowed, layout],
  );
  const overflow = layout.lanes > FLOW_MAX_LANES ? layout.lanes - FLOW_MAX_LANES : 0;

  return (
    <div data-slot="flow-lanes" className={cn("flex flex-col", className)}>
      {slots.map((slot, i) => {
        if (slot.kind === "row") {
          return (
            <FlowLaneStepRow
              key={slot.row.step.key}
              row={slot.row}
              lanes={layout.lanes}
              liveLanes={liveLanes}
              now={now}
              actions={actions}
              fresh={fresh.has(slot.row.step.key)}
            />
          );
        }
        if (expandedGaps.has(slot.from)) {
          return layout.rows.slice(slot.from, slot.from + slot.hidden).map((row) => (
            <FlowLaneStepRow
              key={row.step.key}
              row={row}
              lanes={layout.lanes}
              liveLanes={liveLanes}
              now={now}
              actions={actions}
              fresh
            />
          ));
        }
        return (
          <FlowGapRow
            key={`gap-${slot.from}-${i}`}
            hidden={slot.hidden}
            lanes={layout.lanes}
            rows={layout.rows.slice(slot.from, slot.from + slot.hidden)}
            onExpand={() => setExpandedGaps((prev) => new Set(prev).add(slot.from))}
          />
        );
      })}
      {overflow > 0 && (
        <p className="pl-1.5 pt-0.5 text-micro text-muted-foreground-3 tabular-nums">
          {overflow} more parallel {overflow === 1 ? "branch" : "branches"} folded into the last lane
        </p>
      )}
    </div>
  );
}

/** "n more steps" between kept rows; rails keep running through it. */
function FlowGapRow({
  hidden,
  lanes,
  rows,
  onExpand,
}: {
  hidden: number;
  lanes: number;
  rows: readonly FlowLaneRow[];
  onExpand: () => void;
}) {
  const w = gutterWidth(lanes);
  const open = new Set<number>();
  for (const r of rows) {
    r.through.forEach((l) => open.add(visibleLane(l)));
    open.add(visibleLane(r.lane));
  }
  const done = rows.filter((r) => r.step.status === "done" || r.step.status === "skipped").length;
  return (
    <div className="flex items-stretch" style={{ height: 26 }}>
      <svg width={w} height={26} viewBox={`0 0 ${w} 26`} fill="none" aria-hidden="true" className="shrink-0">
        {[...open].map((l) => (
          <line key={l} x1={laneX(l)} y1={0} x2={laneX(l)} y2={26} strokeWidth={1} strokeDasharray="1 3" className="stroke-border-2" />
        ))}
      </svg>
      <button
        type="button"
        onClick={onExpand}
        className="my-auto ml-1 w-fit cursor-pointer rounded-md px-1.5 py-0.5 text-micro text-muted-foreground-2 tabular-nums transition-colors hover:bg-secondary hover:text-foreground"
      >
        {hidden} more {hidden === 1 ? "step" : "steps"}
        {done > 0 && <span className="text-muted-foreground-3"> · {done} done</span>}
      </button>
    </div>
  );
}
