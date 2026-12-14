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
import { ArrowUpRight, ChevronDown, CornerDownRight, GitPullRequest, MessageSquare, Quote, X } from "lucide-react";
import {
  useDecideFlowProposal,
  useFlows,
  useProposeFlowChange,
  useSendTurn,
  type Flow,
  type FlowProposal,
  type FlowStep,
} from "@ton618/core";
import { DotGridLoader, DurationRoll, Skeleton, cn, toast } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { useNow } from "../machines/use-live-ui";
import {
  flowCountParts,
  flowDoneLabel,
  flowElapsedMs,
  flowRunStatus,
  isStepFinished,
  isStepLive,
  layoutStages,
  orderFlows,
  stepElapsedMs,
  stepStateLabel,
  topoSteps,
  type StageJob,
} from "./flow-model";
import { IssueStatusIcon } from "./issue-primitives";

/* -------------------------------------------------------------------------- */
/* Shared bits                                                                */
/* -------------------------------------------------------------------------- */

const META = "whitespace-nowrap font-mono text-[11px] leading-4 tabular-nums text-muted-foreground-2";

/**
 * Width below which the run list collapses into a strip above the graph, so the graph gets the
 * whole panel (the docked panel is at most 760px wide).
 */
const NARROW = 900;

/** Width of an element that may mount later (callback ref, so loading states don't break it). */
function useWidth<T extends HTMLElement>(): [(el: T | null) => void, number] {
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

/** The issue glyph, plus the pixel loader beside it while the crew thread is running. */
function StepGlyph({ step, size = 14 }: { step: FlowStep; size?: number }) {
  return (
    <span className={cn("inline-flex shrink-0 items-center", step.waiting && "opacity-45")}>
      <IssueStatusIcon status={step.status} size={size} />
    </span>
  );
}

function RunProgress({ flow, wide = false }: { flow: Flow; wide?: boolean }) {
  const p = flow.progress;
  const done = p.done + (p.cancelled ?? 0);
  return (
    <span className="inline-flex items-center gap-2" aria-label={`${done} of ${p.total} steps finished`}>
      <span className={cn("h-[3px] overflow-hidden rounded-full bg-foreground/10", wide ? "w-24" : "w-14")}>
        <span
          className="block h-full rounded-full bg-muted-foreground-1 transition-[width] duration-300"
          style={{ width: `${p.total ? (done / p.total) * 100 : 0}%` }}
        />
      </span>
      <span className={META}>{flowDoneLabel(flow)}</span>
    </span>
  );
}

/* -------------------------------------------------------------------------- */
/* Run list                                                                   */
/* -------------------------------------------------------------------------- */

function RunRow({ flow, selected, onSelect }: { flow: Flow; selected: boolean; onSelect: () => void }) {
  const status = flowRunStatus(flow);
  const live = flow.steps.some(isStepLive);
  return (
    <button
      type="button"
      onClick={onSelect}
      aria-current={selected || undefined}
      data-run={flow.code}
      className={cn(
        "group/run relative flex w-full items-start gap-2.5 rounded-md py-2.5 pr-2 pl-3 text-left outline-none transition-colors",
        selected ? "bg-secondary/70" : "hover:bg-secondary/40 focus-visible:bg-secondary/40",
      )}
    >
      <span className="mt-[3px] flex w-3.5 shrink-0 justify-center">
        {live && status === "in_progress" ? (
          <DotGridLoader size={12} label="Running" className="text-foreground/75" />
        ) : (
          <IssueStatusIcon status={status} size={14} />
        )}
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className={cn("truncate text-label", selected ? "font-medium text-foreground" : "text-foreground/85")}>
          {flow.title}
        </span>
        {flow.request.text && (
          <span className="truncate text-caption text-muted-foreground-2" title={flow.request.text}>
            {flow.request.text}
          </span>
        )}
        <span className="mt-1 flex items-center gap-2">
          <span className={META}>{flow.code}</span>
          <RunProgress flow={flow} />
        </span>
      </span>
    </button>
  );
}

function RunList({
  flows,
  selected,
  onSelect,
}: {
  flows: { active: Flow[]; finished: Flow[] };
  selected?: string;
  onSelect: (code: string) => void;
}) {
  const [showFinished, setShowFinished] = React.useState(false);
  return (
    <nav aria-label="Flows" className="flex flex-col gap-0.5">
      {flows.active.map((f) => (
        <RunRow key={f.id} flow={f} selected={f.code === selected} onSelect={() => onSelect(f.code)} />
      ))}
      {flows.finished.length > 0 && (
        <>
          <button
            type="button"
            onClick={() => setShowFinished((v) => !v)}
            className="mt-2 flex w-fit items-center gap-1 rounded-md px-3 py-1 text-micro font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            <ChevronDown className={cn("size-3 transition-transform", !showFinished && "-rotate-90")} />
            Finished <span className="tabular-nums">{flows.finished.length}</span>
          </button>
          {showFinished &&
            flows.finished.map((f) => (
              <RunRow key={f.id} flow={f} selected={f.code === selected} onSelect={() => onSelect(f.code)} />
            ))}
        </>
      )}
    </nav>
  );
}

/* -------------------------------------------------------------------------- */
/* Job graph                                                                  */
/* -------------------------------------------------------------------------- */

interface GraphGeometry {
  jobW: number;
  jobH: number;
  /** Finished jobs collapse to a short pill so live work stands out. */
  doneH: number;
  gapX: number;
  gapY: number;
}

function geometryFor(width: number, stages: number): GraphGeometry {
  const gapX = width < 800 ? 24 : 36;
  const fit = Math.floor((width - gapX * (stages - 1)) / Math.max(1, stages));
  // Titles wrap to two lines, so jobs stay readable down to 116px; below that the graph
  // scrolls sideways instead of squashing.
  return { jobW: Math.max(140, Math.min(224, fit)), jobH: 60, doneH: 36, gapX, gapY: 10 };
}

function JobNode({
  job,
  flow,
  selected,
  proposed,
  onSelect,
  now,
  draggable,
  iconOnly = false,
  compact = false,
}: {
  job: StageJob;
  flow: Flow;
  selected: boolean;
  proposed: boolean;
  /** A collapsed finished stage: just the glyph (title in the tooltip). */
  iconOnly?: boolean;
  /** One line: glyph, title, live duration. */
  compact?: boolean;
  onSelect: () => void;
  now: number;
  draggable: boolean;
}) {
  const { step } = job;
  const finished = isStepFinished(step);
  const live = isStepLive(step);
  const drag = useDraggable({ id: `${flow.id}:${step.key}`, disabled: !draggable, data: { flow, step } });
  const drop = useDroppable({ id: `${flow.id}:${step.key}`, disabled: !draggable, data: { flow, step } });
  const meta = step.thread?.code ?? step.issue?.code ?? (step.prs?.[0]?.number ? `#${step.prs[0].number}` : "");
  const ms = stepElapsedMs(step, now);
  return (
    <button
      ref={(el) => {
        drag.setNodeRef(el);
        drop.setNodeRef(el);
      }}
      {...drag.attributes}
      {...drag.listeners}
      type="button"
      onClick={onSelect}
      data-step={step.key}
      data-status={step.status}
      aria-pressed={selected}
      title={`${step.title} · ${stepStateLabel(step)}${step.note ? `\n${step.note}` : ""}`}
      className={cn(
        "group/job relative flex size-full items-center gap-2 rounded-lg border-[0.5px] px-2.5 text-left outline-none transition-[background-color,border-color,opacity] duration-150",
        iconOnly && "justify-center rounded-full px-0",
        "border-border-2 bg-background hover:bg-secondary/40 focus-visible:ring-2 focus-visible:ring-ring/20",
        finished && "border-transparent bg-secondary/40 hover:bg-secondary/60",
        step.waiting && "border-dashed bg-transparent",
        selected && "border-foreground/35 bg-secondary/50",
        step.status === "needs_you" && !selected && "border-destructive/35",
        drag.isDragging && "opacity-30",
        (drop.isOver || proposed) && !drag.isDragging && "outline-dashed outline-1 outline-offset-2 outline-muted-foreground-2",
        draggable ? "cursor-grab active:cursor-grabbing" : "cursor-pointer",
      )}
    >
      <StepGlyph step={step} />
      <span className={cn("flex min-w-0 flex-1 flex-col gap-0.5", iconOnly && "sr-only", compact && "flex-row items-center gap-2")}>
        <span
          className={cn(
            finished || compact ? "truncate text-[12.5px] leading-[16px]" : "line-clamp-2 text-[12.5px] leading-[16px] [overflow-wrap:anywhere] [word-break:normal]",
            finished || step.waiting ? "text-muted-foreground-1" : "font-medium text-foreground",
          )}
        >
          {step.title}
        </span>
        {compact && live && <DotGridLoader size={8} label="Running" className="ml-auto shrink-0 text-foreground/55" />}
        {(meta || live) && !finished && !compact && (
          <span className="flex min-w-0 items-center gap-1.5">
            {live && <DotGridLoader size={8} label="Running" className="shrink-0 text-foreground/55" />}
            {live && ms > 0 ? (
              <DurationRoll ms={ms} className="text-[10.5px] text-muted-foreground-2" />
            ) : (
              meta && <span className={cn(META, "min-w-0 truncate")}>{meta}</span>
            )}
          </span>
        )}
      </span>
    </button>
  );
}

function JobGraph({
  flow,
  selected,
  onSelect,
  proposedKeys,
  draggable,
  compact = false,
}: {
  flow: Flow;
  selected?: string;
  onSelect: (key: string) => void;
  proposedKeys: ReadonlySet<string>;
  draggable: boolean;
  /** One-line jobs and short rows (the "All" view stacks every run). */
  compact?: boolean;
}) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const scroller = React.useRef<HTMLDivElement | null>(null);
  const layout = React.useMemo(() => layoutStages(flow.steps), [flow.steps]);
  const live = flow.steps.some(isStepLive);
  const now = useNow(1000, live);
  // clientWidth includes the 4px side padding of the scroller.
  const inner = Math.max(0, (width || 800) - 8);
  // Stages whose jobs are all finished get a compact column, so live work keeps the room.
  const finishedStage = layout.stages.map((jobs) => jobs.every((j) => isStepFinished(j.step)));
  const open = finishedStage.filter((f) => !f).length;
  const gapX = inner < 640 ? 16 : inner < 800 ? 24 : 36;
  const roomFor = (cw: number) => inner - (layout.stages.length - 1) * gapX - (layout.stages.length - open) * cw;
  // Finished stages shrink to a compact pill, then (when even that does not fit) to a dot.
  let compactW = inner < 640 ? 92 : 112;
  if (open > 0 && roomFor(compactW) / open < 140) compactW = 36;
  const fitOpen = open > 0 ? Math.floor(roomFor(compactW) / open) : 224;
  const base = geometryFor(inner, layout.stages.length);
  const g = {
    ...base,
    gapX,
    // Below ~136px a two-word title breaks mid-word; scroll sideways instead.
    jobW: Math.max(136, Math.min(compact ? 200 : 224, fitOpen)),
    jobH: compact ? 32 : base.jobH,
    doneH: compact ? 28 : base.doneH,
    gapY: compact ? 6 : base.gapY,
  };
  const stageW = (i: number) => (finishedStage[i] ? Math.min(compactW, g.jobW) : g.jobW);
  const stageX = layout.stages.map((_, i) => layout.stages.slice(0, i).reduce((x, __, k) => x + stageW(k) + g.gapX, 0));
  const stageH = (n: number) => n * g.jobH + (n - 1) * g.gapY;
  const totalH = stageH(layout.rows);
  const totalW = stageX[stageX.length - 1]! + stageW(layout.stages.length - 1);
  const pos = (job: StageJob) => {
    const n = layout.stages[job.stage]!.length;
    const top = (totalH - stageH(n)) / 2 + job.row * (g.jobH + g.gapY);
    return { left: stageX[job.stage]!, top, width: stageW(job.stage) };
  };
  // When the graph is wider than the panel, scroll the job that matters into view once.
  const focusKey =
    flow.steps.find((s) => s.status === "needs_you")?.key ?? flow.steps.find((s) => isStepLive(s))?.key;
  // Re-run when the panel settles on a new width (it measures while still opening), not on
  // every pixel, so a manual scroll is left alone.
  const widthBucket = width > 0 ? Math.round(inner / 32) : 0;
  React.useEffect(() => {
    const el = scroller.current;
    if (!el || !widthBucket) return;
    const job = focusKey ? layout.jobs.find((j) => j.step.key === focusKey) : undefined;
    const right = job ? stageX[job.stage]! + g.jobW : 0;
    // Keep the start of the run in view unless the job that matters would be cut off.
    el.scrollLeft = totalW > inner + 1 && right > inner ? Math.max(0, right - inner + 24) : 0;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [flow.id, focusKey, widthBucket]);
  // Orthogonal connectors with rounded corners, like Actions' `needs:` lines.
  const path = (from: StageJob, to: StageJob) => {
    const a = pos(from);
    const b = pos(to);
    const x1 = a.left + a.width;
    const y1 = a.top + g.jobH / 2;
    const x2 = b.left;
    const y2 = b.top + g.jobH / 2;
    const mid = x2 - g.gapX / 2;
    if (Math.abs(y2 - y1) < 1) return `M ${x1} ${y1} H ${x2}`;
    const r = Math.min(6, Math.abs(y2 - y1) / 2);
    const dir = y2 > y1 ? 1 : -1;
    return `M ${x1} ${y1} H ${mid - r} Q ${mid} ${y1} ${mid} ${y1 + dir * r} V ${y2 - dir * r} Q ${mid} ${y2} ${mid + r} ${y2} H ${x2}`;
  };
  return (
    <div
      ref={(el) => {
        ref(el);
        scroller.current = el;
      }}
      className={cn("no-scrollbar -mx-1 overflow-x-auto px-1 py-1", totalW > inner + 1 && "[mask-image:linear-gradient(to_right,black_88%,transparent)]")}
      data-slot="flow-job-graph"
    >
      <div className="relative mx-auto select-none" style={{ width: totalW, height: totalH }}>
        <svg width={totalW} height={totalH} className="pointer-events-none absolute inset-0 overflow-visible" aria-hidden="true">
          {layout.edges.map(([from, to]) => {
            const liveEdge = isStepLive(to.step);
            return (
              <path
                key={`${from.step.key}-${to.step.key}`}
                d={path(from, to)}
                fill="none"
                strokeWidth={1}
                className={cn(
                  isStepFinished(to.step) || to.step.status === "in_review" ? "stroke-foreground/25" : "stroke-foreground/15",
                  liveEdge && "ton-flow-rail-live stroke-foreground/35",
                )}
              />
            );
          })}
        </svg>
        {layout.jobs.map((job) => {
          const p = pos(job);
          return (
            <div
              key={job.step.key}
              className="absolute"
              style={{
                left: p.left,
                top: p.top + (isStepFinished(job.step) ? (g.jobH - g.doneH) / 2 : 0),
                width: p.width,
                height: isStepFinished(job.step) ? g.doneH : g.jobH,
              }}
            >
              <JobNode
                job={job}
                flow={flow}
                selected={selected === job.step.key}
                proposed={proposedKeys.has(job.step.key)}
                onSelect={() => onSelect(job.step.key)}
                now={now}
                draggable={draggable && !isStepFinished(job.step)}
                iconOnly={p.width < 60}
                compact={compact}
              />
            </div>
          );
        })}
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Step drawer                                                                */
/* -------------------------------------------------------------------------- */

function StepDrawer({
  flow,
  step,
  captainId,
  onClose,
  onOpenThread,
  onOpenIssue,
}: {
  flow: Flow;
  step: FlowStep;
  captainId: string;
  onClose: () => void;
  onOpenThread?: (threadId: string) => void;
  onOpenIssue?: (ref: { id: string; code: string }) => void;
}) {
  const sendTurn = useSendTurn();
  const [text, setText] = React.useState("");
  const live = isStepLive(step);
  const now = useNow(1000, live);
  const ms = stepElapsedMs(step, now);
  const toCrew = step.thread && !step.thread.archived ? step.thread : null;
  const send = () => {
    const body = text.trim();
    if (!body) return;
    const threadId = toCrew?.id ?? captainId;
    const message = toCrew ? body : `About ${flow.code} · ${step.key} (${step.title}): ${body}`;
    sendTurn.mutate(
      { threadId, input: { message } },
      {
        onSuccess: () => {
          setText("");
          toast.success(toCrew ? `Sent to ${toCrew.code ?? "crew"}` : "Sent to the captain");
        },
        onError: (err) => toast.error(err.message || "Send failed"),
      },
    );
  };
  return (
    <section
      data-slot="flow-step-drawer"
      className={cn(
        "ton-row-enter flex flex-col gap-3 rounded-xl px-3 py-3",
        step.status === "needs_you" ? "bg-destructive/[0.045] shadow-[inset_2px_0_0_var(--destructive)]" : "bg-secondary/45",
      )}
    >
      <div className="flex items-start gap-2.5">
        <span className="mt-0.5">
          <StepGlyph step={step} />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="text-label font-medium text-foreground">{step.title}</span>
          <span className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-caption text-muted-foreground-2">
            <span>{stepStateLabel(step)}</span>
            {ms > 0 && (
              <span className="inline-flex items-center gap-1">
                {live && <DotGridLoader size={9} label="Running" className="text-foreground/60" />}
                <DurationRoll ms={ms} className="text-caption" />
              </span>
            )}
            {step.waiting && step.after.length > 0 && <span>after {step.after.join(", ")}</span>}
          </span>
        </div>
        <button
          type="button"
          onClick={onClose}
          aria-label="Close step"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-card-hover hover:text-foreground"
        >
          <X className="size-3.5" />
        </button>
      </div>
      {step.note && <p className="pl-[26px] text-caption text-foreground/85">{step.note}</p>}
      {(step.thread || step.issue || step.prs?.length) && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 pl-[26px]">
          {step.thread && (
            <button
              type="button"
              onClick={() => onOpenThread?.(step.thread!.id)}
              className="inline-flex min-w-0 items-center gap-1.5 text-caption text-foreground/85 hover:text-foreground"
            >
              <MessageSquare className="size-3 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />
              <span className={META}>{step.thread.code}</span>
              <span className="truncate">{step.thread.title}</span>
              <ArrowUpRight className="size-3 shrink-0 text-muted-foreground-3" />
            </button>
          )}
          {step.issue && (
            <button
              type="button"
              onClick={() => onOpenIssue?.({ id: step.issue!.id, code: step.issue!.code })}
              className="inline-flex items-center gap-1.5 text-caption text-foreground/85 hover:text-foreground"
            >
              <IssueStatusIcon status={step.issue.needsYou ? "needs_you" : step.issue.status} size={12} />
              <span className={META}>{step.issue.code}</span>
              {(step.issue.subIssueCount ?? 0) > 0 && (
                <span className={META}>
                  {step.issue.subIssueDoneCount ?? 0}/{step.issue.subIssueCount}
                </span>
              )}
            </button>
          )}
          {step.prs?.map((pr) => (
            <a
              key={pr.url}
              href={pr.url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-caption text-foreground/85 hover:text-foreground"
            >
              <GitPullRequest className="size-3 text-success" />
              <span className={META}>#{pr.number}</span>
            </a>
          ))}
        </div>
      )}
      {!isStepFinished(step) && (
        <div className="ml-[26px] flex items-end gap-2 rounded-lg border-[0.5px] border-border-2 bg-background px-2.5 py-1.5">
          <CornerDownRight className="mb-1 size-3 shrink-0 text-muted-foreground-3" />
          <textarea
            rows={1}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                send();
              }
            }}
            placeholder={
              toCrew
                ? step.status === "needs_you"
                  ? `Answer ${toCrew.code ?? "the crew"}…`
                  : `Message ${toCrew.code ?? "crew"} without interrupting…`
                : "Tell the captain about this step…"
            }
            className="min-h-6 min-w-0 flex-1 resize-none bg-transparent py-0.5 text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
          />
        </div>
      )}
    </section>
  );
}

