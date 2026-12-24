import * as React from "react";
import { memoryQueryKeys, queryKeys, useCore } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { IssueOverviewRowSkeleton } from "./issue-row";
import { SECTION_BAR } from "./section-bar";

/**
 * The captain Overview's sections each load on their own; drawn as they land, an empty one
 * collapses after paint (a "Needs you" placeholder that disappears, two skeleton rows that become
 * one "Nothing in progress" line), and everything below jumps (TON-345). The Overview instead shows
 * one placeholder until the queries that decide which sections exist and how tall they are have
 * settled, then swaps once. Revisits read the cache and skip the placeholder entirely.
 *
 * The pull requests are not among them: that list waits for GitHub, for seconds (TON-485). Their section always
 * exists and keeps its place itself (overview-pull-requests.tsx).
 *
 * Every key here must be a query that is mounted while the placeholder shows (BotOverview's own
 * hooks, or WorkspacePanel's), or the gate would never open.
 */
export function overviewSectionKeys(
  botId: string,
  opts: { integrations: boolean; drive: boolean },
): (readonly unknown[])[] {
  const keys: (readonly unknown[])[] = [
    queryKeys.issues.list({ captainId: botId, limit: 250 }),
    queryKeys.captains.crew(botId),
    queryKeys.automations.list({ captainId: botId }),
    queryKeys.outcomes.list({ captainId: botId, status: "active" }),
    queryKeys.flows.list({ captainId: botId, state: "active", limit: 60 }),
    memoryQueryKeys.list(botId, { limit: 50 }),
  ];
  if (opts.drive) keys.push(queryKeys.drive.summary(botId));
  // WorkspacePanel mounts the integrations query for captains (its tab badge).
  if (opts.integrations) keys.push(queryKeys.connectors.integrations(botId));
  return keys;
}

type CoreQueryCache = ReturnType<ReturnType<typeof useCore>["queryClient"]["getQueryCache"]>;

/** True while any section query has neither data nor an error yet (or is not in the cache). */
export function overviewIsSettling(cache: CoreQueryCache, keys: readonly (readonly unknown[])[]): boolean {
  return keys.some((key) => {
    const state = cache.find({ queryKey: key, exact: true })?.state;
    return !state || (state.data === undefined && state.status !== "error");
  });
}

/**
 * True until every Overview section query has data or an error. Opens once and stays open: a
 * later refetch or removal never brings the placeholder back.
 */
export function useOverviewSettling(keys: readonly (readonly unknown[])[]): boolean {
  const { queryClient } = useCore();
  const cache = queryClient.getQueryCache();
  const keyId = JSON.stringify(keys);
  const [settling, setSettling] = React.useState(() => overviewIsSettling(cache, keys));
  React.useEffect(() => {
    if (!overviewIsSettling(cache, keys)) {
      setSettling(false);
      return;
    }
    setSettling(true);
    const unsubscribe = cache.subscribe(() => {
      if (overviewIsSettling(cache, keys)) return;
      setSettling(false);
      unsubscribe();
    });
    return unsubscribe;
    // keys are rebuilt each render; keyId tracks their content.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cache, keyId]);
  return settling;
}

/** One placeholder for the whole Overview while its sections settle: section bars + rows. */
export function BotOverviewSkeleton(): React.JSX.Element {
  return (
    <div data-slot="bot-overview-skeleton" aria-busy="true" aria-label="Loading overview" className="flex flex-col gap-3 px-3 py-3">
      {[2, 2, 3].map((rows, section) => (
        <div key={section} className="flex flex-col gap-0.5">
          <div className={cn("flex h-8 items-center gap-1.5 rounded-lg pl-2.5", SECTION_BAR)}>
            <Skeleton className="h-3 w-20 rounded-[3px]" />
            <Skeleton className="h-3 w-4 rounded-[3px]" />
          </div>
          <div className="flex flex-col pt-0.5">
            {Array.from({ length: rows }, (_, i) => (
              <div key={i} className="flex items-start gap-2 px-1.5 py-1.5">
                <Skeleton className="mt-0.5 size-3.5 rounded-full" />
                <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
                  <Skeleton className="h-3 w-3/5 rounded-[3px]" />
                  <Skeleton className="h-2.5 w-2/5 rounded-[3px]" />
                </div>
              </div>
            ))}
          </div>
        </div>
      ))}
    </div>
  );
}

export function CrewThreadRowSkeleton() {
  return (
    <div className="flex items-start gap-2 px-1.5 py-1.5" aria-hidden="true">
      <Skeleton className="mt-0.5 size-3.5 rounded-[3px]" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
        <div className="flex items-center justify-between gap-2">
          <Skeleton className="h-3 w-3/5 rounded-[3px]" />
          <Skeleton className="size-2 rounded-full" />
        </div>
        <div className="flex items-center justify-between gap-2">
          <Skeleton className="h-2.5 w-1/2 rounded-[3px]" />
          <Skeleton className="h-2.5 w-16 rounded-[3px]" />
        </div>
      </div>
    </div>
  );
}

/** Same footprint as the Needs-you section (header bar + one row) while its data loads. */
export function NeedsYouSectionSkeleton() {
  return (
    <section
      data-section="needs-you"
      data-loading="true"
      aria-hidden="true"
      className="flex flex-col gap-0.5"
    >
      <div className={cn("flex h-8 shrink-0 items-center gap-1.5 rounded-lg pr-1 pl-2.5", SECTION_BAR)}>
        <Skeleton className="h-3 w-16 rounded-[3px]" />
        <Skeleton className="h-3 w-4 rounded-[3px]" />
      </div>
      <div className="flex flex-col">
        <IssueOverviewRowSkeleton />
      </div>
    </section>
  );
}
