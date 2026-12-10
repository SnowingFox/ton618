import type * as React from "react"
import { cn } from "../../lib/utils"

export type SpinningLoaderSpeed = "slow" | "regular" | "fast" | "very-fast" | "none"

export interface SpinningLoaderProps extends React.SVGProps<SVGSVGElement> {
  size?: number
  speed?: SpinningLoaderSpeed
}

const SPEED_DURATION_MS: Record<SpinningLoaderSpeed, number> = {
  slow: 1200,
  regular: 800,
  fast: 560,
  "very-fast": 380,
  none: 0,
}

const SPOKE_COUNT = 8

/**
 * Compact 8-spoke radial pulse SVG spinner.
 */
export function SpinningLoader({
  size = 14,
  speed = "regular",
  className,
  ...props
}: SpinningLoaderProps): React.JSX.Element {
  const durationMs = SPEED_DURATION_MS[speed]

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 16 16"
      width={size}
      height={size}
      fill="none"
      role="status"
      aria-label="Loading"
      data-slot="spinning-loader"
      className={cn("shrink-0 text-muted-foreground-1", className)}
      {...props}
    >
      {Array.from({ length: SPOKE_COUNT }, (_, idx) => {
        const angle = idx * (360 / SPOKE_COUNT) - 90
        const delayMs =
          durationMs > 0
            ? -Math.round(((SPOKE_COUNT - idx) / SPOKE_COUNT) * durationMs)
            : 0
        return (
          <line
            key={idx}
            x1="8"
            y1="2.2"
            x2="8"
            y2="4.9"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
            transform={`rotate(${angle} 8 8)`}
            className={durationMs > 0 ? "glass-loader-spoke" : undefined}
            style={
              durationMs > 0
                ? {
                    animationDuration: `${durationMs}ms`,
                    animationDelay: `${delayMs}ms`,
                  }
                : { opacity: 0.55 }
            }
          />
        )
      })}
    </svg>
  )
}