/* -------------------------------------------------------------------------- */
/* Now: the plan in words                                                     */
/* -------------------------------------------------------------------------- */

/** A short list of titles, each one opens its step (used for "Up next" and "Done"). */
function StepNames({ steps, onSelect }: { steps: FlowStep[]; onSelect: (key: string) => void }) {
  return (
    <span className="min-w-0">
      {steps.map((s, i) => (
        <React.Fragment key={s.key}>
          {i > 0 && <span className="text-muted-foreground-3"> · </span>}
          <button
            type="button"
            onClick={() => onSelect(s.key)}
            className={cn("text-left transition-colors hover:text-foreground", s.status === "cancelled" && "line-through decoration-muted-foreground-3")}
          >
            {s.title}
          </button>
        </React.Fragment>
      ))}
    </span>
  );
}

/**
 * The graph shows the shape; this says what is happening in words. Open steps get a row each
 * (title, the crew's latest note, who is on it, how long it has run); steps behind others and
 * finished steps fold into one line each. The selected step opens in place.
 */
function StepLedger({
  flow,
  selected,
  onSelect,
  drawer,
}: {
  flow: Flow;
  selected?: string;
  onSelect: (key: string) => void;
  drawer: (step: FlowStep) => React.ReactNode;
}) {
  const ordered = React.useMemo(() => topoSteps(flow.steps), [flow.steps]);
  const open = ordered.filter((s) => !isStepFinished(s) && !s.waiting);
  const next = ordered.filter((s) => !isStepFinished(s) && s.waiting);
  const done = ordered.filter((s) => isStepFinished(s));
  const now = useNow(1000, open.some(isStepLive));
  const picked = flow.steps.find((s) => s.key === selected);
  const pickedIn = (group: FlowStep[]) => (picked && group.includes(picked) ? drawer(picked) : null);
  return (
    <section data-slot="flow-step-ledger" className="flex flex-col gap-1">
      <span className="text-caption font-medium text-foreground">Now</span>
      <div className="-mx-3 flex flex-col gap-0.5">
        {open.map((s) => {
          if (s.key === selected) return <React.Fragment key={s.key}>{drawer(s)}</React.Fragment>;
          const live = isStepLive(s);
          const ms = live ? stepElapsedMs(s, now) : 0;
          return (
            <button
              key={s.key}
              type="button"
              data-ledger-step={s.key}
              onClick={() => onSelect(s.key)}
              className="ton-row-enter flex w-full items-start gap-2.5 rounded-lg px-3 py-1.5 text-left outline-none transition-colors hover:bg-secondary/40 focus-visible:bg-secondary/40"
            >
              <span className="mt-[2px]">
                <StepGlyph step={s} />
              </span>
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className={cn("truncate text-label", s.status === "needs_you" ? "font-medium text-foreground" : "text-foreground/90")}>
                  {s.title}
                </span>
                {s.note && <span className="truncate text-caption text-muted-foreground-2">{s.note}</span>}
              </span>
              <span className="mt-[2px] flex shrink-0 items-center gap-2">
                {s.thread?.code && <span className={META}>{s.thread.code}</span>}
                {live && ms > 0 && (
                  <span className="inline-flex items-center gap-1">
                    <DotGridLoader size={8} label="Running" className="text-foreground/55" />
                    <DurationRoll ms={ms} className="text-[11px] text-muted-foreground-2" />
                  </span>
                )}
              </span>
            </button>
          );
        })}
        {next.length > 0 && (
          <div className="flex items-start gap-2.5 px-3 py-1.5 text-caption text-muted-foreground-2">
            <span className="mt-[1px] opacity-45">
              <IssueStatusIcon status="todo" size={14} />
            </span>
            <span className="min-w-0">
              <span className="text-muted-foreground-3">Up next </span>
              <StepNames steps={next} onSelect={onSelect} />
            </span>
          </div>
        )}
        {pickedIn(next)}
        {done.length > 0 && (
          <div className="flex items-start gap-2.5 px-3 py-1.5 text-caption text-muted-foreground-2">
            <span className="mt-[1px]">
              <IssueStatusIcon status="done" size={14} />
            </span>
            <span className="min-w-0">
              <span className="text-muted-foreground-3">Done </span>
              <StepNames steps={done} onSelect={onSelect} />
            </span>
          </div>
        )}
        {pickedIn(done)}
      </div>
    </section>
  );
}

