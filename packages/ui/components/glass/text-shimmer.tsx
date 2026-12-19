import type * as React from "react"
import { cn } from "../../lib/utils"

export type TextShimmerTone = "primary" | "secondary" | "tertiary" | "inherit"

export interface TextShimmerProps extends React.HTMLAttributes<HTMLSpanElement> {
  tone?: TextShimmerTone
  /** Toggle shimmer animation on/off without unmounting text. Default: true. */
  active?: boolean
}

const INACTIVE_TONE_CLASSES: Record<TextShimmerTone, string> = {
  primary: "text-foreground",
  secondary: "text-muted-foreground-1",
  tertiary: "text-muted-foreground-2",
  inherit: "text-inherit",
}

/**
 * Pure-CSS shimmering text label with a guaranteed visible base layer and an
 * aria-hidden `background-clip: text` highlight sheen sweeping across it.
 * Falls back cleanly to static base text under `prefers-reduced-motion` and
 * `forced-colors`.
 */
export function TextShimmer({
  tone = "secondary",
  active = true,
  className,
  children,
  ...props
}: TextShimmerProps): React.JSX.Element {
  if (!active) {
    return (
      <span
        data-slot="text-shimmer"
        data-active="false"
        data-tone={tone}
        className={cn(INACTIVE_TONE_CLASSES[tone], className)}
        {...props}
      >
        {children}
      </span>
    )
  }

  return (
    <span
      data-slot="text-shimmer"
      data-active="true"
      data-tone={tone}
      className={cn("galaxia-shimmer", className)}
      {...props}
    >
      <span className="galaxia-shimmer-base">{children}</span>
      <span aria-hidden="true" className="galaxia-shimmer-sweep">
        {children}
      </span>
    </span>
  )
}
