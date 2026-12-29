import type * as React from "react";
import { Skeleton } from "@ton618/ui";

/** Rows of a settings card while its list loads, as high as the real ones. */
export function SettingsRowsSkeleton({ count }: { count: number }): React.JSX.Element {
  return (
    <>
      {Array.from({ length: count }, (_, i) => (
        <div key={i} aria-hidden="true" className="flex min-h-16 items-center justify-between gap-6 px-4 py-3">
          <div className="flex flex-col gap-1.5">
            <Skeleton className="h-3.5 w-32 rounded-[3px]" />
            <Skeleton className="h-3 w-48 rounded-[3px]" />
          </div>
          <Skeleton className="h-5 w-10 rounded-md" />
        </div>
      ))}
    </>
  );
}
