import * as React from "react";
import { useFlows, type Flow } from "@ton618/core";
import { DotGridLoader, Skeleton } from "@ton618/ui";
import { applyFlowOrder, orderFlows } from "./flow-model";
import { useCaptainPRIndex } from "./flow-hover";
import { useWorkingStepCount } from "./flow-live";
import { FlowRuns } from "./flow-runs";
import { PanelScrollArea } from "./panel-scroll-area";
import type { IssueTabRef } from "./workspace-panel-store";

const ORDER_KEY = (captainId: string) => `ton618.flows-order.${captainId}`;

/** The owner's run order for one captain (a view preference; never changes a plan). */
function useFlowOrder(captainId: string): [string[] | undefined, (codes: string[]) => void] {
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

/** Active (owner-ordered) and finished flows for a captain, plus the order setter. */
export function useCaptainFlows(captainId: string, state: "active" | "all" = "all") {
  const query = useFlows({ captainId, state, limit: 60 }, { retry: (n, err) => n < 2 && !/404/.test(err.message) });
  const [order, saveOrder] = useFlowOrder(captainId);
  const ordered = React.useMemo(() => {
    const { active, finished } = orderFlows(query.data ?? []);
    return { active: applyFlowOrder(active, order), finished };
  }, [query.data, order]);
  return { query, ...ordered, saveOrder };
}

/** "4 need you · ⠿ 4 jobs running · 2 proposals for Atlas" — zero parts drop out. */
export function FlowsSituation({ flows, captainName }: { flows: Flow[]; captainName: string }): React.JSX.Element {
  const needsYou = flows.reduce((n, f) => n + f.progress.needsYou, 0);
  const running = useWorkingStepCount(flows);
  const proposals = flows.reduce((n, f) => n + (f.proposals?.length ?? 0), 0);
  const parts = [
    needsYou > 0 ? (
      <span key="n" data-slot="flows-needs-you" className="font-medium text-foreground">
        {needsYou} need{needsYou === 1 ? "s" : ""} you
      </span>
    ) : null,
    running > 0 ? (
      <span key="r" data-slot="flows-running" className="inline-flex items-baseline gap-1.5">
        <DotGridLoader size={9} label="Working" className="shrink-0 self-center text-muted-foreground-2" />
        {running} {running === 1 ? "job" : "jobs"} running
      </span>
    ) : null,
    proposals > 0 ? (
      <span key="p">
        {proposals} {proposals === 1 ? "proposal" : "proposals"} for {captainName}
      </span>
    ) : null,
  ].filter(Boolean);
  return (
    <span className="text-caption text-muted-foreground-2 tabular-nums">
      {parts.map((el, i) => (
        <React.Fragment key={i}>
          {i > 0 && " · "}
          {el}
        </React.Fragment>
      ))}
    </span>
  );
}

export interface FlowsTabProps {
  captainId: string;
  captainName?: string;
  /** Open a crew thread. */
  onOpenThread?: (threadId: string) => void;
  /** Open an issue in its own panel tab (from a step's hover). */
  onOpenIssue?: (issue: IssueTabRef) => void;
  /** Kept for deep links from Overview; the run list shows every request at once. */
  initialFlow?: string;
  initialStep?: string;
}

/**
 * The captain's Flows tab: every request as a GitHub-Actions-style run. Drag a run to set
 * priority, drag a job into another stage to propose the move (the captain applies it), and
 * hover a run or a job for the details (crew, issue, PR state and checks).
 */
export function FlowsTab({ captainId, captainName = "the captain", onOpenThread, onOpenIssue, initialFlow }: FlowsTabProps): React.JSX.Element {
  const { query, active, finished, saveOrder } = useCaptainFlows(captainId);
  const prIndex = useCaptainPRIndex(captainId);
  const scroller = React.useRef<HTMLDivElement>(null);
  // A deep link (from Overview) scrolls its run into view once.
  React.useEffect(() => {
    if (!initialFlow || query.isLoading) return;
    scroller.current?.querySelector(`[data-run="${initialFlow}"]`)?.scrollIntoView({ block: "start" });
  }, [initialFlow, query.isLoading]);

  if (query.isLoading) {
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-6 px-6 py-6" aria-hidden="true">
        <Skeleton className="h-5 w-56 rounded-[3px]" />
        {Array.from({ length: 3 }, (_, i) => (
          <div key={i} className="flex gap-6">
            <div className="flex w-[232px] shrink-0 flex-col gap-1.5">
              <Skeleton className="h-4 w-40 rounded-[3px]" />
              <Skeleton className="h-3 w-48 rounded-[3px]" />
              <Skeleton className="h-3 w-24 rounded-[3px]" />
            </div>
            <Skeleton className="h-[30px] flex-1 rounded-md" />
          </div>
        ))}
      </div>
    );
  }
  if (active.length + finished.length === 0) {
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
  return (
    <PanelScrollArea>
      <div ref={scroller} data-slot="flows-tab" className="flex flex-col gap-3 px-4 pt-5 pb-8">
        <header className="flex flex-wrap items-baseline gap-x-3 gap-y-1 px-3">
          <h2 className="text-[15px] leading-6 font-semibold tracking-[-0.01em] text-foreground">Flows</h2>
          <FlowsSituation flows={active} captainName={captainName} />
        </header>
        <FlowRuns
          captainName={captainName}
          active={active}
          finished={finished}
          prIndex={prIndex}
          onReorder={saveOrder}
          onOpenThread={onOpenThread}
          onOpenIssue={onOpenIssue}
        />
      </div>
    </PanelScrollArea>
  );
}
