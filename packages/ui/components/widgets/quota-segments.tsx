import type * as React from "react"
import { cn } from "../../lib/utils"

const SEGMENT_COUNT = 7

export interface QuotaSegmentsProps {
  /** Remaining percentage [0..100]. Undefined renders 0 filled segments. */
  percent?: number
  className?: string
}

/**
 * Compact 7-bar vertical pill quota meter.
 */
export function QuotaSegments({
  percent,
  className,
}: QuotaSegmentsProps): React.JSX.Element {
  const clamped =
    percent === undefined ? 0 : Math.max(0, Math.min(100, percent))
  const filled =
    percent === undefined ? 0 : Math.round((clamped / 100) * SEGMENT_COUNT)

  return (
    <span
      data-slot="quota-segments"
      aria-hidden="true"
      className={cn("inline-flex items-center gap-px", className)}
    >
      {Array.from({ length: SEGMENT_COUNT }, (_, idx) => (
        <span
          key={idx}
          className={cn(
            "h-2.5 w-[3px] rounded-[1px] transition-colors",
            idx < filled ? "bg-muted-foreground-1" : "bg-border-2"
          )}
        />
      ))}
    </span>
  )
}

/**
 * Convert a `usedPercent` [0..100] into clamped remaining integer percentage.
 */
export function remainingPercent(usedPercent?: number): number | undefined {
  if (usedPercent === undefined || Number.isNaN(usedPercent)) return undefined
  return Math.round(Math.max(0, Math.min(100, 100 - usedPercent)))
}

/**
 * Format an ISO reset timestamp or Date into a compact window readout:
 * - under 60m -> `42m`
 * - under 24h -> `3h`
 * - 24h+      -> short weekday (`Thu`)
 */
export function formatResetTime(
  iso: string | Date | null | undefined,
  now: number = Date.now()
): string {
  if (!iso) return ""
  const target = iso instanceof Date ? iso : new Date(iso)
  const targetMs = target.getTime()
  if (Number.isNaN(targetMs)) return ""

  const diffMs = targetMs - now
  if (diffMs <= 0) return "now"

  const minutes = Math.max(1, Math.round(diffMs / 60_000))
  if (minutes < 60) return `${minutes}m`

  const hours = Math.round(minutes / 60)
  if (hours < 24) return `${hours}h`

  return target.toLocaleDateString(undefined, { weekday: "short" })
}
