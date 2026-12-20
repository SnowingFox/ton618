import * as React from "react";
import { Button, Skeleton } from "@ton618/ui";

/** Same footprint as a loaded outcome decision card while its request query resolves. */
export function OutcomeActionCardSkeleton(): React.JSX.Element {
  return (
    <div
      data-slot="outcome-action-card-skeleton"
      className="flex flex-col gap-3"
      aria-hidden="true"
    >
      <div className="flex items-center justify-between">
        <Skeleton className="h-3.5 w-16 rounded-[3px]" />
        <Skeleton className="h-5 w-16 rounded-full" />
      </div>
      <div className="flex flex-col gap-1.5">
        <Skeleton className="h-4 w-64 rounded-[3px]" />
        <Skeleton className="h-3.5 w-48 rounded-[3px]" />
        <Skeleton className="h-8 w-full rounded-[3px]" />
      </div>
      <div className="grid grid-cols-2 gap-2 @[720px]/approve-card:grid-cols-4">
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} className="h-[58px] w-full rounded-[6px]" />
        ))}
      </div>
      <div className="flex flex-col gap-1.5">
        <Skeleton className="h-3.5 w-52 rounded-[3px]" />
        <Skeleton className="h-3.5 w-40 rounded-[3px]" />
        <Skeleton className="h-3.5 w-72 rounded-[3px]" />
      </div>
      <div className="flex items-center justify-between border-t-[0.5px] border-border-1 pt-2.5">
        <Skeleton className="h-7 w-16 rounded-[4px]" />
        <Skeleton className="h-7 w-24 rounded-full" />
      </div>
    </div>
  );
}

/** Calm fallback when loading an outcome action card request fails, preventing an infinite skeleton. */
export function OutcomeActionCardError({
  message,
  retrying,
  onRetry,
}: {
  message?: string;
  retrying?: boolean;
  onRetry: () => void;
}): React.JSX.Element {
  return (
    <div
      data-slot="outcome-action-card-error"
      role="alert"
      className="flex items-center justify-between gap-3 py-1 text-caption text-muted-foreground-2"
    >
      <span className="min-w-0 truncate">
        {message?.trim() || "Couldn’t load this request."}
      </span>
      <Button
        type="button"
        variant="outline"
        size="xs"
        disabled={retrying}
        onClick={onRetry}
        className="shrink-0"
      >
        {retrying ? "Retrying…" : "Retry"}
      </Button>
    </div>
  );
}
