import type * as React from "react";
import type { QuotaWindow } from "@galaxia/core";
import {
  QuotaSegments,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  formatResetTime,
} from "@galaxia/ui";

/** Compact "5h ▮▮▮▮▮▯▯ 72%" readouts for subscription rate windows. */
export function QuotaWindows({
  windows,
  className,
  max = 3,
}: {
  windows: readonly QuotaWindow[];
  className?: string;
  max?: number;
}): React.JSX.Element | null {
  if (windows.length === 0) return null;
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-end gap-x-4 gap-y-1 text-caption tabular-nums",
        className,
      )}
    >
      {windows.slice(0, max).map((w) => {
        const left = Math.round(Math.max(0, Math.min(100, w.leftPercent)));
        const reset = formatResetTime(w.resetsAt);
        return (
          <Tooltip key={w.id}>
            <TooltipTrigger
              render={<span className="inline-flex cursor-default items-center gap-1.5" />}
            >
              <span className="text-muted-foreground-2">{w.label}</span>
              <QuotaSegments percent={left} />
              <span className={cn("w-8 text-right", left === 0 ? "text-destructive" : "text-foreground")}>
                {left}%
              </span>
            </TooltipTrigger>
            <TooltipContent>
              {left}% left{reset ? ` · resets ${reset}` : ""}
              {w.status ? ` · ${w.status}` : ""}
            </TooltipContent>
          </Tooltip>
        );
      })}
    </div>
  );
}
