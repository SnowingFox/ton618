import * as React from "react";
import {
  DndContext,
  DragOverlay,
  PointerSensor,
  pointerWithin,
  useDraggable,
  useDroppable,
  useSensor,
  useSensors,
  type DragEndEvent,
  type DragStartEvent,
} from "@dnd-kit/core";
import { Maximize2, Minus, Plus } from "lucide-react";
import { useProposeFlowChange, type Flow, type FlowStep, type PullRequestInfo } from "@ton618/core";
import { DotGridLoader, PreviewCard, PreviewCardContent, PreviewCardTrigger, cn, formatDuration, toast } from "@ton618/ui";
import { useNow } from "../machines/use-live-ui";
import {
  graphEdgePath,
  isStepFinished,
  isStepLive,
  layoutGraph,
  stepElapsedMs,
  type GraphGeom,
  type GraphLayout,
} from "./flow-model";
import { StepHoverBody } from "./flow-hover";
import { IssueStatusIcon } from "./issue-primitives";

const MONO = "font-mono text-[10.5px] leading-[14px] tabular-nums";

export const NODE: GraphGeom = { nodeW: 196, nodeH: 52, stageGap: 40, laneGap: 12, pad: 10 };
export const NODE_SMALL: GraphGeom = { nodeW: 142, nodeH: 48, stageGap: 24, laneGap: 10, pad: 8 };

/** The mono second line of a node: who is on it, for how long, or what it waits on. */
function NodeMeta({ step, now, flow, small }: { step: FlowStep; now: number; flow: Flow; small?: boolean }) {
  const live = isStepLive(step);
  const code = step.thread?.code ?? step.issue?.code;
  const pr = step.prs?.[0]?.number ? `#${step.prs[0].number}` : undefined;
  if (step.status === "needs_you") {
    const asked = step.thread?.status === "awaiting_question" || step.thread?.status === "awaiting_approval" || step.thread?.status === "awaiting_plan";
    const crashed = step.thread?.status === "error";
    return (
      <>
        {code && !small && <span className="shrink-0">{code}</span>}
        {code && !small && <span className="shrink-0 text-muted-foreground-3">·</span>}
        <span className="min-w-0 truncate text-destructive">{crashed ? "crashed" : asked ? "asked you" : "your call"}</span>
      </>
    );
  }
  if (step.waiting) {
    const byKey = new Map(flow.steps.map((s) => [s.key, s]));
    const open = step.after.filter((k) => !isStepFinished(byKey.get(k) ?? { status: "todo" }));
    return <span className="truncate">needs: {open.join(", ")}</span>;
  }
  if (live) {
    return (
      <>
        <DotGridLoader size={8} label="Running" className="shrink-0 text-foreground/50" />
        {code && !small && <span className="shrink-0">{code}</span>}
        {code && !small && <span className="shrink-0 text-muted-foreground-3">·</span>}
        <span className="min-w-0 truncate tabular-nums">{formatDuration(stepElapsedMs(step, now))}</span>
      </>
    );
  }
  const parts = [code, pr].filter(Boolean);
  if (parts.length === 0) return <span>{isStepFinished(step) ? (step.status === "cancelled" ? "cancelled" : "done") : "unassigned"}</span>;
  return (
    <>
      {parts.map((p, i) => (
        <React.Fragment key={p}>
          {i > 0 && <span className="text-muted-foreground-3">·</span>}
          <span>{p}</span>
        </React.Fragment>
      ))}
    </>
  );
}

