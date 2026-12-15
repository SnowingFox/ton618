import * as React from "react";
import { Maximize2, Quote } from "lucide-react";
import { useFlows, type Flow } from "@ton618/core";
import { Dialog, DialogContent, DialogTitle, DotGridLoader, DurationRoll, Skeleton, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { useNow } from "../machines/use-live-ui";
import { applyFlowOrder, flowElapsedMs, isStepLive, orderFlows } from "./flow-model";
import { FlowCanvas } from "./flow-canvas";
import { useCaptainPRIndex } from "./flow-hover";
import { FlowSections } from "./flow-sections";
import { FlowStrip, FlowStripSkeleton, STRIP_SIZE, STRIP_SIZE_SMALL, useFlowOrder } from "./flow-strip";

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

/** Active (owner-ordered) and finished flows for a captain, plus the strip order setter. */
export function useCaptainFlows(captainId: string, state: "active" | "all" = "all") {
  const query = useFlows({ captainId, state, limit: 60 }, { retry: (n, err) => n < 2 && !/404/.test(err.message) });
  const [order, saveOrder] = useFlowOrder(captainId);
  const ordered = React.useMemo(() => {
    const { active, finished } = orderFlows(query.data ?? []);
    return { active: applyFlowOrder(active, order), finished };
  }, [query.data, order]);
  return { query, ...ordered, saveOrder };
}

/* -------------------------------------------------------------------------- */
/* Situation line + quote                                                     */
/* -------------------------------------------------------------------------- */

function SituationLine({ flows, onJumpToNeedsYou }: { flows: Flow[]; onJumpToNeedsYou?: () => void }) {
  const needs = flows.reduce((n, f) => n + f.progress.needsYou, 0);
  const working = flows.reduce((n, f) => n + f.steps.filter(isStepLive).length, 0);
  return (
    <p data-slot="flows-situation" className="truncate text-caption text-muted-foreground-1">
      <span className="font-medium text-foreground tabular-nums">{flows.length}</span> in flight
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
            <DotGridLoader size={8} label="Working" className="text-foreground/55" />
            {working} crew at work
          </span>
        </>
      )}
    </p>
  );
}

