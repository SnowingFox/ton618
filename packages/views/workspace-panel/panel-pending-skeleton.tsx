import * as React from "react";
import { Skeleton, cn } from "@ton618/ui";
import { OVERVIEW_BAR, OVERVIEW_LAYOUT, SECTION_BAR } from "./section-bar";
import { BotOverviewSkeleton } from "./bot-overview-settling";

/**
 * Panel body while a thread's kind is being confirmed (TON-345): no captain or thread sections and
 * no data requests, so nothing is shown (or fetched) for the wrong kind. In captain mode it is the
 * Overview's own placeholder, so confirming, then the Overview settling, swap it in place.
 */
export function PanelPendingSkeleton({ captain = false }: { captain?: boolean }): React.JSX.Element {
  if (captain) return <BotOverviewSkeleton />;
  return (
    <div
      data-slot="panel-pending-skeleton"
      aria-busy="true"
      aria-label="Loading panel"
      className={cn(OVERVIEW_LAYOUT, "min-h-0 flex-1 overflow-hidden")}
    >
      {[2, 2, 1].map((rows, section) => (
        <div key={section} className="flex flex-col gap-0.5">
          <div className={cn(OVERVIEW_BAR, SECTION_BAR)}>
            <Skeleton className="h-3 w-20 rounded-[3px]" />
          </div>
          {Array.from({ length: rows }, (_, i) => (
            <div key={i} className="flex items-start gap-2 px-2 py-1.5">
              <Skeleton className="mt-0.5 size-4 rounded-full" />
              <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
                <Skeleton className="h-3 w-3/5 rounded-[3px]" />
                <Skeleton className="h-2.5 w-2/5 rounded-[3px]" />
              </div>
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}
