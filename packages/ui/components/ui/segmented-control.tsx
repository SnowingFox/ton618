import type * as React from "react"

import { cn } from "../../lib/utils"

/**
 * Compact segmented toggle (Monthly / Annual, Light / Dark / System,
 * Personal / Team). Same recipe as `TabsList`: `secondary` track, the active
 * segment lifts onto a `card` plate with `shadow-plate`.
 */
function SegmentedControl({
  className,
  ...props
}: React.ComponentProps<"div">) {
  return (
    <div
      role="radiogroup"
      data-slot="segmented-control"
      className={cn(
        "inline-flex w-fit shrink-0 items-center gap-0.5 rounded-md bg-secondary p-0.5",
        className
      )}
      {...props}
    />
  )
}

export interface SegmentedControlItemProps
  extends Omit<React.ComponentProps<"button">, "type"> {
  active: boolean
  size?: "default" | "sm"
}

function SegmentedControlItem({
  active,
  size = "default",
  className,
  ...props
}: SegmentedControlItemProps) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={active}
      data-slot="segmented-control-item"
      data-size={size}
      data-active={active ? "" : undefined}
      className={cn(
        "inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-[calc(var(--radius-button)-2px)] font-medium whitespace-nowrap transition-[color,background-color,box-shadow] duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring/25 disabled:cursor-not-allowed disabled:opacity-60 [&_svg]:shrink-0",
        size === "sm"
          ? "h-6 px-2 text-micro [&_svg:not([class*='size-'])]:size-3"
          : "h-7 px-2.5 text-caption [&_svg:not([class*='size-'])]:size-3.5",
        active
          ? "border-[0.5px] border-border-1 bg-card text-foreground"
          : "border-[0.5px] border-transparent text-tab-inactive-foreground hover:text-tab-hover-foreground",
        className
      )}
      {...props}
    />
  )
}

export { SegmentedControl, SegmentedControlItem }
