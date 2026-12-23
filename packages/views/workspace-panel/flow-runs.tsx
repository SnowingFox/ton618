import * as React from "react";
import {
  DndContext,
  DragOverlay,
  MeasuringStrategy,
  PointerSensor,
  closestCenter,
  pointerWithin,
  useDraggable,
  useDroppable,
  useSensor,
  useSensors,
  type CollisionDetection,
  type DragEndEvent,
  type DragMoveEvent,
  type DragStartEvent,
} from "@dnd-kit/core";
import { SortableContext, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { ArrowUpDown, GripVertical, Plus, Split, X } from "lucide-react";
import {
  useDecideFlowProposal,
  useProposeFlowChange,
  type Flow,
  type FlowProposal,
  type FlowStep,
  type PullRequestInfo,
} from "@ton618/core";
import { Pressable, DotGridLoader, DurationRoll, PreviewCard, PreviewCardContent, PreviewCardTrigger, cn, toast } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { IssueStatusGlyph } from "../entities";
import { useNow } from "../machines/use-live-ui";
import {
  flowElapsedMs,
  isChecklistFlow,
  isStepFinished,
  quietGlyphClass,
  layoutRun,
  stageMoveAfter,
  stepElapsedMs,
  stepIdleLabel,
  stepIdleTitle,
  stepRef,
  withRunGhosts,
  type RunCell,
  type RunGhost,
  type RunLayout,
} from "./flow-model";
import { FlowHoverBody, StepHoverBody } from "./flow-hover";
import { FlowChecklist } from "./flow-checklist";
import { RunHeader } from "./flow-run-header";
import { useWorkingSteps } from "./flow-live";
import type { IssueTabRef } from "./workspace-panel-store";

const META = "font-mono text-[11px] leading-4 tabular-nums text-muted-foreground-2";

/* -------------------------------------------------------------------------- */
/* Geometry                                                                   */
/* -------------------------------------------------------------------------- */

export interface Geo {
  nodeW: number;
  nodeH: number;
  colGap: number;
  rowGap: number;
  padX: number;
  padY: number;
  /** Per-stage width: finished stages fold to a glyph when the run would not fit. */
  stageW: number[];
  /**
   * Two-line jobs (TON-157): a one-line title over a meta line (the loader and the running time
   * while the crew works, else the step's ref or note). Runs with nothing to say under any title
   * keep one-line jobs.
   */
  tall: boolean;
}

const pitchOf = (g: Geo) => g.nodeH + g.rowGap;
const colX = (g: Geo, stage: number) => g.padX + g.stageW.slice(0, stage).reduce((x, w) => x + w + g.colGap, 0);
const colW = (g: Geo, stage: number) => g.stageW[stage] ?? g.nodeW;
const rowY = (g: Geo, pos: number) => g.padY + pos * pitchOf(g);
const FOLDED_W = 30;
/** One-line job height; tall jobs fit the title line and the meta line, nothing more (TON-157). */
const NODE_H = 30;
const TALL_NODE_H = 40;
/**
 * Jobs never stretch to fill a wide column: the owner wants a dense graph, not airy cards
 * (TON-157; TON-151's cards were up to 216×60). Short titles stay whole at 152px; longer ones
 * truncate and the hover has the rest.
 */
const NODE_MIN_W = 112;
const NODE_MAX_W = 152;

/**
 * Fit the run's stages into the width available. Jobs stay readable (≥112px) and never grow
 * past 152px; when that is still too wide, stages whose jobs are all finished fold to a square
 * glyph so the live part of the plan keeps its room. Beyond that the run scrolls sideways.
 */
export function fitGeo(avail: number, layout: RunLayout, tall: boolean): Geo {
  const g = { nodeH: tall ? TALL_NODE_H : NODE_H, rowGap: 6, colGap: 16, padX: 4, padY: 4, minW: NODE_MIN_W, maxW: NODE_MAX_W };
  const n = Math.max(1, layout.stageCount);
  const room = avail - 2 * g.padX - (n - 1) * g.colGap;
  let nodeW = Math.max(g.minW, Math.min(g.maxW, Math.floor(room / n)));
  let stageW = Array.from({ length: n }, () => nodeW);
  if (room < n * g.minW) {
    const done = layout.cols.map((col) => col.length > 0 && col.every((c) => c.kind !== "job" || (c.step && isStepFinished(c.step))) && col.some((c) => c.kind === "job"));
    const folded = done.filter(Boolean).length;
    if (folded > 0 && folded < n) {
      nodeW = Math.max(g.minW, Math.min(g.maxW, Math.floor((room - folded * FOLDED_W) / (n - folded))));
      stageW = done.map((d) => (d ? FOLDED_W : nodeW));
    }
  }
  return { nodeW, nodeH: g.nodeH, colGap: g.colGap, rowGap: g.rowGap, padX: g.padX, padY: g.padY, stageW, tall };
}

/** One connector hop: out of a node, a rounded elbow in the channel, into the next node. */
function hop(x1: number, y1: number, x2: number, y2: number): string {
  if (Math.abs(y2 - y1) < 0.5) return ` H ${x2}`;
  const mx = (x1 + x2) / 2;
  const dir = y2 > y1 ? 1 : -1;
  const r = Math.min(7, Math.abs(y2 - y1) / 2, (x2 - x1) / 2);
  return ` H ${mx - r} Q ${mx} ${y1} ${mx} ${y1 + dir * r} V ${y2 - dir * r} Q ${mx} ${y2} ${mx + r} ${y2} H ${x2}`;
}

export function useWidth<T extends HTMLElement>(): [(el: T | null) => void, number] {
  const [el, setEl] = React.useState<T | null>(null);
  const [width, setWidth] = React.useState(0);
  React.useLayoutEffect(() => {
    if (!el) return;
    const measure = () => setWidth(el.clientWidth);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return [setEl, width];
}

/* -------------------------------------------------------------------------- */
/* Job card                                                                   */
/* -------------------------------------------------------------------------- */

/**
 * The shared pixel loader (TON-138) beside a working job's running time (TON-151): small and
 * muted, under the title, so the status glyph keeps saying "in progress".
 */
function WorkingMark() {
  return <DotGridLoader size={9} label="Working" className="shrink-0 text-muted-foreground-2" />;
}

/** One job of the pipeline (exported for tests). */
export function JobCard({
  step,
  geo,
  now,
  working,
  selected = false,
  overlay = false,
  folded = false,
}: {
  step: FlowStep;
  geo: Geo;
  now: number;
  /** In progress with its crew thread working right now: the loader and a ticking time. */
  working: boolean;
  selected?: boolean;
  overlay?: boolean;
  /** A finished stage folded to its glyph; the hover tells the rest. */
  folded?: boolean;
}) {
  if (folded) {
    return (
      <div
        aria-label={step.title}
        className={cn(
          "flex h-full w-full items-center justify-center rounded-md border-[0.5px] bg-card",
          selected ? "border-foreground/45 ring-[3px] ring-foreground/[0.08]" : "border-border-2",
        )}
      >
        <IssueStatusGlyph status={step.status} size={13} className={quietGlyphClass(step.status)} />
      </div>
    );
  }
  const waiting = step.status === "todo" && !!step.waiting;
  const finished = isStepFinished(step);
  const tone = waiting ? "text-muted-foreground-2" : finished ? "text-muted-foreground-1" : "text-foreground";
  const ms = working && step.startedAt ? stepElapsedMs(step, now) : 0;
  const ref = stepRef(step);
  // Needs-you jobs stand out by weight, not saturated red (owner rule).
  const border =
    step.status === "needs_you"
      ? selected
        ? "border-foreground/55 ring-[3px] ring-foreground/[0.08]"
        : "border-foreground/35"
      : selected
        ? "border-foreground/45 ring-[3px] ring-foreground/[0.08]"
        : "border-border-2";
  const glyph = (
    <span key={step.status} className={cn("inline-flex shrink-0", waiting && "opacity-60")}>
      <IssueStatusGlyph status={step.status} size={13} className={quietGlyphClass(step.status)} />
    </span>
  );
  // The title is always one line (TON-157); the full title is in the hover.
  const title = (
    <span data-slot="job-title" className={cn("min-w-0 flex-1 truncate leading-4", geo.tall ? "text-[12.5px]" : "text-caption", geo.tall && !finished && !waiting && "font-medium", tone)}>
      {step.title}
    </span>
  );
  if (!geo.tall) {
    return (
      <div
        data-working={working || undefined}
        className={cn(
          "relative flex h-full w-full items-center gap-2 overflow-hidden rounded-md border-[0.5px] bg-card pl-2 pr-2.5",
          border,
          overlay && "border-foreground/40",
        )}
      >
        {glyph}
        {title}
        {working && (
          <span className={cn(META, "inline-flex shrink-0 items-center gap-1.5")}>
            <WorkingMark />
          </span>
        )}
      </div>
    );
  }
  // Two short lines (TON-157): the glyph and the title on one line; under it, muted and small,
  // the loader with the running time while the crew works, else the step's ref and note, then a
  // quiet "idle 14h" when nothing moved on it for a while (TON-205) or "ready" on a gate step
  // whose predecessors are all finished (TON-350).
  const note = step.note?.replace(/\s+/g, " ").trim() ?? "";
  const idle = stepIdleLabel(step, now, working);
  return (
    <div
      data-working={working || undefined}
      className={cn(
        "relative flex h-full w-full flex-col justify-center overflow-hidden rounded-md border-[0.5px] bg-card px-2",
        border,
        overlay && "border-foreground/40",
      )}
    >
      <span className="flex min-w-0 items-center gap-1.5">
        {glyph}
        {title}
      </span>
      {(working || ref || note || idle) && (
        <span data-slot="job-meta" className={cn(META, "flex min-w-0 items-center gap-1.5 pl-[19px]", (finished || waiting) && "text-muted-foreground-3")}>
          {working ? (
            <>
              <WorkingMark />
              {ms > 0 ? <DurationRoll ms={ms} /> : ref && <span className="min-w-0 truncate">{ref}</span>}
            </>
          ) : (
            <>
              {ref && <span className="shrink-0">{ref}</span>}
              {/* A note is prose: the sans face reads better (CJK especially) than the mono refs. */}
              {note && <span className="min-w-0 truncate font-sans text-[11px]">{note}</span>}
              {idle && (
                <span data-slot="job-idle" title={stepIdleTitle(step)} className="shrink-0 text-muted-foreground-3">
                  {idle}
                </span>
              )}
            </>
          )}
        </span>
      )}
    </div>
  );
}

function GhostCard({ ghost, captain, tall }: { ghost: RunGhost; captain: string; tall: boolean }) {
  return (
    <div
      title={ghost.live ? "Drop to propose" : `Proposed · ${captain} applies`}
      className={cn(
        "flex h-full w-full items-center gap-2 overflow-hidden rounded-md border border-dashed",
        tall ? "px-2" : "px-3",
        ghost.live ? "border-foreground/45 bg-foreground/[0.03]" : "border-foreground/25",
      )}
    >
      <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-1">{ghost.title}</span>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Drag a job to another stage → a proposal for the captain                   */
/* -------------------------------------------------------------------------- */

interface GraphHandle {
  el: HTMLElement | null;
  base: RunLayout;
  geo: Geo;
  flow: Flow;
  working: ReadonlySet<string>;
}

interface ActiveJob {
  flowId: string;
  step: FlowStep;
  geo: Geo;
  working: boolean;
}

const jobId = (flowId: string, key: string) => `job:${flowId}:${key}`;
const colId = (flowId: string, stage: number) => `col:${flowId}:${stage}`;

function parseId(id: string | number | undefined): { kind: string; flowId: string; rest: string } | null {
  if (id === undefined) return null;
  const s = String(id);
  const a = s.indexOf(":");
  const b = s.indexOf(":", a + 1);
  if (a < 0 || b < 0) return null;
  return { kind: s.slice(0, a), flowId: s.slice(a + 1, b), rest: s.slice(b + 1) };
}

function describeMove(base: RunLayout, key: string, stage: number): string {
  const self = base.cells.get(key)!;
  const title = self.step?.title ?? key;
  const alongside = (base.cols[stage] ?? []).find((c) => c.kind === "job" && c.id !== key)?.step?.title;
  return alongside ? `Run “${title}” alongside “${alongside}”` : `Move “${title}” to stage ${stage + 1}`;
}

function usePlanDnd() {
  const registry = React.useRef(new Map<string, GraphHandle>());
  const origin = React.useRef<{ x: number; y: number }>({ x: 0, y: 0 });
  const [active, setActive] = React.useState<ActiveJob | null>(null);
  const [live, setLive] = React.useState<{ flowId: string; ghost: RunGhost } | null>(null);
  const [overStage, setOverStage] = React.useState<number | null>(null);
  const propose = useProposeFlowChange();

  const register = React.useCallback((flowId: string, handle: GraphHandle | null) => {
    if (handle) registry.current.set(flowId, handle);
    else registry.current.delete(flowId);
  }, []);

  const onDragStart = (e: DragStartEvent) => {
    const id = parseId(e.active.id);
    if (!id || id.kind !== "job") return;
    const h = registry.current.get(id.flowId);
    const step = h?.base.cells.get(id.rest)?.step;
    if (!h || !step) return;
    const pe = e.activatorEvent as PointerEvent;
    origin.current = { x: pe.clientX ?? 0, y: pe.clientY ?? 0 };
    setActive({ flowId: id.flowId, step, geo: h.geo, working: h.working.has(step.key) });
  };

  const onDragMove = (e: DragMoveEvent) => {
    const id = parseId(e.active.id);
    if (!id || id.kind !== "job") return;
    const over = parseId(e.over?.id);
    const h = registry.current.get(id.flowId);
    if (!h || !h.el || !over || over.kind !== "col" || over.flowId !== id.flowId) {
      setOverStage(null);
      setLive(null);
      return;
    }
    const stage = Number(over.rest);
    const rect = h.el.getBoundingClientRect();
    const y = origin.current.y + e.delta.y - rect.top;
    const jobs = (h.base.cols[stage] ?? []).filter((c) => c.kind === "job" && c.id !== id.rest);
    const index = jobs.filter((c) => rowY(h.geo, c.pos) + h.geo.nodeH / 2 < y).length;
    const self = h.base.cells.get(id.rest)!;
    setOverStage(stage);
    if (stage === self.stage || stageMoveAfter(h.flow.steps, h.base, id.rest, stage) === null) {
      setLive(null);
      return;
    }
    setLive((prev) =>
      prev && prev.flowId === id.flowId && prev.ghost.stage === stage && prev.ghost.index === index
        ? prev
        : { flowId: id.flowId, ghost: { key: id.rest, stage, index, title: self.step?.title ?? id.rest, live: true } },
    );
  };

  const finish = (commit: boolean) => {
    if (commit && live) {
      const h = registry.current.get(live.flowId);
      const after = h ? stageMoveAfter(h.flow.steps, h.base, live.ghost.key, live.ghost.stage) : null;
      if (h && after) {
        propose.mutate(
          {
            id: h.flow.id,
            input: {
              kind: "reorder",
              summary: describeMove(h.base, live.ghost.key, live.ghost.stage),
              stepKey: live.ghost.key,
              spec: { steps: [{ key: live.ghost.key, after }] },
            },
          },
          {
            onSuccess: () => toast.success("Proposed to the captain"),
            onError: (err) => toast.error(err.message || "Could not propose the change"),
          },
        );
      }
    }
    setActive(null);
    setLive(null);
    setOverStage(null);
  };

  return {
    register,
    active,
    overStage,
    liveGhost: (flowId: string): RunGhost[] => (live?.flowId === flowId ? [live.ghost] : []),
    onDragStart,
    onDragMove,
    onDragEnd: () => finish(true),
    onDragCancel: () => finish(false),
  };
}

type PlanDnd = ReturnType<typeof usePlanDnd>;

/* -------------------------------------------------------------------------- */
/* Pipeline graph                                                             */
/* -------------------------------------------------------------------------- */

function StageDrop({ flowId, stage, geo, height, show, over }: { flowId: string; stage: number; geo: Geo; height: number; show: boolean; over: boolean }) {
  const { setNodeRef } = useDroppable({ id: colId(flowId, stage) });
  const inset = Math.min(10, geo.colGap / 2 - 2);
  return (
    <div
      ref={setNodeRef}
      aria-hidden="true"
      className={cn(
        "absolute rounded-lg transition-colors duration-150 motion-reduce:transition-none",
        show ? (over ? "bg-foreground/[0.045]" : "bg-foreground/[0.015]") : "bg-transparent",
      )}
      style={{ left: colX(geo, stage) - inset, width: colW(geo, stage) + inset * 2, top: 0, height }}
    />
  );
}

function JobNode({
  flow,
  step,
  geo,
  x,
  y,
  now,
  working,
  selected,
  proposed,
  onSelect,
  prIndex,
  onOpenThread,
  onOpenIssue,
  draggable,
  w,
}: {
  flow: Flow;
  step: FlowStep;
  geo: Geo;
  x: number;
  y: number;
  w: number;
  now: number;
  working: boolean;
  selected: boolean;
  proposed: boolean;
  onSelect: (key: string) => void;
  prIndex: Map<string, PullRequestInfo>;
  onOpenThread?: (threadId: string) => void;
  onOpenIssue?: (issue: IssueTabRef) => void;
  draggable: boolean;
}) {
  const drag = useDraggable({ id: jobId(flow.id, step.key), disabled: !draggable || isStepFinished(step) });
  const [open, setOpen] = React.useState(false);
  return (
    <div
      className="absolute"
      style={{ left: x, top: y, width: w, height: geo.nodeH }}
      data-step={step.key}
      data-status={step.status}
      data-working={working || undefined}
    >
      <PreviewCard open={open && !drag.isDragging} onOpenChange={setOpen}>
        <PreviewCardTrigger
          delay={320}
          closeDelay={140}
          render={
            <div
              ref={drag.setNodeRef}
              {...drag.attributes}
              {...drag.listeners}
              role="button"
              tabIndex={0}
              data-flow-node=""
              aria-pressed={selected}
              onClick={() => onSelect(step.key)}
              onKeyDown={(e) => {
                if (e.key === "Enter") onSelect(step.key);
                drag.listeners?.onKeyDown?.(e);
              }}
              className={cn(
                "size-full rounded-md outline-none transition-opacity duration-200 focus-visible:ring-2 focus-visible:ring-ring/40",
                draggable && !isStepFinished(step) ? "cursor-grab active:cursor-grabbing" : "cursor-pointer",
                step.status === "todo" && step.waiting && "opacity-70",
                (drag.isDragging || proposed) && "opacity-35",
              )}
            />
          }
        >
          <JobCard step={step} geo={geo} now={now} working={working} selected={selected} folded={w < geo.nodeW} />
        </PreviewCardTrigger>
        <PreviewCardContent side="bottom" align="start" sideOffset={6} className="w-[320px] overflow-hidden p-0">
          <StepHoverBody
            flow={flow}
            step={step}
            working={working}
            prIndex={prIndex}
            onNavigateThread={
              onOpenThread
                ? (id) => {
                    setOpen(false);
                    onOpenThread(id);
                  }
                : undefined
            }
            onOpenIssue={
              onOpenIssue
                ? (issue) => {
                    setOpen(false);
                    onOpenIssue(issue);
                  }
                : undefined
            }
          />
        </PreviewCardContent>
      </PreviewCard>
    </div>
  );
}

function PipelineGraph({
  flow,
  base,
  layout,
  geo,
  now,
  working,
  selectedKey,
  onSelect,
  dnd,
  captain,
  prIndex,
  onOpenThread,
  onOpenIssue,
}: {
  flow: Flow;
  base: RunLayout;
  layout: RunLayout;
  geo: Geo;
  now: number;
  /** Keys of the steps being worked on right now. */
  working: ReadonlySet<string>;
  selectedKey?: string;
  onSelect: (key: string) => void;
  dnd: PlanDnd;
  captain: string;
  prIndex: Map<string, PullRequestInfo>;
  onOpenThread?: (threadId: string) => void;
  onOpenIssue?: (issue: IssueTabRef) => void;
}) {
  const ref = React.useRef<HTMLDivElement | null>(null);
  const { register } = dnd;
  React.useLayoutEffect(() => {
    register(flow.id, { el: ref.current, base, geo, flow, working });
  });
  React.useEffect(() => () => register(flow.id, null), [flow.id, register]);

  const width = colX(geo, layout.stageCount - 1) + colW(geo, layout.stageCount - 1) + geo.padX;
  const height = geo.padY * 2 + layout.rows * geo.nodeH + (layout.rows - 1) * geo.rowGap;
  const dragging = dnd.active?.flowId === flow.id;
  const proposedKeys = new Set((flow.proposals ?? []).map((p) => p.stepKey).filter((k): k is string => Boolean(k)));
  const cy = (c: RunCell) => rowY(geo, c.pos) + geo.nodeH / 2;
  const moving = dragging && dnd.active ? dnd.active.step.key : undefined;

  const paths: { id: string; d: string; moving: boolean; live: boolean }[] = [];
  const ports: { x: number; y: number; id: string }[] = [];
  const seen = new Set<string>();
  const addPort = (x: number, y: number) => {
    const id = `${Math.round(x)}:${Math.round(y)}`;
    if (seen.has(id)) return;
    seen.add(id);
    ports.push({ x, y, id });
  };
  for (const chain of layout.chains) {
    const first = layout.cells.get(chain.ids[0]!);
    if (!first) continue;
    let px = colX(geo, first.stage) + colW(geo, first.stage);
    let py = cy(first);
    addPort(px, py);
    let d = `M ${px} ${py}`;
    for (let i = 1; i < chain.ids.length; i++) {
      const c = layout.cells.get(chain.ids[i]!);
      if (!c) break;
      const x = colX(geo, c.stage);
      const y = cy(c);
      d += hop(px, py, x, y);
      if (c.kind === "pass") {
        d += ` H ${x + colW(geo, c.stage)}`;
        px = x + colW(geo, c.stage);
      } else {
        addPort(x, y);
        px = x;
      }
      py = y;
    }
    const to = layout.cells.get(chain.to)?.step;
    paths.push({
      id: chain.id,
      d,
      moving: moving === chain.from || moving === chain.to || proposedKeys.has(chain.from) || proposedKeys.has(chain.to),
      live: Boolean(to && working.has(to.key)),
    });
  }

  return (
    <div ref={ref} className="relative shrink-0 select-none" style={{ width, height }} data-slot="pipeline-graph">
      {Array.from({ length: layout.stageCount }, (_, k) => (
        <StageDrop key={k} flowId={flow.id} stage={k} geo={geo} height={height} show={dragging} over={dragging && dnd.overStage === k} />
      ))}
      <svg width={width} height={height} className="pointer-events-none absolute inset-0 overflow-visible" aria-hidden="true" fill="none">
        {paths.map((p) => (
          <path
            key={p.id}
            d={p.d}
            className={cn(
              "transition-[d,opacity] duration-200 motion-reduce:transition-none",
              p.moving ? "stroke-muted-foreground-3/40" : p.live ? "ton-flow-rail-live stroke-muted-foreground-2/70" : "stroke-muted-foreground-3/55",
            )}
            strokeDasharray={p.moving ? "3 3" : undefined}
            strokeWidth={1}
            strokeLinejoin="round"
            style={{ d: `path("${p.d}")` } as React.CSSProperties}
          />
        ))}
      </svg>
      {[...layout.cells.values()].map((c) => {
        const x = colX(geo, c.stage);
        const y = rowY(geo, c.pos);
        if (c.kind === "job" && c.step) {
          return (
            <JobNode
              key={c.id}
              flow={flow}
              step={c.step}
              geo={geo}
              x={x}
              y={y}
              now={now}
              working={working.has(c.step.key)}
              selected={selectedKey === c.step.key}
              proposed={proposedKeys.has(c.step.key)}
              onSelect={onSelect}
              prIndex={prIndex}
              onOpenThread={onOpenThread}
              onOpenIssue={onOpenIssue}
              draggable={flow.state === "active"}
              w={colW(geo, c.stage)}
            />
          );
        }
        if (c.kind === "ghost" && c.ghost) {
          return (
            <div key={c.id} className="pointer-events-none absolute" style={{ left: x, top: y, width: colW(geo, c.stage), height: geo.nodeH }}>
              <GhostCard ghost={c.ghost} captain={captain} tall={geo.tall} />
            </div>
          );
        }
        return null;
      })}
      <svg width={width} height={height} className="pointer-events-none absolute inset-0 overflow-visible" aria-hidden="true">
        {ports.map((p) => (
          <circle key={p.id} cx={p.x} cy={p.y} r={2} className="fill-card stroke-muted-foreground-3/70" strokeWidth={1} />
        ))}
      </svg>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Proposals (crew propose, the captain applies)                              */
/* -------------------------------------------------------------------------- */

const KIND_ICON: Record<string, React.ComponentType<{ className?: string }>> = {
  split_step: Split,
  add_step: Plus,
  reorder: ArrowUpDown,
  drop_step: X,
};

function ProposalRow({ flow, proposal }: { flow: Flow; proposal: FlowProposal }) {
  const decide = useDecideFlowProposal();
  const Icon = KIND_ICON[proposal.kind] ?? ArrowUpDown;
  const act = (accept: boolean) =>
    decide.mutate({ id: flow.id, proposalId: proposal.id, accept }, { onError: (err) => toast.error(err.message || "Could not update the proposal") });
  return (
    <li className="flex max-w-full items-center gap-3 rounded-lg border border-dashed border-foreground/20 py-1.5 pr-1.5 pl-1.5">
      <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1">
        <Icon className="size-3.5" />
      </span>
      <div className="min-w-0 flex-initial">
        <span className="line-clamp-2 text-caption text-foreground" title={proposal.detail}>
          {proposal.summary}
        </span>
        <span className={cn(META, "block text-muted-foreground-3")}>
          {proposal.fromThreadCode || proposal.fromName || proposal.fromKind} · {formatRelativeTimeAgo(proposal.createdAt)}
        </span>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <Pressable
          type="button"
          disabled={decide.isPending}
          onPointerDown={(e) => e.stopPropagation()}
          onClick={() => act(false)}
          className="inline-flex h-7 items-center rounded-md px-2.5 text-caption font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40"
        >
          Decline
        </Pressable>
        <Pressable
          type="button"
          disabled={decide.isPending}
          onPointerDown={(e) => e.stopPropagation()}
          onClick={() => act(true)}
          className="inline-flex h-7 items-center rounded-md border-[0.5px] border-border-2 px-2.5 text-caption font-medium text-foreground outline-none transition-colors hover:bg-secondary focus-visible:ring-2 focus-visible:ring-ring/40"
        >
          Accept
        </Pressable>
      </div>
    </li>
  );
}

/* -------------------------------------------------------------------------- */
/* One run row                                                                */
/* -------------------------------------------------------------------------- */

const INFO_W = 232;

function runStatus(flow: Flow): FlowStep["status"] {
  if (flow.state === "done" || flow.complete) return "done";
  if (flow.state === "cancelled") return "cancelled";
  for (const s of ["needs_you", "in_progress", "in_review"] as const) if (flow.steps.some((x) => x.status === s)) return s;
  return "todo";
}

/**
 * Two-line jobs when any job has something to say under its title: the loader and the running
 * time, its ref (issue, thread, PR) or a note (TON-157). Plans with nothing linked keep one-line
 * jobs.
 */
export function wantsTallJobs(flow: Flow, working: ReadonlySet<string>): boolean {
  return flow.steps.some((s) => working.has(s.key) || stepRef(s) !== "" || !!s.note?.trim() || !!s.idle || !!s.ready);
}

function RunRow({
  flow,
  dnd,
  graphW,
  stacked,
  now,
  openKey,
  onOpen,
  captain,
  prIndex,
  onOpenThread,
  onOpenIssue,
  handleProps,
  dragging,
}: {
  flow: Flow;
  dnd: PlanDnd;
  graphW: number;
  stacked: boolean;
  now: number;
  openKey?: string;
  onOpen: (key: string | undefined) => void;
  captain: string;
  prIndex: Map<string, PullRequestInfo>;
  onOpenThread?: (threadId: string) => void;
  onOpenIssue?: (issue: IssueTabRef) => void;
  handleProps?: Record<string, unknown>;
  dragging?: boolean;
}) {
  const base = React.useMemo(() => layoutRun(flow.steps), [flow.steps]);
  const layout = withRunGhosts(base, dnd.liveGhost(flow.id));
  const working = useWorkingSteps(flow);
  const geo = fitGeo(graphW, layout, wantsTallJobs(flow, working));
  const finished = flow.state !== "active";
  const status = runStatus(flow);
  const ms = flowElapsedMs(flow, now);
  const proposals = flow.proposals ?? [];
  const [hover, setHover] = React.useState(false);
  const p = flow.progress;
  const live = !finished && working.size > 0;
  // No dependencies between steps: a checklist, not a graph of floating cards (TON-182).
  const checklist = isChecklistFlow(flow.steps) && dnd.liveGhost(flow.id).length === 0;
  return (
    <div
      className={cn("group/run relative transition-colors", dragging && "rounded-xl bg-card ring-[0.5px] ring-border-2")}
      data-run={flow.code}
      data-working={live || undefined}
    >
      <div className={cn("flex gap-x-6 gap-y-3 px-3 py-5 in-data-[slot=flows-overview]:gap-y-1 in-data-[slot=flows-overview]:px-2 in-data-[slot=flows-overview]:py-1.5", stacked ? "flex-col" : "items-start")}>
        <div className={cn("flex min-w-0 gap-2.5 in-data-[slot=flows-overview]:gap-2", !stacked && "shrink-0")} style={stacked ? undefined : { width: INFO_W }}>
          <Pressable
            type="button"
            {...handleProps}
            aria-label={`Reorder ${flow.title}`}
            className={cn(
              "mt-[2px] inline-flex size-4 shrink-0 items-center justify-center rounded outline-none focus-visible:ring-2 focus-visible:ring-ring/40",
              finished ? "cursor-default" : "cursor-grab active:cursor-grabbing",
            )}
          >
            <span className={cn(!finished && "group-hover/run:hidden")}>
              <IssueStatusGlyph status={status} size={14} className={quietGlyphClass(status)} />
            </span>
            {!finished && <GripVertical className="hidden size-3.5 text-muted-foreground-2 group-hover/run:block" />}
          </Pressable>
          <PreviewCard open={hover} onOpenChange={setHover}>
            <PreviewCardTrigger delay={360} closeDelay={140} render={<div className="min-w-0 flex-1 cursor-default" />}>
              <RunHeader flow={flow} finished={finished} live={live} ms={ms} />
            </PreviewCardTrigger>
            <PreviewCardContent side="bottom" align="start" sideOffset={6} className="w-[320px] overflow-hidden p-0">
              <FlowHoverBody flow={flow} prIndex={prIndex} working={working.size} />
            </PreviewCardContent>
          </PreviewCard>
        </div>
        <div
          className={cn(
            "min-w-0 flex-1 overflow-x-auto [scrollbar-width:none]",
            colX(geo, layout.stageCount - 1) + colW(geo, layout.stageCount - 1) + geo.padX > graphW + 1 &&
              "[mask-image:linear-gradient(to_right,black_86%,transparent)]",
          )}
        >
          {checklist ? (
            <FlowChecklist flow={flow} working={working} now={now} selectedKey={openKey} onSelect={(k) => onOpen(openKey === k ? undefined : k)} />
          ) : (
            <PipelineGraph
              flow={flow}
              base={base}
              layout={layout}
              geo={geo}
              now={now}
              working={working}
              selectedKey={openKey}
              onSelect={(k) => onOpen(openKey === k ? undefined : k)}
              dnd={dnd}
              captain={captain}
              prIndex={prIndex}
              onOpenThread={onOpenThread}
              onOpenIssue={onOpenIssue}
            />
          )}
          {!finished && proposals.length > 0 && (
            <ul className="mt-3 flex flex-col items-start gap-1.5">
              {proposals.map((pr) => (
                <ProposalRow key={pr.id} flow={flow} proposal={pr} />
              ))}
            </ul>
          )}
        </div>
      </div>
    </div>
  );
}

function SortableRun({ id, disabled, children }: { id: string; disabled?: boolean; children: (h: { dragging: boolean; handleProps: Record<string, unknown> }) => React.ReactNode }) {
  const { setNodeRef, attributes, listeners, transform, transition, isDragging } = useSortable({ id, disabled });
  return (
    <div ref={setNodeRef} style={{ transform: CSS.Translate.toString(transform), transition }} className={cn("relative", isDragging && "z-10")}>
      {children({ dragging: isDragging, handleProps: { ...attributes, ...listeners } })}
    </div>
  );
}

/** Job drags only see their own run's stage columns; run drags only see runs. */
const planCollision: CollisionDetection = (args) => {
  if (String(args.active.id).startsWith("run:")) {
    return closestCenter({ ...args, droppableContainers: args.droppableContainers.filter((c) => String(c.id).startsWith("run:")) });
  }
  const id = parseId(args.active.id);
  if (!id) return [];
  const prefix = `col:${id.flowId}:`;
  return pointerWithin({ ...args, droppableContainers: args.droppableContainers.filter((c) => String(c.id).startsWith(prefix)) });
};

/* -------------------------------------------------------------------------- */
/* The list                                                                   */
/* -------------------------------------------------------------------------- */

export interface FlowRunsProps {
  captainName: string;
  active: Flow[];
  finished: Flow[];
  prIndex: Map<string, PullRequestInfo>;
  onReorder: (codes: string[]) => void;
  onOpenThread?: (threadId: string) => void;
  /** Open a step's issue (its own panel tab), from the step hover. */
  onOpenIssue?: (issue: IssueTabRef) => void;
  /** Overview: show at most this many runs and no finished tail. */
  limit?: number;
  /** Overview: clicking a job opens the Flows tab on it instead of selecting it here. */
  onOpenStep?: (flowCode: string, stepKey: string) => void;
}

/**
 * Every request as one row: who asked and how far it is on the left, its plan as an Actions
 * pipeline on the right, and the crew's proposals under it. Drag a run to set priority; drag
 * a job into another stage to propose the move (only the captain changes the plan). Hover a
 * run or a job for the details: a job's hover lists its issue, crew threads and PRs.
 */
export function FlowRuns({
  captainName,
  active,
  finished,
  prIndex,
  onReorder,
  onOpenThread,
  onOpenIssue,
  limit,
  onOpenStep,
}: FlowRunsProps): React.JSX.Element {
  const dnd = usePlanDnd();
  const now = useNow(1000);
  const [rootRef, rootW] = useWidth<HTMLDivElement>();
  const stacked = rootW > 0 && rootW < 720;
  const [open, setOpen] = React.useState<{ flowId: string; key: string } | null>(null);
  const [showFinished, setShowFinished] = React.useState(false);
  const sensors = useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 4 } }));
  const graphW = rootW - (limit ? 16 : 24) - (stacked ? 0 : INFO_W + 24);
  const shown = limit ? active.slice(0, limit) : active;

  const onEnd = (e: DragEndEvent) => {
    const a = String(e.active.id);
    if (a.startsWith("run:")) {
      const from = a.slice(4);
      const to = e.over ? String(e.over.id).slice(4) : "";
      const codes = active.map((f) => f.code);
      const i = codes.indexOf(from);
      const j = codes.indexOf(to);
      if (i >= 0 && j >= 0 && i !== j) {
        const next = [...codes];
        next.splice(j, 0, ...next.splice(i, 1));
        onReorder(next);
      }
      return;
    }
    dnd.onDragEnd();
  };

  const row = (f: Flow, handle?: { dragging: boolean; handleProps: Record<string, unknown> }) => (
    <RunRow
      flow={f}
      dnd={dnd}
      graphW={graphW}
      stacked={stacked}
      now={now}
      openKey={open?.flowId === f.id ? open.key : undefined}
      onOpen={(key) => {
        if (key && onOpenStep) return onOpenStep(f.code, key);
        setOpen(key ? { flowId: f.id, key } : null);
      }}
      captain={captainName}
      prIndex={prIndex}
      onOpenThread={onOpenThread}
      onOpenIssue={onOpenIssue}
      handleProps={handle?.handleProps}
      dragging={handle?.dragging}
    />
  );

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={planCollision}
      measuring={{ droppable: { strategy: MeasuringStrategy.Always } }}
      onDragStart={(e) => {
        if (!String(e.active.id).startsWith("run:")) dnd.onDragStart(e);
      }}
      onDragMove={dnd.onDragMove}
      onDragEnd={onEnd}
      onDragCancel={dnd.onDragCancel}
    >
      <div ref={rootRef} className="flex flex-col gap-1" data-slot="flow-runs">
        <SortableContext items={shown.map((f) => `run:${f.code}`)} strategy={verticalListSortingStrategy}>
          <div className="flex flex-col divide-y-[0.5px] divide-border-1">
            {shown.map((f) => (
              <SortableRun key={f.id} id={`run:${f.code}`} disabled={shown.length < 2}>
                {(handle) => row(f, handle)}
              </SortableRun>
            ))}
          </div>
        </SortableContext>
        {!limit && finished.length > 0 && (
          <div className="flex flex-col gap-1 border-t-[0.5px] border-border-1 pt-2">
            <Pressable
              type="button"
              onClick={() => setShowFinished((v) => !v)}
              className="self-start rounded-md px-3 py-1 text-caption text-muted-foreground-2 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40"
            >
              {showFinished ? "Hide" : "Show"} {finished.length} finished
            </Pressable>
            {showFinished && finished.map((f) => <div key={f.id}>{row(f)}</div>)}
          </div>
        )}
      </div>
      <DragOverlay dropAnimation={{ duration: 180, easing: "cubic-bezier(.2,.8,.2,1)" }}>
        {dnd.active ? (
          <div className="cursor-grabbing" style={{ width: dnd.active.geo.nodeW, height: dnd.active.geo.nodeH }}>
            <JobCard step={dnd.active.step} geo={dnd.active.geo} now={now} working={dnd.active.working} overlay />
          </div>
        ) : null}
      </DragOverlay>
    </DndContext>
  );
}
