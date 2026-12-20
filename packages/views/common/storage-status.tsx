import * as React from "react";
import { cn } from "@ton618/ui";

export interface StorageStatusIndicatorProps {
  known: boolean;
  ok: boolean;
  latencyMs?: number;
  className?: string;
}

/**
 * Restrained storage health status (UI-REVIEW B rows 58 & 61):
 * small health dot + muted text ("Healthy", "Degraded", "Unconfigured") — never green text,
 * never a saturated badge, never saturated red text.
 */
export function StorageStatusIndicator({
  known,
  ok,
  latencyMs,
  className,
}: StorageStatusIndicatorProps): React.JSX.Element {
  const label = !known ? "Unconfigured" : ok ? "Healthy" : "Degraded";
  const dotClass = !known
    ? "bg-muted-foreground-3"
    : ok
      ? "bg-success/75"
      : "bg-destructive/65";

  return (
    <span
      data-slot="storage-status"
      data-health={!known ? "unconfigured" : ok ? "healthy" : "degraded"}
      className={cn(
        "inline-flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2 tabular-nums",
        className,
      )}
    >
      <span aria-hidden="true" className={cn("size-1.5 shrink-0 rounded-full", dotClass)} />
      <span>{label}</span>
      {known && ok && typeof latencyMs === "number" && (
        <span className="text-muted-foreground-3">· {latencyMs}ms</span>
      )}
    </span>
  );
}
