import * as React from "react";
import { ChevronUp, Cloud } from "lucide-react";
import type { CloudSandbox } from "@ton618/core";
import { PopoverTrigger, Pressable, Skeleton, TextShimmer, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import type { CloudStateMeta } from "../cloud/cloud-model";
import { CloudStateMark } from "../cloud/cloud-state";
import { isPastDate, keptUntil } from "./sandbox-not-pushed-line";

/** Until when a sandbox with work in it is kept. The transcript says it only when the date is near (TON-535). */
export function keptAtLeast(sandbox: Pick<CloudSandbox, "display" | "used" | "keepUntil"> | null | undefined): string | undefined {
  if (!sandbox?.used || sandbox.display === "ended" || sandbox.display === "failed" || !sandbox.keepUntil || isPastDate(sandbox.keepUntil)) return undefined;
  return `Kept at least until ${keptUntil(sandbox.keepUntil)}`;
}

/** The Cloud chip under the composer: its state, and the popover's trigger. The popover shows the date too, for touch screens. */
export function CloudFooterChip({ state, kept, open }: { state: CloudStateMeta; kept?: string; open: boolean }): React.JSX.Element {
  return (
    <Tooltip disabled={!kept || open}>
      <TooltipTrigger
        render={
          <PopoverTrigger
            render={
              <Pressable
                type="button"
                data-slot="composer-target-footer"
                data-cloud-state={state.label}
                className="inline-flex h-6 max-w-full cursor-pointer items-center gap-1.5 rounded-md px-1.5 text-caption text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/70 hover:text-foreground focus-visible:bg-secondary/70 focus-visible:text-foreground"
              />
            }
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
      </TooltipTrigger>
      <TooltipContent side="top">{kept}</TooltipContent>
    </Tooltip>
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
