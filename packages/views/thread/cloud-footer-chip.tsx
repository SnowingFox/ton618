import * as React from "react";
import { ChevronUp, Cloud } from "lucide-react";
import { PopoverTrigger, Pressable, Skeleton, TextShimmer, cn } from "@ton618/ui";
import type { CloudStateMeta } from "../cloud/cloud-model";
import { CloudStateMark } from "../cloud/cloud-state";

/** The Cloud chip under the composer: its state, and the popover's trigger. */
export function CloudFooterChip({ state, open }: { state: CloudStateMeta; open: boolean }): React.JSX.Element {
  return (
    <PopoverTrigger
      render={
        <Pressable
          type="button"
          data-slot="composer-target-footer"
          data-cloud-state={state.label}
          className="inline-flex h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-caption text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:bg-secondary/70 focus-visible:text-foreground"
        />
      }
    >
      <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
      <span className="font-medium text-foreground/85">Cloud</span>
      <span className="text-muted-foreground-3" aria-hidden="true">·</span>
      {state.tone === "waking" ? (
        <TextShimmer data-slot="footer-cloud-state" tone="secondary" className="shrink-0">
          {state.label}
        </TextShimmer>
      ) : (
        <span data-slot="footer-cloud-state" className="shrink-0 text-muted-foreground-1">{state.label}</span>
      )}
      {(state.tone === "running" || state.tone === "waking") && (
        <span aria-hidden="true" className="inline-flex size-3 shrink-0 items-center justify-center">
          <CloudStateMark meta={state} size={9} />
        </span>
      )}
      <ChevronUp
        className={cn(
          "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150 motion-reduce:transition-none",
          open && "rotate-180",
        )}
      />
    </PopoverTrigger>
  );
}

/** Same footprint as the chip: switching threads never moves the composer. */
export function CloudFooterSkeleton(): React.JSX.Element {
  return (
    <div
      data-slot="composer-target-footer-skeleton"
      aria-hidden="true"
      className="inline-flex h-6 items-center gap-1.5 px-1.5"
    >
      <Cloud className="size-3.5 text-muted-foreground-3" />
      <Skeleton className="h-3 w-24 rounded-[3px]" />
      <Skeleton className="size-3 rounded-[3px]" />
    </div>
  );
}
