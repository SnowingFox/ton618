import * as React from "react";
import type { Flow } from "@ton618/core";
import { Pressable, Skeleton } from "@ton618/ui";
import { OverviewOpenAction, OverviewSection } from "./overview-section";
import { useCaptainPRIndex } from "./flow-hover";
import { FlowRuns } from "./flow-runs";
import { useCaptainFlows } from "./flows-tab";
import type { IssueTabRef } from "./workspace-panel-store";

/** Runs shown on Overview; the rest are one click away in the Flows tab. */
const OVERVIEW_RUNS = 1;

/**
 * Flows on the captain Overview: the top run as an Actions pipeline (a small part of the
 * Flows tab) and a way into the tab. Hidden when the captain has never drawn a flow. An
 * outcome's task plan is left out: the Outcome row above already shows its progress (TON-182).
 */
export function FlowsSummaryRow({
  captainId,
  captainName = "the captain",
  onOpen,
  onOpenThread,
  onOpenIssue,
}: {
  captainId: string;
  captainName?: string;
  /** Open the Flows tab (optionally on one request and step). */
  onOpen: (flowCode?: string, stepKey?: string) => void;
  onOpenThread?: (threadId: string) => void;
  /** Open a step's issue in its own panel tab (from the step hover). */
  onOpenIssue?: (issue: IssueTabRef) => void;
  onJumpToRequest?: (flow: Flow) => void;
}) {
  const { query, active: all, saveOrder } = useCaptainFlows(captainId, "active");
  const active = React.useMemo(() => all.filter((f) => !f.outcomeCode), [all]);
  const prIndex = useCaptainPRIndex(captainId);
  if (query.error || (!query.isLoading && active.length === 0)) return null;
  const more = active.length - OVERVIEW_RUNS;
  return (
    <OverviewSection
      data-slot="flows-overview"
      data-section="flows"
      label="Flows"
      count={query.isLoading ? null : active.length}
      actions={<OverviewOpenAction label="Open all flows" onOpen={() => onOpen()} />}
    >
      {query.isLoading ? (
        <div className="flex flex-col gap-1.5 px-2 py-1.5" aria-hidden="true">
          <Skeleton className="ml-6 h-4 w-40 rounded-[3px]" />
          <Skeleton className="ml-6 h-3 w-32 rounded-[3px]" />
          <Skeleton className="h-10 w-full rounded-md" />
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
            onOpenIssue={onOpenIssue}
            limit={OVERVIEW_RUNS}
            onOpenStep={(code, key) => onOpen(code, key)}
          />
          {more > 0 && (
            <Pressable
              type="button"
              onClick={() => onOpen()}
              className="self-start rounded-md px-2 py-1 text-caption text-muted-foreground-2 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/40"
            >
              {more} more in Flows
            </Pressable>
          )}
        </>
      )}
    </OverviewSection>
  );
}