function QuoteLine({ flow, onJumpToRequest }: { flow: Flow; onJumpToRequest?: (flow: Flow) => void }) {
  const now = useNow(1000, flow.state === "active");
  const by = flow.request.integration && flow.request.threadTitle ? flow.request.threadTitle : "You";
  return (
    <div data-slot="flow-quote" className="flex min-w-0 flex-col gap-1">
      <button
        type="button"
        disabled={!onJumpToRequest || !flow.request.threadId}
        onClick={() => onJumpToRequest?.(flow)}
        title={flow.request.threadId ? "Go to the message" : undefined}
        className="flex min-w-0 items-start gap-2 text-left text-label text-foreground/90 outline-none transition-colors hover:text-foreground disabled:hover:text-foreground/90"
      >
        <Quote className="mt-[3px] size-3 shrink-0 -scale-x-100 text-muted-foreground-3" aria-hidden="true" />
        <span className="line-clamp-2 min-w-0">
          {flow.request.text || flow.title}
          <span className="text-caption text-muted-foreground-3">
            {" "}— {by}
            {flow.request.at ? `, ${formatRelativeTime(flow.request.at)}` : ""}
            {" · "}
            {flow.state === "active" ? "open " : `${flow.state} · `}
            <DurationRoll ms={flowElapsedMs(flow, now)} className="text-caption" />
          </span>
        </span>
      </button>
      {flow.summary && <p className="pl-5 text-caption text-muted-foreground-2">{flow.summary}</p>}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Body: strip → quote → canvas → sections (tab and fullscreen share it)      */
/* -------------------------------------------------------------------------- */

interface BodyProps {
  captainId: string;
  captainName?: string;
  active: Flow[];
  finished: Flow[];
  saveOrder: (codes: string[]) => void;
  selectedCode?: string;
  onSelectCode: (code: string) => void;
  selectedStep?: string;
  onSelectStep: (key: string | undefined) => void;
  onOpenThread?: (threadId: string) => void;
  onJumpToRequest?: (flow: Flow) => void;
  onExpand?: () => void;
  full?: boolean;
}

function FlowsBody({
  captainId,
  captainName,
  active,
  finished,
  saveOrder,
  selectedCode,
  onSelectCode,
  selectedStep,
  onSelectStep,
  onOpenThread,
  onJumpToRequest,
  onExpand,
  full = false,
}: BodyProps) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const prIndex = useCaptainPRIndex(captainId);
  const all = [...active, ...finished];
  const flow = all.find((f) => f.code === selectedCode) ?? all[0];
  const small = width > 0 && width < 640;
  if (!flow) return null;
  return (
    <div ref={ref} className={cn("flex flex-col", full ? "gap-5" : "gap-4")}>
      <div className="flex items-center gap-3">
        <SituationLine
          flows={active}
          onJumpToNeedsYou={() => {
            const target = active.find((f) => f.progress.needsYou > 0);
            if (!target) return;
            onSelectCode(target.code);
            onSelectStep(target.steps.find((s) => s.status === "needs_you")?.key);
          }}
        />
        {onExpand && (
          <button
            type="button"
            onClick={onExpand}
            aria-label="Open full screen"
            title="Open full screen"
            className="ml-auto inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
          >
            <Maximize2 className="size-3.5" />
          </button>
        )}
      </div>
      <FlowStrip
        captainId={captainId}
        active={active}
        finished={finished}
        selected={flow.code}
        onSelect={(code) => {
          onSelectCode(code);
          onSelectStep(undefined);
        }}
        onReorder={saveOrder}
        onOpenThread={onOpenThread}
        size={small ? STRIP_SIZE_SMALL : STRIP_SIZE}
      />
      <QuoteLine flow={flow} onJumpToRequest={onJumpToRequest} />
      <FlowCanvas
        key={flow.id}
        flow={flow}
        selected={selectedStep}
        onSelect={(key) => onSelectStep(selectedStep === key ? undefined : key)}
        prIndex={prIndex}
        mode={full ? "full" : "inline"}
        small={small}
        className={full ? "h-[min(40vh,380px)] shrink-0 rounded-xl" : undefined}
      />
      <FlowSections
        flow={flow}
        captainId={captainId}
        captainName={captainName}
        selected={selectedStep}
        onSelect={onSelectStep}
        onOpenThread={onOpenThread}
        width={width}
        full={full}
      />
    </div>
  );
}

/** Fullscreen: the same body at full size, with zoom and pan on the canvas. */
export function FlowsFullscreen({ open, onOpenChange, ...props }: BodyProps & { open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flat-overlay flex h-[min(92dvh,960px)] w-[min(94vw,1440px)] max-w-[min(94vw,1440px)] flex-col gap-0 overflow-hidden bg-panel p-0 sm:max-w-[min(94vw,1440px)]">
        <div className="flex h-10 shrink-0 items-center border-b-[0.5px] border-border-1 pr-10 pl-4">
          <DialogTitle className="text-caption font-medium text-foreground">Flows</DialogTitle>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
          <FlowsBody {...props} full />
        </div>
      </DialogContent>
    </Dialog>
  );
}

/* -------------------------------------------------------------------------- */
/* Tab                                                                        */
/* -------------------------------------------------------------------------- */

export interface FlowsTabProps {
  captainId: string;
  captainName?: string;
  /** Open a crew thread. */
  onOpenThread?: (threadId: string) => void;
  /** Scroll to the owner's message a flow answers. */
  onJumpToRequest?: (flow: Flow) => void;
  /** Initially selected flow (a deep link or "open as tab"). */
  initialFlow?: string;
  initialStep?: string;
}

/**
 * The captain's Flows tab, top to bottom: every request as a small card with its real shape
 * (drag to set priority, hover for the whole request); the selected request's ask; its plan
 * on a canvas (hover a job for crew, issue and PR status; drag a job onto another to propose
 * "do it after"); then what waits on the owner, plan changes from crew, and a status board.
 */
export function FlowsTab({ captainId, captainName, onOpenThread, onJumpToRequest, initialFlow, initialStep }: FlowsTabProps): React.JSX.Element {
  const { query, active, finished, saveOrder } = useCaptainFlows(captainId);
  const all = [...active, ...finished];
  const [selectedCode, setSelectedCode] = React.useState<string | undefined>(initialFlow);
  const [selectedStep, setSelectedStep] = React.useState<string | undefined>(initialStep);
  const [full, setFull] = React.useState(false);
  const flow = all.find((f) => f.code === selectedCode || f.id === selectedCode) ?? all[0];

  // Open on the step that needs the owner, once per request.
  const opened = React.useRef<string | undefined>(undefined);
  React.useEffect(() => {
    if (!flow || opened.current === flow.id) return;
    opened.current = flow.id;
    setSelectedStep((cur) => (cur && flow.steps.some((s) => s.key === cur) ? cur : flow.steps.find((s) => s.status === "needs_you")?.key));
  }, [flow]);

  if (query.isLoading) {
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-4 px-4 py-4" aria-hidden="true">
        <Skeleton className="h-4 w-48 rounded-[3px]" />
        <FlowStripSkeleton />
        <Skeleton className="h-4 w-2/3 rounded-[3px]" />
        <Skeleton className="h-48 w-full rounded-xl" />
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
  const body: BodyProps = {
    captainId,
    captainName,
    active,
    finished,
    saveOrder,
    selectedCode: flow.code,
    onSelectCode: setSelectedCode,
    selectedStep,
    onSelectStep: setSelectedStep,
    onOpenThread,
    onJumpToRequest,
  };
  return (
    <div data-slot="flows-tab" className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto max-w-[1080px] px-4 py-4">
        <FlowsBody {...body} onExpand={() => setFull(true)} />
      </div>
      <FlowsFullscreen open={full} onOpenChange={setFull} {...body} />
    </div>
  );
}
