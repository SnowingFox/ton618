import * as React from "react";
import { ChevronRight, Workflow } from "lucide-react";
import type { Flow } from "@ton618/core";
import { Skeleton } from "@ton618/ui";
import { useCaptainPRIndex } from "./flow-hover";
import { FlowRuns } from "./flow-runs";
import { FlowsSituation, useCaptainFlows } from "./flows-tab";

/** Runs shown on Overview; the rest are one click away in the Flows tab. */
const OVERVIEW_RUNS = 2;

/**
 * Flows on the captain Overview: the first runs as Actions pipelines (a small part of the
 * Flows tab), with the situation line and a way into the tab. Hidden when the captain has
 * never drawn a flow.
 */
export function FlowsSummaryRow({
  captainId,
  captainName = "the captain",
  onOpen,
  onOpenThread,
}: {
  captainId: string;
  captainName?: string;
  /** Open the Flows tab (optionally on one request and step). */
  onOpen: (flowCode?: string, stepKey?: string) => void;
  onOpenThread?: (threadId: string) => void;
  onJumpToRequest?: (flow: Flow) => void;
}) {
  const { query, active, saveOrder } = useCaptainFlows(captainId, "active");
  const prIndex = useCaptainPRIndex(captainId);
  if (query.error || (!query.isLoading && active.length === 0)) return null;
  const more = active.length - OVERVIEW_RUNS;
  return (
    <section data-slot="flows-overview" className="flex flex-col gap-0.5">
      <button
        type="button"
        onClick={() => onOpen()}
        className="group/sect flex h-8 w-full shrink-0 cursor-pointer items-center gap-2 rounded-lg bg-secondary/65 pr-1 pl-2.5 text-left text-label font-medium text-foreground transition-colors hover:bg-secondary/90"
      >
        <Workflow className="size-3.5 shrink-0 text-muted-foreground-2" />
        Flows
        {query.isLoading ? <Skeleton className="h-3 w-28" /> : <FlowsSituation flows={active} captainName={captainName} />}
        <ChevronRight className="ml-auto size-3.5 shrink-0 text-muted-foreground-2" />
      </button>
      {query.isLoading ? (
        <div className="flex flex-col gap-4 px-3 py-4" aria-hidden="true">
          {Array.from({ length: OVERVIEW_RUNS }, (_, i) => (
            <div key={i} className="flex flex-col gap-2">
              <Skeleton className="h-4 w-40 rounded-[3px]" />
              <Skeleton className="h-[30px] w-full rounded-md" />
            </div>
          ))}
        </div>
      ) : (
        <>
          <FlowRuns
            captainName={captainName}
            active={active}
            finished={[]}
            prIndex={prIndex}
            onReorder={saveOrder}
            onOpenThread={onOpenThread}
            limit={OVERVIEW_RUNS}
            onOpenStep={(code, key) => onOpen(code, key)}
          />
          {more > 0 && (
            <button
              type="button"
              onClick={() => onOpen()}
              className="self-start rounded-md px-3 py-1 text-caption text-muted-foreground-2 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40"
            >
              {more} more in Flows
            </button>
          )}
        </>
      )}
    </section>
  );
}