/* -------------------------------------------------------------------------- */
/* Proposals                                                                  */
/* -------------------------------------------------------------------------- */

function ProposalQueue({ flow }: { flow: Flow }) {
  const decide = useDecideFlowProposal();
  const proposals = flow.proposals ?? [];
  if (proposals.length === 0) return null;
  const act = (p: FlowProposal, accept: boolean) =>
    decide.mutate(
      { id: flow.id, proposalId: p.id, accept },
      { onError: (err) => toast.error(err.message || "Could not update the proposal") },
    );
  return (
    <section data-slot="flow-proposals" className="flex flex-col gap-1">
      <span className="flex items-center gap-2 text-caption font-medium text-foreground">
        Plan changes
        <span className="font-normal text-muted-foreground-2 tabular-nums">{proposals.length}</span>
        <span className="font-normal text-muted-foreground-3">· crew propose, the captain applies</span>
      </span>
      {proposals.map((p) => (
        <div key={p.id} className="group/prop flex items-start gap-3 rounded-lg py-2 pr-1 transition-colors">
          <span className="mt-[3px] size-1.5 shrink-0 rounded-full bg-muted-foreground-2" aria-hidden="true" />
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-label text-foreground">{p.summary}</span>
            {p.detail && <span className="text-caption text-muted-foreground-2">{p.detail}</span>}
            <span className={META}>
              {p.fromThreadCode || p.fromName || p.fromKind} · {formatRelativeTime(p.createdAt)}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1 opacity-70 transition-opacity group-hover/prop:opacity-100">
            <button
              type="button"
              onClick={() => act(p, false)}
              className="h-7 rounded-md px-2.5 text-caption text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
            >
              Decline
            </button>
            <button
              type="button"
              onClick={() => act(p, true)}
              className="h-7 rounded-md border-[0.5px] border-border-2 bg-button px-2.5 text-caption font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
            >
              Accept
            </button>
          </div>
        </div>
      ))}
    </section>
  );
}

