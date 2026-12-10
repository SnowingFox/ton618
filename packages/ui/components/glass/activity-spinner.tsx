import type * as React from "react"
import { cn } from "../../lib/utils"

export interface ActivitySpinnerProps
  extends Omit<React.SVGProps<SVGSVGElement>, "ref"> {
  /** Rendered width and height in px (12–14 typical). Default: 12. */
  size?: number
  /** Accessible label. Default: "Running". */
  label?: string
  /** Show a still ring (e.g. a task that is waiting rather than working). */
  paused?: boolean
}

/**
 * Small ring spinner: a faint track with one arc turning smoothly. Reads as
 * "working" at 10–14px where a dot grid turns into noise. The arc stops (but
 * stays visible) under `prefers-reduced-motion`.
 */
export function ActivitySpinner({
  size = 12,
  label = "Running",
  paused = false,
  className,
  ...props
}: ActivitySpinnerProps): React.JSX.Element {
  return (
    <svg
      role="status"
      aria-label={label}
      data-slot="activity-spinner"
      data-paused={paused || undefined}
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      className={cn("inline-block shrink-0 text-current", className)}
      {...props}
    >
      <circle
        cx="8"
        cy="8"
        r="6"
        stroke="currentColor"
        strokeWidth="2"
        opacity={paused ? 0.35 : 0.2}
      />
      <circle
        cx="8"
        cy="8"
        r="6"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        strokeDasharray="11 27"
        opacity={paused ? 0.55 : 1}
        className={paused ? undefined : "glass-spinner-arc"}
      />
    </svg>
  )
}
