"use client"

import type * as React from "react"
import { cn } from "../../lib/utils"
import { TextShimmer } from "./text-shimmer"

export interface MarkerDividerProps {
  /** Centered label (e.g. "Waiting for 2 subagents"). */
  label: React.ReactNode
  /** Optional leading glyph inside the label. */
  icon?: React.ReactNode
  /** Shimmer the label while the state it describes is live. */
  live?: boolean
  className?: string
}

/**
 * Centered section divider with hairline rules that expand outward from a muted label.
 */
export function MarkerDivider({
  label,
  icon,
  live = false,
  className,
}: MarkerDividerProps): React.JSX.Element {
  return (
    <div
      data-slot="marker-divider"
      data-live={live || undefined}
      className={cn("flex min-h-7 w-full items-center gap-3", className)}
    >
      <span className="flex min-w-0 flex-1 justify-end">
        <span className="glass-divider-rule w-full origin-right border-t-[0.5px] border-border-2" />
      </span>
      <span className="glass-divider-label flex min-w-0 items-center gap-1.5 text-xs font-medium whitespace-nowrap text-muted-foreground-2">
        {icon}
        {live ? (
          <TextShimmer tone="tertiary" className="min-w-0 truncate">
            {label}
          </TextShimmer>
        ) : (
          <span className="min-w-0 truncate">{label}</span>
        )}
      </span>
      <span className="flex min-w-0 flex-1">
        <span className="glass-divider-rule w-full origin-left border-t-[0.5px] border-border-2" />
      </span>
    </div>
  )
}
