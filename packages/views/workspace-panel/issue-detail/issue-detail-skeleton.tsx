import * as React from "react";
import { Skeleton } from "@galaxia/ui";

/** Same footprint as the loaded detail: owner bar, title, meta, chips, description, sections. */
export function IssueDetailSkeleton(): React.JSX.Element {
  return (
    <div data-slot="issue-detail-skeleton" className="flex flex-col gap-4 px-4 pt-3 pb-4" aria-hidden="true">
      <div className="flex h-7 items-center justify-end gap-1">
        <Skeleton className="h-7 w-24 rounded-full" />
        <Skeleton className="size-7 rounded-md" />
        <Skeleton className="size-7 rounded-md" />
      </div>
      <div className="flex flex-col gap-2">
        <Skeleton className="h-7 w-4/5 rounded-[4px]" />
        <Skeleton className="h-3 w-28 rounded-[3px]" />
      </div>
      <div className="flex flex-wrap gap-1.5">
        <Skeleton className="h-7 w-[92px] rounded-md" />
        <Skeleton className="h-7 w-[72px] rounded-md" />
        <Skeleton className="h-7 w-[88px] rounded-md" />
        <Skeleton className="h-7 w-[64px] rounded-md" />
        <Skeleton className="h-7 w-[64px] rounded-md" />
        <Skeleton className="size-7 rounded-md" />
      </div>
      <div className="flex flex-col gap-2">
        <Skeleton className="h-3 w-full rounded-[3px]" />
        <Skeleton className="h-3 w-11/12 rounded-[3px]" />
        <Skeleton className="h-3 w-3/5 rounded-[3px]" />
      </div>
      <Skeleton className="h-8 w-full rounded-lg" />
      <div className="flex flex-col gap-2">
        <div className="flex h-6 items-center justify-between gap-2">
          <Skeleton className="h-3 w-14 rounded-[3px]" />
          <div className="flex items-center gap-1">
            <Skeleton className="h-6 w-8 rounded-md" />
            <Skeleton className="h-6 w-16 rounded-md" />
            <Skeleton className="h-6 w-24 rounded-md" />
          </div>
        </div>
        <div className="flex flex-col gap-1.5">
          <div className="flex h-6 items-center gap-1.5 pl-4">
            <Skeleton className="size-4 rounded-[4px]" />
            <Skeleton className="h-3 w-40 rounded-[3px]" />
          </div>
          <div className="flex h-6 items-center gap-1.5 pl-4">
            <Skeleton className="size-4 rounded-[4px]" />
            <Skeleton className="h-3 w-52 rounded-[3px]" />
          </div>
        </div>
      </div>
    </div>
  );
}

/** Tab-strip label placeholder for an issue tab whose issue has not loaded yet. */
export function IssueTabLabelSkeleton(): React.JSX.Element {
  return (
    <span className="flex items-center gap-1.5" aria-hidden="true">
      <Skeleton className="size-3 rounded-full" />
      <Skeleton className="h-2.5 w-10 rounded-[3px]" />
    </span>
  );
}