/* -------------------------------------------------------------------------- */
/* Situation line                                                             */
/* -------------------------------------------------------------------------- */

/**
 * The answer to "what is going on?" in one line, above everything: requests in flight, how
 * many need the owner, how much crew is working right now, and pending plan changes.
 */
function SituationLine({ flows, onJumpToNeedsYou }: { flows: Flow[]; onJumpToNeedsYou?: () => void }) {
  const active = flows.filter((f) => f.state === "active");
  const needs = active.reduce((n, f) => n + f.progress.needsYou, 0);
  const working = active.reduce((n, f) => n + f.steps.filter(isStepLive).length, 0);
  const proposals = active.reduce((n, f) => n + (f.proposals?.length ?? 0), 0);
  return (
    <p data-slot="flows-situation" className="text-label leading-5 text-muted-foreground-1">
      <span className="font-medium text-foreground tabular-nums">{active.length}</span> in flight
      {needs > 0 && (
        <>
          <span className="text-muted-foreground-3"> · </span>
          <button type="button" onClick={onJumpToNeedsYou} className="font-medium text-destructive tabular-nums hover:underline">
            {needs} {needs === 1 ? "needs" : "need"} you
          </button>
        </>
      )}
      {working > 0 && (
        <>
          <span className="text-muted-foreground-3"> · </span>
          <span className="inline-flex items-center gap-1 tabular-nums">
            <DotGridLoader size={9} label="Working" className="text-foreground/55" />
            {working} crew at work
          </span>
        </>
      )}
      {proposals > 0 && (
        <>
          <span className="text-muted-foreground-3"> · </span>
          <span className="tabular-nums">
            {proposals} plan {proposals === 1 ? "change waits" : "changes wait"} for the captain
          </span>
        </>
      )}
    </p>
  );
}

