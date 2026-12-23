import * as React from "react";
import { Skeleton, cn } from "@ton618/ui";
import { OVERVIEW_BAR, OVERVIEW_LAYOUT, SECTION_BAR } from "./section-bar";

/** Match the launcher while the route confirms the thread kind, without starting panel queries. */
export function PanelPendingSkeleton({ captain = false }: { captain?: boolean }): React.JSX.Element {
  return (
    <div
      data-slot="panel-pending-skeleton"
      aria-busy="true"
      aria-label="Loading panel"
      className={cn(OVERVIEW_LAYOUT, "min-h-0 flex-1 overflow-hidden")}
    >
      <Skeleton className="h-10 shrink-0 rounded-lg" />
      <Skeleton className="my-2 h-7 w-2/3 shrink-0 rounded-md" />
      {(captain ? [1, 1, 8] : [5]).map((rows, section) => (
        <div key={section} className="flex flex-col gap-0.5">
          <div className={cn(OVERVIEW_BAR, SECTION_BAR)}>
            <Skeleton className="h-3 w-20 rounded-[3px]" />
          </div>
          {Array.from({ length: rows }, (_, i) => (
            <div key={i} className={cn("flex items-center gap-2 px-2", rows === 1 ? "h-11" : "h-8")}>
              <Skeleton className="mt-0.5 size-4 rounded-full" />
              <div className="flex min-w-0 flex-1 flex-col gap-1.5 pt-0.5">
                <Skeleton className="h-3 w-3/5 rounded-[3px]" />
                {rows === 1 && <Skeleton className="h-2.5 w-2/5 rounded-[3px]" />}
              </div>
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}
