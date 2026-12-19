import * as React from "react"

import { cn } from "../../lib/utils"

/**
 * A property chip (TON-170, Capy chip recipe; shared by issue, outcome and automation detail
 * pages): 28px, 4px radius, the white button fill, a 0.5px border-2 hairline and a hairline lift
 * (inset top highlight + plate shadow), 12px medium full-foreground text, colour-only 100ms
 * hover to button-hover. Use the class on picker triggers; <PropertyChip> for static or simple
 * clickable chips.
 */
const CHIP_BASE =
  "inline-flex h-7 max-w-full shrink-0 items-center gap-1.5 rounded-[4px] border-[0.5px] border-border-2 bg-button px-2 text-caption font-medium text-foreground shadow-[inset_0_1px_0_var(--highlight-top),var(--sh-plate)]"

export const PROPERTY_CHIP = `${CHIP_BASE} cursor-pointer outline-none transition-[color,background-color,box-shadow,transform,filter] duration-[120ms] hover:bg-button-hover aria-expanded:bg-button-hover active:scale-[.97] active:brightness-97 focus-visible:ring-2 focus-visible:ring-ring/25 disabled:cursor-not-allowed disabled:opacity-55`

/** A static chip (no hover, default cursor). */
export const PROPERTY_CHIP_STATIC = CHIP_BASE

/**
 * A soft segment chip inside a card row (Capy trigger rows: "Daily", "in UTC"): secondary fill,
 * no border, xs control height, 12px text. Pair a muted word ("at", "in") before the value.
 */
export const SEGMENT_CHIP =
  "inline-flex h-(--h-control-xs) shrink-0 items-center gap-1 rounded-[4px] bg-secondary px-2 text-caption font-medium text-foreground outline-none transition-[color,background-color,transform] duration-[120ms] hover:bg-secondary-hover active:scale-[.97] focus-visible:ring-2 focus-visible:ring-ring/25"

/** A small input field in a card row (time, count): input fill + 0.5px border-2. */
export const FIELD_CHIP =
  "inline-flex h-(--h-control-xs) shrink-0 items-center gap-1.5 rounded-[4px] border-[0.5px] border-border-2 bg-field-bg px-2 text-caption font-medium text-foreground tabular-nums outline-none focus-within:border-border-3 focus-visible:ring-2 focus-visible:ring-ring/25"

function PropertyChip({
  className,
  onClick,
  children,
  ...props
}: React.ComponentProps<"button">) {
  if (!onClick) {
    return (
      <span data-slot="property-chip" className={cn(PROPERTY_CHIP_STATIC, "[&_svg]:size-3.5 [&_svg]:shrink-0", className)}>
        {children}
      </span>
    )
  }
  return (
    <button
      type="button"
      data-slot="property-chip"
      onClick={onClick}
      className={cn(PROPERTY_CHIP, "[&_svg]:size-3.5 [&_svg]:shrink-0", className)}
      {...props}
    >
      {children}
    </button>
  )
}

/**
 * The muted meta line under a detail title ("ARC-2 · 8h ago"): caption, muted-foreground-2,
 * items separated by 0.5px vertical hairlines.
 */
function MetaLine({ items, className }: { items: readonly React.ReactNode[]; className?: string }) {
  const shown = items.filter((i) => i !== null && i !== undefined && i !== false && i !== "")
  return (
    <div
      data-slot="meta-line"
      className={cn("flex min-w-0 flex-wrap items-center gap-y-1 text-caption text-muted-foreground-2", className)}
    >
      {shown.map((item, i) => (
        <React.Fragment key={i}>
          {i > 0 && <span aria-hidden className="mx-2 h-3 w-[0.5px] shrink-0 bg-border-2" />}
          <span className="inline-flex min-w-0 items-center gap-1.5">{item}</span>
        </React.Fragment>
      ))}
    </div>
  )
}

export { PropertyChip, MetaLine }