/* -------------------------------------------------------------------------- */
/* Run view                                                                   */
/* -------------------------------------------------------------------------- */

function RunHeader({ flow, onJumpToRequest }: { flow: Flow; onJumpToRequest?: (flow: Flow) => void }) {
  const status = flowRunStatus(flow);
  const live = flow.steps.some(isStepLive);
  const now = useNow(1000, flow.state === "active");
  const counts = flowCountParts(flow);
  const by = flow.request.integration && flow.request.threadTitle ? flow.request.threadTitle : "You";
  return (
    <header className="flex flex-col gap-2.5">
      <div className="flex items-start gap-2.5">
        <span className="mt-[3px]">
          <IssueStatusIcon status={status} size={15} />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <h2 className="text-[15px] leading-5 font-semibold text-foreground">{flow.title}</h2>
          <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-caption text-muted-foreground-2">
            <span className={META}>{flow.code}</span>
            <span aria-hidden="true">·</span>
            <span className="tabular-nums">{flowDoneLabel(flow)} steps</span>
            {counts.map((c) => (
              <React.Fragment key={c}>
                <span aria-hidden="true">·</span>
                <span className={cn(c.includes("needs you") && "font-medium text-destructive")}>{c}</span>
              </React.Fragment>
            ))}
            <span aria-hidden="true">·</span>
            <span className="inline-flex items-center gap-1">
              {live && <DotGridLoader size={9} label="Running" className="text-foreground/60" />}
              {flow.state === "active" ? "open" : flow.state} <DurationRoll ms={flowElapsedMs(flow, now)} className="text-caption" />
            </span>
          </span>
        </div>
      </div>
      {flow.request.text && (
        <button
          type="button"
          disabled={!onJumpToRequest || !flow.request.threadId}
          onClick={() => onJumpToRequest?.(flow)}
          title={flow.request.threadId ? "Go to the message" : undefined}
          className="ml-[26px] flex min-w-0 items-start gap-2 rounded-md text-left text-caption text-muted-foreground-1 outline-none transition-colors hover:text-foreground disabled:hover:text-muted-foreground-1"
        >
          <Quote className="mt-0.5 size-3 shrink-0 -scale-x-100 text-muted-foreground-3" aria-hidden="true" />
          <span className="min-w-0 line-clamp-2">
            {flow.request.text}
            <span className="text-muted-foreground-3">
              {" "}— {by}
              {flow.request.at ? `, ${formatRelativeTime(flow.request.at)}` : ""}
            </span>
          </span>
        </button>
      )}
      {flow.summary && <p className="ml-[26px] text-caption text-foreground/80">{flow.summary}</p>}
    </header>
  );
}

