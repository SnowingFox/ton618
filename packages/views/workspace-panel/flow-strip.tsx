import * as React from "react";
import {
  DndContext,
  KeyboardSensor,
  PointerSensor,
  closestCenter,
  useSensor,
  useSensors,
  type DragEndEvent,
} from "@dnd-kit/core";
import {
  SortableContext,
  horizontalListSortingStrategy,
  sortableKeyboardCoordinates,
  useSortable,
} from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import type { Flow, FlowStep } from "@ton618/core";
import { PreviewCard, PreviewCardContent, PreviewCardTrigger, Skeleton, cn } from "@ton618/ui";
import { flowDoneLabel, isStepLive, layoutGraph, type GraphGeom } from "./flow-model";
import { FlowHoverBody } from "./flow-hover";

/* -------------------------------------------------------------------------- */
/* Mini-graph: the request's real shape, one dot per step                     */
/* -------------------------------------------------------------------------- */

const MINI: GraphGeom = { nodeW: 5, nodeH: 5, stageGap: 9, laneGap: 3, pad: 1.5 };
const MINI_H = 22;

/** Dot fill/stroke by issue status (same hues as `IssueStatusIcon`). */
function dotTone(step: FlowStep): { fill: string; stroke: string } {
  switch (step.status) {
    case "needs_you":
      return { fill: "var(--destructive)", stroke: "var(--destructive)" };
    case "in_progress":
      return { fill: "var(--warning-fg)", stroke: "var(--warning-fg)" };
    case "in_review":
      return { fill: "var(--success)", stroke: "var(--success)" };
    case "done":
      return { fill: "var(--complete)", stroke: "var(--complete)" };
    case "cancelled":
      return { fill: "transparent", stroke: "var(--muted-foreground-3)" };
    default:
      return { fill: "var(--card)", stroke: step.waiting ? "var(--muted-foreground-3)" : "var(--muted-foreground-2)" };
  }
}