function NodeCard({
  flow,
  step,
  now,
  selected,
  proposed,
  dragging,
  over,
  iconOnly,
  small,
}: {
  flow: Flow;
  step: FlowStep;
  now: number;
  small?: boolean;
  selected?: boolean;
  proposed?: boolean;
  dragging?: boolean;
  over?: boolean;
  /** A collapsed finished stage: just the glyph; the hover tells the rest. */
  iconOnly?: boolean;
}) {
  const finished = isStepFinished(step);
  if (iconOnly) {
    return (
      <span
        data-status={step.status}
        aria-label={step.title}
        className={cn(
          "flex size-full items-center justify-center rounded-[10px] border-[0.5px] border-border-1 bg-card/70 transition-colors hover:border-border-3",
          selected && "border-foreground/40",
        )}
      >
        <IssueStatusIcon status={step.status} size={14} />
      </span>
    );
  }
  const needs = step.status === "needs_you";
  const waiting = step.status === "todo" && step.waiting;
  const live = isStepLive(step);
  return (
    <span
      data-status={step.status}
      className={cn(
        "relative flex size-full items-start gap-2.5 rounded-[10px] px-3 py-[9px] text-left transition-[border-color,background-color,opacity,box-shadow] duration-150",
        needs
          ? "border-[0.5px] border-destructive/50 bg-card"
          : waiting
            ? "border-[0.5px] border-dashed border-border-2 bg-transparent"
            : "border-[0.5px] border-border-2 bg-card hover:border-border-3",
        selected && "border-foreground/40 shadow-[0_0_0_3px_color-mix(in_oklch,var(--foreground)_8%,transparent)]",
        (proposed || over) && !dragging && "outline-1 outline-offset-[4px] outline-dashed outline-foreground/25",
        dragging && "opacity-35",
      )}
    >
      {live && <span aria-hidden="true" className="ton-flow-halo pointer-events-none absolute inset-0 rounded-[10px] bg-warning-fg/10" />}
      <span className={cn("mt-[2px] inline-flex shrink-0", waiting && "opacity-55")}>
        <IssueStatusIcon status={step.status} size={14} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-[3px]">
        <span
          className={cn(
            "truncate text-label leading-[18px]",
            waiting ? "text-muted-foreground-2" : finished ? "text-muted-foreground-1" : "font-medium text-foreground",
          )}
        >
          {step.title}
        </span>
        <span className={cn(MONO, "flex min-w-0 items-center gap-1.5 overflow-hidden whitespace-nowrap", waiting ? "text-muted-foreground-3" : "text-muted-foreground-2")}>
          <NodeMeta step={step} now={now} flow={flow} small={small} />
        </span>
      </span>
    </span>
  );
}

function GraphNodeView({
  flow,
  step,
  now,
  selected,
  proposed,
  draggable,
  onSelect,
  prIndex,
  iconOnly,
  small,
  style,
}: {
  flow: Flow;
  step: FlowStep;
  now: number;
  selected: boolean;
  proposed: boolean;
  draggable: boolean;
  onSelect: () => void;
  prIndex: Map<string, PullRequestInfo>;
  iconOnly?: boolean;
  small?: boolean;
  style: React.CSSProperties;
}) {
  const id = `${flow.id}:${step.key}`;
  const drag = useDraggable({ id, disabled: !draggable, data: { flow, step } });
  const drop = useDroppable({ id, disabled: !draggable, data: { flow, step } });
  const [open, setOpen] = React.useState(false);
  return (
    <div className="absolute" style={style} data-step={step.key}>
      <PreviewCard open={open && !drag.isDragging} onOpenChange={setOpen}>
        <PreviewCardTrigger
          delay={320}
          closeDelay={120}
          render={
            <button
              ref={(el) => {
                drag.setNodeRef(el);
                drop.setNodeRef(el);
              }}
              {...drag.attributes}
              {...drag.listeners}
              type="button"
              data-flow-node=""
              aria-pressed={selected}
              onClick={onSelect}
              className={cn(
                "block size-full rounded-[10px] outline-none focus-visible:ring-2 focus-visible:ring-ring/30",
                draggable ? "cursor-pointer active:cursor-grabbing" : "cursor-pointer",
              )}
            />
          }
        >
          <NodeCard flow={flow} step={step} now={now} selected={selected} proposed={proposed} dragging={drag.isDragging} over={drop.isOver} iconOnly={iconOnly} small={small} />
        </PreviewCardTrigger>
        <PreviewCardContent side="bottom" align="start" sideOffset={8} className="w-[320px] overflow-hidden p-0 flat-overlay">
          <StepHoverBody flow={flow} step={step} prIndex={prIndex} />
        </PreviewCardContent>
      </PreviewCard>
    </div>
  );
}