/** Every active run as one compact Actions-style row: title, quote, the job graph. */
function AllRuns({
  flows,
  sensors,
  onDragStart,
  onDragEnd,
  onDragCancel,
  dragging,
  onOpen,
}: {
  flows: Flow[];
  sensors: ReturnType<typeof useSensors>;
  onDragStart: (e: DragStartEvent) => void;
  onDragEnd: (e: DragEndEvent) => void;
  onDragCancel: () => void;
  dragging: FlowStep | null;
  onOpen: (code: string, stepKey?: string) => void;
}) {
  return (
    <DndContext sensors={sensors} collisionDetection={pointerWithin} onDragStart={onDragStart} onDragEnd={onDragEnd} onDragCancel={onDragCancel}>
      <div data-slot="flows-all" className="flex flex-col divide-y-[0.5px] divide-border-1">
        {flows.map((f) => {
          const status = flowRunStatus(f);
          const proposals = f.proposals?.length ?? 0;
          return (
            <section key={f.id} data-run-row={f.code} className="flex flex-col gap-3 py-5 first:pt-1">
              <button type="button" onClick={() => onOpen(f.code)} className="group/row flex min-w-0 items-start gap-2.5 text-left">
                <span className="mt-[2px]">
                  <IssueStatusIcon status={status} size={14} />
                </span>
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="truncate text-label font-medium text-foreground group-hover/row:underline">{f.title}</span>
                    {f.progress.needsYou > 0 && (
                      <span className="shrink-0 text-caption font-medium text-destructive tabular-nums">{f.progress.needsYou} need you</span>
                    )}
                    {proposals > 0 && (
                      <span className="shrink-0 text-caption text-muted-foreground-2 tabular-nums">
                        · {proposals} proposal{proposals === 1 ? "" : "s"}
                      </span>
                    )}
                    <span className="ml-auto shrink-0">
                      <RunProgress flow={f} />
                    </span>
                  </span>
                  {f.request.text && (
                    <span className="truncate text-caption text-muted-foreground-2" title={f.request.text}>
                      “{f.request.text}”
                    </span>
                  )}
                </span>
              </button>
              <div className="pl-[24px]">
                <JobGraph
                  flow={f}
                  onSelect={(key) => onOpen(f.code, key)}
                  proposedKeys={new Set((f.proposals ?? []).map((p) => p.stepKey).filter((k): k is string => Boolean(k)))}
                  draggable
                  compact
                />
              </div>
            </section>
          );
        })}
      </div>
      <DragOverlay dropAnimation={null}>
        {dragging && (
          <div className="flex h-8 w-max items-center gap-2 rounded-lg border-[0.5px] border-dashed border-muted-foreground-2 bg-background px-3 text-label font-medium text-foreground">
            <StepGlyph step={dragging} size={13} />
            {dragging.title}
          </div>
        )}
      </DragOverlay>
    </DndContext>
  );
}