export function MiniGraph({ flow, maxWidth }: { flow: Flow; maxWidth: number }): React.JSX.Element {
  const layout = React.useMemo(() => layoutGraph(flow.steps, MINI), [flow.steps]);
  const scale = Math.min(1, maxWidth / layout.width, MINI_H / layout.height);
  const r = MINI.nodeW / 2;
  const path = (x1: number, y1: number, x2: number, y2: number) => {
    const dx = (x2 - x1) / 2;
    return `M${x1} ${y1} C${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
  };
  return (
    <svg
      width={layout.width * scale}
      height={MINI_H}
      viewBox={`0 ${(layout.height - MINI_H / scale) / 2} ${layout.width} ${MINI_H / scale}`}
      aria-hidden="true"
      className="shrink-0 overflow-visible"
    >
      {layout.edges.map((e) => {
        const pts = [e.from, ...e.via.map((v) => ({ x: v.x, y: v.y })), e.to];
        const d = pts
          .slice(1)
          .map((p, i) => path(pts[i]!.x + MINI.nodeW, pts[i]!.y + r, p.x, p.y + r))
          .join(" ");
        return <path key={`${e.from.step.key}>${e.to.step.key}`} d={d} fill="none" strokeWidth={0.9} className="stroke-foreground/20" />;
      })}
      {layout.nodes.map(({ step, x, y }) => {
        const tone = dotTone(step);
        const live = isStepLive(step);
        return (
          <g key={step.key}>
            {live && <circle cx={x + r} cy={y + r} r={r + 2} fill={tone.fill} className="ton-flow-halo" />}
            <circle cx={x + r} cy={y + r} r={r - 0.45} fill={tone.fill} stroke={tone.stroke} strokeWidth={0.9} />
          </g>
        );
      })}
    </svg>
  );
}

/* -------------------------------------------------------------------------- */
/* Strip card                                                                 */
/* -------------------------------------------------------------------------- */

export interface StripSize {
  w: number;
  h: number;
}

// Height = 8 + 22 (graph) + 4 + 16 (title) + 4 + 14 (code/count) + 8.
export const STRIP_SIZE: StripSize = { w: 160, h: 76 };
export const STRIP_SIZE_SMALL: StripSize = { w: 136, h: 76 };

function StripCard({
  flow,
  rank,
  selected,
  finished,
  size,
}: {
  flow: Flow;
  rank?: number;
  selected: boolean;
  finished?: boolean;
  size: StripSize;
}) {
  const needs = flow.progress.needsYou;
  return (
    <span
      className={cn(
        "flex flex-col gap-1 rounded-[10px] border-[0.5px] px-2.5 pt-2 pb-2 text-left transition-[background-color,border-color,box-shadow] duration-150",
        selected
          ? "border-border-3 bg-card shadow-[0_1px_2px_oklch(0%_0_0/0.05)]"
          : "border-transparent bg-card/50 hover:bg-card",
        finished && !selected && "opacity-60",
      )}
      style={{ width: size.w, height: size.h }}
    >
      <span className="flex h-[22px] shrink-0 items-center justify-between gap-2">
        <MiniGraph flow={flow} maxWidth={size.w - 40} />
        {rank !== undefined && (
          <span className="self-start font-mono text-[10px] leading-3 text-muted-foreground-3 tabular-nums">{rank}</span>
        )}
      </span>
      <span className={cn("block h-4 shrink-0 truncate text-caption leading-4", selected ? "font-medium text-foreground" : "text-foreground/80")}>
        {flow.title}
      </span>
      <span className="flex h-3.5 shrink-0 items-center justify-between gap-2 font-mono text-[10.5px] leading-[14px] tabular-nums">
        <span className="text-muted-foreground-3">{flow.code}</span>
        {needs > 0 && flow.state === "active" ? (
          <span className="inline-flex items-center gap-1 text-destructive">
            <span className="size-[5px] rounded-full bg-destructive" aria-hidden="true" />
            {needs}
          </span>
        ) : (
          <span className="text-muted-foreground-2">{flowDoneLabel(flow)}</span>
        )}
      </span>
    </span>
  );
}

/** A strip card with the request's hover summary; draggable when `sortable`. */
function StripItem({
  flow,
  rank,
  selected,
  finished,
  size,
  sortable,
  onSelect,
  onOpenThread,
  captainId,
}: {
  flow: Flow;
  rank?: number;
  selected: boolean;
  finished?: boolean;
  size: StripSize;
  sortable: boolean;
  onSelect: () => void;
  onOpenThread?: (id: string) => void;
  captainId: string;
}) {
  const sort = useSortable({ id: flow.code, disabled: !sortable });
  const [open, setOpen] = React.useState(false);
  return (
    <div
      ref={sort.setNodeRef}
      style={{ transform: CSS.Translate.toString(sort.transform), transition: sort.transition }}
      className={cn("shrink-0", sort.isDragging && "z-10 opacity-40")}
    >
      <PreviewCard open={open && !sort.isDragging} onOpenChange={setOpen}>
        <PreviewCardTrigger
          delay={320}
          closeDelay={120}
          render={
            <button
              type="button"
              {...sort.attributes}
              {...sort.listeners}
              role="tab"
              aria-selected={selected}
              data-run={flow.code}
              onClick={onSelect}
              aria-label={`${flow.code} ${flow.title}${rank ? `, priority ${rank}` : ""}`}
              className={cn(
                "block rounded-[10px] outline-none focus-visible:ring-2 focus-visible:ring-ring/30",
                sortable ? "cursor-pointer active:cursor-grabbing" : "cursor-pointer",
              )}
            />
          }
        >
          <StripCard flow={flow} rank={rank} selected={selected} finished={finished} size={size} />
        </PreviewCardTrigger>
        <PreviewCardContent side="bottom" align="start" sideOffset={6} className="w-[300px] overflow-hidden p-0 flat-overlay">
          <FlowHoverBody flow={flow} captainId={captainId} onOpenThread={onOpenThread} />
        </PreviewCardContent>
      </PreviewCard>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Strip                                                                      */
/* -------------------------------------------------------------------------- */

const ORDER_KEY = (captainId: string) => `ton618.flows-order.${captainId}`;

/** The owner's strip order for one captain (a view preference; never changes a plan). */
export function useFlowOrder(captainId: string): [string[] | undefined, (codes: string[]) => void] {
  const [order, setOrder] = React.useState<string[] | undefined>(() => {
    try {
      const raw = window.localStorage.getItem(ORDER_KEY(captainId));
      const parsed = raw ? (JSON.parse(raw) as unknown) : undefined;
      return Array.isArray(parsed) ? parsed.filter((c): c is string => typeof c === "string") : undefined;
    } catch {
      return undefined;
    }
  });
  const save = React.useCallback(
    (codes: string[]) => {
      setOrder(codes);
      try {
        window.localStorage.setItem(ORDER_KEY(captainId), JSON.stringify(codes));
      } catch {
        /* private mode: keep it for this session */
      }
    },
    [captainId],
  );
  return [order, save];
}

const FINISHED_SHOWN = 3;

/**
 * Every request as a small card with its real shape: drag to set priority, click to focus,
 * hover for the whole request. Finished requests sit after a hairline, dimmed.
 */
export function FlowStrip({
  captainId,
  active,
  finished,
  selected,
  onSelect,
  onReorder,
  onOpenThread,
  size = STRIP_SIZE,
}: {
  captainId: string;
  active: Flow[];
  finished: Flow[];
  selected?: string;
  onSelect: (code: string) => void;
  onReorder: (codes: string[]) => void;
  onOpenThread?: (id: string) => void;
  size?: StripSize;
}): React.JSX.Element {
  const [showAllFinished, setShowAllFinished] = React.useState(false);
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );
  const codes = active.map((f) => f.code);
  const onDragEnd = (e: DragEndEvent) => {
    const from = codes.indexOf(String(e.active.id));
    const to = e.over ? codes.indexOf(String(e.over.id)) : -1;
    if (from < 0 || to < 0 || from === to) return;
    const next = [...codes];
    next.splice(to, 0, ...next.splice(from, 1));
    onReorder(next);
  };
  const scroller = React.useRef<HTMLDivElement>(null);
  // Keep the selected card in view when it changes from elsewhere (a jump to "needs you").
  React.useEffect(() => {
    const el = scroller.current?.querySelector<HTMLElement>(`[data-run="${selected}"]`);
    el?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [selected]);
  const shownFinished = showAllFinished ? finished : finished.slice(0, FINISHED_SHOWN);
  const all = [...active, ...finished];
  const move = (dir: 1 | -1) => {
    const i = all.findIndex((f) => f.code === selected);
    const next = all[Math.max(0, Math.min(all.length - 1, i + dir))];
    if (next) onSelect(next.code);
  };
  return (
    <div
      ref={scroller}
      role="tablist"
      aria-label="Requests"
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget && (e.key === "ArrowRight" || e.key === "ArrowLeft") && !e.altKey) {
          // dnd-kit's keyboard sensor uses space to pick up; arrows alone move the focus.
          move(e.key === "ArrowRight" ? 1 : -1);
        }
      }}
      data-slot="flow-strip"
      className="no-scrollbar -mx-1 flex items-stretch gap-1.5 overflow-x-auto rounded-xl bg-secondary/45 p-1.5 select-none"
    >
      <DndContext sensors={sensors} collisionDetection={closestCenter} onDragEnd={onDragEnd}>
        <SortableContext items={codes} strategy={horizontalListSortingStrategy}>
          {active.map((f, i) => (
            <StripItem
              key={f.id}
              flow={f}
              rank={active.length > 1 ? i + 1 : undefined}
              selected={f.code === selected}
              size={size}
              sortable={active.length > 1}
              onSelect={() => onSelect(f.code)}
              onOpenThread={onOpenThread}
              captainId={captainId}
            />
          ))}
        </SortableContext>
      </DndContext>
      {finished.length > 0 && (
        <>
          {active.length > 0 && <span aria-hidden="true" className="mx-1 w-px shrink-0 self-stretch bg-border-1" />}
          {shownFinished.map((f) => (
            <StripItem
              key={f.id}
              flow={f}
              selected={f.code === selected}
              finished
              size={size}
              sortable={false}
              onSelect={() => onSelect(f.code)}
              onOpenThread={onOpenThread}
              captainId={captainId}
            />
          ))}
          {finished.length > FINISHED_SHOWN && (
            <button
              type="button"
              onClick={() => setShowAllFinished((v) => !v)}
              className="flex shrink-0 items-center rounded-[10px] px-3 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums transition-colors hover:bg-card/60 hover:text-foreground"
              style={{ height: size.h }}
            >
              {showAllFinished ? "Less" : `+${finished.length - FINISHED_SHOWN}`}
            </button>
          )}
        </>
      )}
    </div>
  );
}

export function FlowStripSkeleton({ size = STRIP_SIZE, count = 3 }: { size?: StripSize; count?: number }): React.JSX.Element {
  return (
    <div className="-mx-1 flex gap-1.5 overflow-hidden rounded-xl bg-secondary/45 p-1.5" aria-hidden="true">
      {Array.from({ length: count }, (_, i) => (
        <Skeleton key={i} className="shrink-0 rounded-[10px]" style={{ width: size.w, height: size.h }} />
      ))}
    </div>
  );
}