/** The graph itself at 1:1 (edges + nodes); the viewport around it scales and pans. */
function GraphWorld({
  flow,
  layout,
  geom,
  selected,
  proposedKeys,
  draggable,
  onSelect,
  prIndex,
}: {
  flow: Flow;
  layout: GraphLayout;
  geom: GraphGeom;
  selected?: string;
  proposedKeys: ReadonlySet<string>;
  draggable: boolean;
  onSelect: (key: string) => void;
  prIndex: Map<string, PullRequestInfo>;
}) {
  const now = useNow(1000, flow.steps.some(isStepLive));
  return (
    <div className="relative select-none" style={{ width: layout.width, height: layout.height }}>
      <svg width={layout.width} height={layout.height} className="pointer-events-none absolute inset-0 overflow-visible" aria-hidden="true">
        {layout.edges.map((e) => {
          const live = isStepLive(e.to.step);
          const lit = isStepFinished(e.from.step);
          return (
            <path
              key={`${e.from.step.key}>${e.to.step.key}`}
              d={graphEdgePath(e, geom)}
              fill="none"
              strokeWidth={1}
              className={cn(lit ? "stroke-foreground/25" : "stroke-foreground/15", live && "ton-flow-rail-live stroke-foreground/40")}
            />
          );
        })}
        {layout.nodes.flatMap((n) => {
          const ports: React.ReactNode[] = [];
          if (n.step.after.length > 0) ports.push(<circle key={`${n.step.key}-in`} cx={n.x} cy={n.y + geom.nodeH / 2} r={2} className="fill-panel stroke-foreground/30" strokeWidth={1} />);
          if (layout.edges.some((e) => e.from === n))
            ports.push(<circle key={`${n.step.key}-out`} cx={n.x + n.w} cy={n.y + geom.nodeH / 2} r={2} className="fill-panel stroke-foreground/30" strokeWidth={1} />);
          return ports;
        })}
      </svg>
      {layout.nodes.map((n) => (
        <GraphNodeView
          key={n.step.key}
          flow={flow}
          step={n.step}
          now={now}
          selected={selected === n.step.key}
          proposed={proposedKeys.has(n.step.key)}
          draggable={draggable && !isStepFinished(n.step)}
          onSelect={() => onSelect(n.step.key)}
          prIndex={prIndex}
          iconOnly={n.w < geom.nodeW}
          small={geom.nodeW < NODE.nodeW}
          style={{ left: n.x, top: n.y, width: n.w, height: geom.nodeH }}
        />
      ))}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Viewport: inline (fit, fixed height) or fullscreen (zoom + pan)            */
/* -------------------------------------------------------------------------- */

interface View {
  x: number;
  y: number;
  z: number;
}

export interface FlowCanvasProps {
  flow: Flow;
  selected?: string;
  onSelect: (key: string) => void;
  prIndex: Map<string, PullRequestInfo>;
  /** "inline": fit to width in a fixed-height well; "full": free zoom and pan. */
  mode?: "inline" | "full";
  /** Inline only: cap the visible height (the Overview shows part of the graph). */
  maxHeight?: number;
  small?: boolean;
  onExpand?: () => void;
  className?: string;
}

const MIN_Z = 0.4;
const MAX_Z = 1.6;

/**
 * The selected request's plan as job cards on a dotted field. Dragging a job onto another
 * proposes "do it after that one" to the captain (the plan changes only when they accept).
 */
export function FlowCanvas({
  flow,
  selected,
  onSelect,
  prIndex,
  mode = "inline",
  maxHeight,
  small = false,
  onExpand,
  className,
}: FlowCanvasProps): React.JSX.Element {
  const geom = small ? NODE_SMALL : NODE;
  const vpRef = React.useRef<HTMLDivElement>(null);
  const [vpW, setVpW] = React.useState(0);
  // Inline, finished stages shrink to a dot-pill when the full graph would not fit the panel.
  const fullLayout = React.useMemo(() => layoutGraph(flow.steps, geom), [flow.steps, geom]);
  const collapse = mode === "inline" && vpW > 0 && fullLayout.width > vpW - 24;
  const layout = React.useMemo(
    () => (collapse ? layoutGraph(flow.steps, geom, { collapsedW: geom.nodeH }) : fullLayout),
    [collapse, flow.steps, geom, fullLayout],
  );
  const [vpH, setVpH] = React.useState(0);
  const [view, setView] = React.useState<View>({ x: 0, y: 0, z: 1 });
  const touched = React.useRef(false);
  const propose = useProposeFlowChange();
  const [dragging, setDragging] = React.useState<FlowStep | null>(null);
  const sensors = useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 6 } }));
  const proposedKeys = React.useMemo(
    () => new Set((flow.proposals ?? []).map((p) => p.stepKey).filter((k): k is string => Boolean(k))),
    [flow.proposals],
  );

  React.useLayoutEffect(() => {
    const vp = vpRef.current;
    if (!vp) return;
    const measure = () => {
      setVpW(vp.clientWidth);
      setVpH(vp.clientHeight);
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(vp);
    return () => ro.disconnect();
  }, []);

  // Inline: fit to width (never below 0.75), centred; pan sideways only when still wider.
  const inlineZ = vpW > 0 ? Math.max(0.72, Math.min(1, (vpW - 24) / layout.width)) : 1;
  const inlineH = Math.round(layout.height * inlineZ) + 32;
  const height = mode === "inline" ? Math.min(maxHeight ?? 360, Math.max(96, inlineH)) : undefined;

  const fit = React.useCallback(() => {
    if (!vpW) return;
    if (mode === "inline") {
      const w = layout.width * inlineZ;
      setView({ z: inlineZ, x: w < vpW ? (vpW - w) / 2 : 8, y: Math.max(12, ((height ?? inlineH) - layout.height * inlineZ) / 2) });
      return;
    }
    const z = Math.max(MIN_Z, Math.min(1, (vpW - 64) / layout.width, (vpH - 64) / layout.height));
    setView({ z, x: (vpW - layout.width * z) / 2, y: Math.max(24, (vpH - layout.height * z) / 2) });
  }, [vpW, vpH, mode, layout.width, layout.height, inlineZ, height, inlineH]);

  // Re-fit when the request, panel size or layout changes, unless the owner moved the view.
  React.useLayoutEffect(() => {
    touched.current = false;
  }, [flow.id]);
  React.useLayoutEffect(() => {
    if (!touched.current) fit();
  }, [fit]);

  const clamp = React.useCallback(
    (v: View): View => {
      const w = layout.width * v.z;
      const h = layout.height * v.z;
      const m = mode === "inline" ? 8 : 120;
      const vh = mode === "inline" ? (height ?? inlineH) : vpH;
      const x = w + 2 * m <= vpW ? (vpW - w) / 2 : Math.min(m, Math.max(vpW - w - m, v.x));
      const y = mode === "inline" && h + 24 <= vh ? Math.max(12, (vh - h) / 2) : Math.min(m, Math.max(vh - h - m, v.y));
      return { z: v.z, x, y };
    },
    [layout.width, layout.height, mode, vpW, vpH, height, inlineH],
  );

  // Wheel: pan (trackpad) everywhere; zoom with ctrl/⌘ or pinch in fullscreen.
  React.useEffect(() => {
    const vp = vpRef.current;
    if (!vp) return;
    const onWheel = (e: WheelEvent) => {
      const zoom = mode === "full" && (e.ctrlKey || e.metaKey);
      const wider = layout.width * view.z > vpW + 1;
      const taller = mode === "full" || layout.height * view.z + 24 > (height ?? 0);
      if (!zoom && !(wider && Math.abs(e.deltaX) > Math.abs(e.deltaY)) && !(mode === "full" && taller)) return;
      e.preventDefault();
      touched.current = true;
      const r = vp.getBoundingClientRect();
      setView((v) => {
        if (zoom) {
          const z = Math.min(MAX_Z, Math.max(MIN_Z, v.z * Math.exp(-e.deltaY * 0.01)));
          const cx = e.clientX - r.left;
          const cy = e.clientY - r.top;
          return clamp({ z, x: cx - (cx - v.x) * (z / v.z), y: cy - (cy - v.y) * (z / v.z) });
        }
        return clamp({ ...v, x: v.x - e.deltaX, y: mode === "full" ? v.y - e.deltaY : v.y });
      });
    };
    vp.addEventListener("wheel", onWheel, { passive: false });
    return () => vp.removeEventListener("wheel", onWheel);
  }, [clamp, mode, layout.width, layout.height, view.z, vpW, height]);

  // Drag the empty field to pan.
  const pan = React.useRef<{ sx: number; sy: number; vx: number; vy: number; moved: boolean } | null>(null);
  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || (e.target as HTMLElement).closest("[data-flow-node], button, a")) return;
    pan.current = { sx: e.clientX, sy: e.clientY, vx: view.x, vy: view.y, moved: false };
    e.currentTarget.setPointerCapture(e.pointerId);
  };
  const onPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const p = pan.current;
    if (!p) return;
    const dx = e.clientX - p.sx;
    const dy = e.clientY - p.sy;
    if (!p.moved && Math.hypot(dx, dy) < 3) return;
    p.moved = true;
    touched.current = true;
    setView((v) => clamp({ ...v, x: p.vx + dx, y: p.vy + dy }));
  };
  const onPointerUp = () => {
    pan.current = null;
  };
  const zoomBy = (f: number) => {
    touched.current = true;
    setView((v) => {
      const z = Math.min(MAX_Z, Math.max(MIN_Z, v.z * f));
      const cx = vpW / 2;
      const cy = vpH / 2;
      return clamp({ z, x: cx - (cx - v.x) * (z / v.z), y: cy - (cy - v.y) * (z / v.z) });
    });
  };

  const onDragStart = (e: DragStartEvent) => setDragging((e.active.data.current as { step: FlowStep } | undefined)?.step ?? null);
  const onDragEnd = (e: DragEndEvent) => {
    setDragging(null);
    const from = e.active.data.current as { flow: Flow; step: FlowStep } | undefined;
    const to = e.over?.data.current as { flow: Flow; step: FlowStep } | undefined;
    if (!from || !to || from.step.key === to.step.key || from.flow.id !== to.flow.id) return;
    const after = Array.from(new Set([...from.step.after.filter((k) => k !== to.step.key), to.step.key]));
    propose.mutate(
      {
        id: from.flow.id,
        input: { kind: "reorder", summary: `Do “${from.step.title}” after “${to.step.title}”`, stepKey: from.step.key, spec: { steps: [{ key: from.step.key, after }] } },
      },
      {
        onSuccess: () => toast.success("Proposed to the captain"),
        onError: (err) => toast.error(err.message || "Could not propose the change"),
      },
    );
  };

  const cut = mode === "inline" && maxHeight !== undefined && inlineH > maxHeight;
  const wider = layout.width * view.z > vpW + 1;
  return (
    <div
      ref={vpRef}
      data-slot="flow-canvas"
      data-mode={mode}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      className={cn(
        "ton-dot-field relative overflow-hidden",
        mode === "inline" ? "rounded-xl" : "size-full",
        (wider || mode === "full") && "cursor-grab active:cursor-grabbing",
        className,
      )}
      style={{
        height,
        backgroundPosition: `${view.x}px ${view.y}px`,
        backgroundSize: `${20 * view.z}px ${20 * view.z}px`,
        maskImage: cut
          ? "linear-gradient(to bottom, black 70%, transparent)"
          : wider && mode === "inline"
            ? "linear-gradient(to right, black 88%, transparent)"
            : undefined,
      }}
    >
      <DndContext sensors={sensors} collisionDetection={pointerWithin} onDragStart={onDragStart} onDragEnd={onDragEnd} onDragCancel={() => setDragging(null)}>
        <div className="absolute top-0 left-0 origin-top-left" style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.z})` }}>
          <GraphWorld
            flow={flow}
            layout={layout}
            geom={geom}
            selected={selected}
            proposedKeys={proposedKeys}
            draggable={flow.state === "active"}
            onSelect={onSelect}
            prIndex={prIndex}
          />
        </div>
        <DragOverlay dropAnimation={null}>
          {dragging && (
            <div className="flex h-9 w-max items-center gap-2 rounded-[10px] border-[0.5px] border-dashed border-muted-foreground-2 bg-card px-3 text-label font-medium text-foreground">
              <IssueStatusIcon status={dragging.status} size={13} />
              {dragging.title}
              <span className="text-caption font-normal text-muted-foreground-2">· drop on a step to do it after</span>
            </div>
          )}
        </DragOverlay>
      </DndContext>
      {(onExpand || mode === "full") && (
        <div className="absolute right-2 bottom-2 flex items-center gap-0.5 rounded-md border-[0.5px] border-border-1 bg-card/90 p-0.5 backdrop-blur-[2px]">
          {mode === "full" && (
            <>
              <CanvasButton label="Zoom out" onClick={() => zoomBy(1 / 1.2)}>
                <Minus />
              </CanvasButton>
              <button
                type="button"
                onClick={() => {
                  touched.current = false;
                  fit();
                }}
                title="Fit"
                className="h-6 min-w-11 rounded-[5px] px-1 font-mono text-[10.5px] text-muted-foreground-1 tabular-nums transition-colors hover:bg-secondary hover:text-foreground"
              >
                {Math.round(view.z * 100)}%
              </button>
              <CanvasButton label="Zoom in" onClick={() => zoomBy(1.2)}>
                <Plus />
              </CanvasButton>
            </>
          )}
          {onExpand && (
            <CanvasButton label="Open full screen" onClick={onExpand}>
              <Maximize2 />
            </CanvasButton>
          )}
        </div>
      )}
    </div>
  );
}

function CanvasButton({ label, onClick, children }: { label: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      title={label}
      className="inline-flex size-6 items-center justify-center rounded-[5px] text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground [&_svg]:size-3.5"
    >
      {children}
    </button>
  );
}
