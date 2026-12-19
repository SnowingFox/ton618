import type * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "../../lib/utils"

/**
 * Small rounded status / meta label. One component for every pill on the
 * product: plan state ("Current", "Recommended"), availability ("Desktop only"),
 * detection ("Detected", "Connected") and inline tags (`SKILL`, `MCP`).
 *
 * Monochrome by design: tones resolve from neutral tokens only, so light and
 * dark both come from `tokens.css` and nothing reads as a coloured badge.
 * - `neutral`  quiet grey wash (default meta label, "Recommended", "Current")
 * - `outline`  hairline, no fill (availability / capability: "Desktop only")
 * - `success`  hairline + muted success text; only for a live "Connected" status
 * - `danger`   destructive wash; only for errors / "Out of credits"
 */
const pillVariants = cva(
  "inline-flex w-fit shrink-0 items-center gap-1 rounded-full font-medium whitespace-nowrap select-none transition-[color,background-color,border-color] duration-[120ms] [&_svg]:pointer-events-none [&_svg]:shrink-0",
  {
    variants: {
      tone: {
        neutral: "bg-secondary text-muted-foreground-1",
        outline: "border-[0.5px] border-border-2 text-muted-foreground-1",
        success: "border-[0.5px] border-border-2 text-success/70",
        danger: "border-[0.5px] border-border-2 text-destructive",
      },
      size: {
        default:
          "h-5 px-2 text-micro [&_svg:not([class*='size-'])]:size-3",
        sm: "h-4 px-1.5 text-[10px] leading-none [&_svg:not([class*='size-'])]:size-2.5",
      },
    },
    defaultVariants: {
      tone: "neutral",
      size: "default",
    },
  }
)

export interface PillProps
  extends React.ComponentProps<"span">,
    VariantProps<typeof pillVariants> {}

function Pill({ className, tone, size, ...props }: PillProps) {
  return (
    <span
      data-slot="pill"
      data-tone={tone ?? "neutral"}
      className={cn(pillVariants({ tone, size }), className)}
      {...props}
    />
  )
}

export { Pill, pillVariants }
