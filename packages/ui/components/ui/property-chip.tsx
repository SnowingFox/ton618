import * as React from "react"

import { cn } from "../../lib/utils"

/**
 * A property chip, the issue-detail style (status, priority, thread, due date): 28px, 6px radius,
 * 0.5px border-2 on card, 12px medium text; hover lifts the border to border-3. Shared by issue,
 * outcome and automation detail pages so they read as one system. Use the class on picker
 * triggers; use <PropertyChip> for static or simple clickable chips.
 */
export const PROPERTY_CHIP =
  "inline-flex h-7 max-w-full shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-caption font-medium text-foreground/90 outline-none transition-colors hover:border-border-3 hover:bg-card-hover hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 disabled:cursor-not-allowed disabled:opacity-60"

/** A static chip (no hover lift, default cursor). */
export const PROPERTY_CHIP_STATIC =
  "inline-flex h-7 max-w-full shrink-0 items-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-caption font-medium text-foreground/90"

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
          {i > 0 && <span aria-hidden className="mx-2 h-3 w-[0.5px] shrink-0 bg-border-3" />}
          <span className="inline-flex min-w-0 items-center gap-1.5">{item}</span>
        </React.Fragment>
      ))}
    </div>
  )
}

export { PropertyChip, MetaLine }