export interface FlowsTabProps {
  captainId: string;
  /** Open a crew thread. */
  onOpenThread?: (threadId: string) => void;
  /** Open an issue tab. */
  onOpenIssue?: (ref: { id: string; code: string }) => void;
  /** Scroll to the owner's message a flow answers. */
  onJumpToRequest?: (flow: Flow) => void;
  /** Initially selected flow (a deep link or "open as tab"). */
  initialFlow?: string;
}

/**
 * The captain's Flows tab: a GitHub-Actions-style view of every request — run list, run
 * header with the owner's quote, the job graph with `needs:` connectors and issue-status
 * glyphs, a step drawer, and the plan changes crew proposed. Dragging a job onto another
 * proposes "do it after that one" to the captain; the plan only changes when they accept.
 */
export function FlowsTab({ captainId, onOpenThread, onOpenIssue, onJumpToRequest, initialFlow }: FlowsTabProps): React.JSX.Element {
  const query = useFlows({ captainId, state: "all", limit: 60 });
  const ordered = React.useMemo(() => orderFlows(query.data ?? []), [query.data]);
  const all = React.useMemo(() => [...ordered.active, ...ordered.finished], [ordered]);
  const [selectedCode, setSelectedCode] = React.useState<string | undefined>(initialFlow);
  const flow = all.find((f) => f.code === selectedCode || f.id === selectedCode) ?? all[0];
  const [selectedStep, setSelectedStep] = React.useState<string | undefined>();
  const [menuOpen, setMenuOpen] = React.useState(false);
  /** "run": one flow in focus; "all": every active flow as a compact pipeline row. */
  const [view, setView] = React.useState<"run" | "all">("run");
  const [ref, width] = useWidth<HTMLDivElement>();
  const narrow = width > 0 && width < NARROW;
  const propose = useProposeFlowChange();
  const [dragging, setDragging] = React.useState<FlowStep | null>(null);
  const sensors = useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 6 } }));

  // Open on the step that needs the owner, if any.
  React.useEffect(() => {
    if (!flow) return;
    setSelectedStep((cur) => {
      if (cur && flow.steps.some((s) => s.key === cur)) return cur;
      return flow.steps.find((s) => s.status === "needs_you")?.key;
    });
  }, [flow]);

  const proposedKeys = React.useMemo(
    () => new Set((flow?.proposals ?? []).map((p) => p.stepKey).filter((k): k is string => Boolean(k))),
    [flow],
  );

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
        input: {
          kind: "reorder",
          summary: `Do “${from.step.title}” after “${to.step.title}”`,
          stepKey: from.step.key,
          spec: { steps: [{ key: from.step.key, after }] },
        },
      },
      {
        onSuccess: () => toast.success("Proposed to the captain"),
        onError: (err) => toast.error(err.message || "Could not propose the change"),
      },
    );
  };

  if (query.isLoading) {
    return (
      <div className="flex min-h-0 flex-1 gap-6 px-5 py-5" aria-hidden="true">
        <div className="hidden w-60 flex-col gap-3 md:flex">
          {Array.from({ length: 4 }, (_, i) => (
            <Skeleton key={i} className="h-14 w-full rounded-md" />
          ))}
        </div>
        <div className="flex flex-1 flex-col gap-4">
          <Skeleton className="h-5 w-1/3 rounded-[3px]" />
          <Skeleton className="h-3 w-1/2 rounded-[3px]" />
          <Skeleton className="mt-6 h-40 w-full rounded-lg" />
        </div>
      </div>
    );
  }
  if (!flow) {
    return (
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 px-8 text-center">
        <span className="text-label font-medium text-foreground">No flows yet</span>
        <span className="max-w-sm text-caption text-muted-foreground-2">
          When a request splits into several steps or parallel crew, the captain draws it here with{" "}
          <span className="font-mono text-[11px]">ton flows create</span>.
        </span>
      </div>
    );
  }

  const select = (code: string) => {
    setSelectedCode(code);
    setSelectedStep(undefined);
    setMenuOpen(false);
    setView("run");
  };

  return (
    <div ref={ref} data-slot="flows-tab" className="flex min-h-0 flex-1 overflow-hidden">
      {!narrow && (
        <aside className="no-scrollbar w-64 shrink-0 overflow-y-auto border-r-[0.5px] border-border-1 px-2 py-4">
          <RunList flows={ordered} selected={flow.code} onSelect={select} />
        </aside>
      )}
      <main className="min-w-0 flex-1 overflow-y-auto">
        <div className={cn("mx-auto flex max-w-[1080px] flex-col gap-7", narrow ? "px-4 py-4" : "px-8 py-6")}>
          <div className="flex items-center gap-3">
            <SituationLine
              flows={all}
              onJumpToNeedsYou={() => {
                const target = ordered.active.find((f) => f.progress.needsYou > 0);
                if (!target) return;
                setSelectedCode(target.code);
                setSelectedStep(target.steps.find((s) => s.status === "needs_you")?.key);
                setView("run");
              }}
            />
            <div role="tablist" aria-label="View" className="ml-auto flex shrink-0 items-center gap-0.5 rounded-md bg-secondary/50 p-0.5">
              {(["run", "all"] as const).map((v) => (
                <button
                  key={v}
                  type="button"
                  role="tab"
                  aria-selected={view === v}
                  onClick={() => setView(v)}
                  className={cn(
                    "h-6 rounded-[5px] px-2 text-micro font-medium transition-colors",
                    view === v ? "bg-background text-foreground shadow-plate" : "text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  {v === "run" ? "Focus" : "All"}
                </button>
              ))}
            </div>
          </div>
          {view === "all" && (
            <AllRuns
              flows={ordered.active}
              sensors={sensors}
              onDragStart={onDragStart}
              onDragEnd={onDragEnd}
              onDragCancel={() => setDragging(null)}
              dragging={dragging}
              onOpen={(code, key) => {
                select(code);
                setSelectedStep(key);
              }}
            />
          )}
          {view === "run" && narrow && (
            <div className="-mx-4 flex flex-col gap-1">
              <div role="tablist" aria-label="Flows" className="no-scrollbar flex gap-1 overflow-x-auto px-4">
                {ordered.active.map((f) => {
                  const status = flowRunStatus(f);
                  const on = f.code === flow.code;
                  return (
                    <button
                      key={f.id}
                      type="button"
                      role="tab"
                      aria-selected={on}
                      onClick={() => select(f.code)}
                      title={f.title}
                      className={cn(
                        "flex h-8 max-w-[200px] shrink-0 items-center gap-1.5 rounded-md px-2.5 text-caption transition-colors",
                        on ? "bg-secondary text-foreground" : "text-muted-foreground-1 hover:bg-secondary/50 hover:text-foreground",
                      )}
                    >
                      <IssueStatusIcon status={status} size={12} />
                      <span className="truncate">{f.title}</span>
                    </button>
                  );
                })}
                {ordered.finished.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setMenuOpen((v) => !v)}
                    aria-expanded={menuOpen}
                    className="flex h-8 shrink-0 items-center gap-1 rounded-md px-2 text-caption text-muted-foreground-2 hover:text-foreground"
                  >
                    Finished <span className="tabular-nums">{ordered.finished.length}</span>
                  </button>
                )}
              </div>
              {menuOpen && (
                <div className="mx-2 rounded-lg bg-secondary/30 p-1">
                  <RunList flows={{ active: [], finished: ordered.finished }} selected={flow.code} onSelect={select} />
                </div>
              )}
            </div>
          )}
          {view === "run" && <RunHeader flow={flow} onJumpToRequest={onJumpToRequest} />}
          {view === "run" && (
          <DndContext sensors={sensors} collisionDetection={pointerWithin} onDragStart={onDragStart} onDragEnd={onDragEnd} onDragCancel={() => setDragging(null)}>
            <JobGraph
              flow={flow}
              selected={selectedStep}
              onSelect={(key) => setSelectedStep((cur) => (cur === key ? undefined : key))}
              proposedKeys={proposedKeys}
              draggable={flow.state === "active"}
            />
            <DragOverlay dropAnimation={null}>
              {dragging && (
                <div className="flex h-9 w-max items-center gap-2 rounded-lg border-[0.5px] border-dashed border-muted-foreground-2 bg-background px-3 text-label font-medium text-foreground">
                  <StepGlyph step={dragging} size={13} />
                  {dragging.title}
                  <span className="text-caption font-normal text-muted-foreground-2">· drop on a step to do it after</span>
                </div>
              )}
            </DragOverlay>
          </DndContext>
          )}
          {view === "run" && (
            <StepLedger
              flow={flow}
              selected={selectedStep}
              onSelect={(key) => setSelectedStep((cur) => (cur === key ? undefined : key))}
              drawer={(s) => (
                <StepDrawer
                  key={s.key}
                  flow={flow}
                  step={s}
                  captainId={captainId}
                  onClose={() => setSelectedStep(undefined)}
                  onOpenThread={onOpenThread}
                  onOpenIssue={onOpenIssue}
                />
              )}
            />
          )}
          {view === "run" && <ProposalQueue flow={flow} />}
        </div>
      </main>
    </div>
  );
}
