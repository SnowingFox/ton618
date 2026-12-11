import type * as React from "react"
import { Check } from "lucide-react"

import { cn } from "../../lib/utils"

/**
 * Selectable card used for radio-style choices (workspace kind, thread
 * visibility, billing policy, credit amounts). It inherits its parent surface,
 * so it reads the same inside a card, a dialog or a sheet, in light and dark.
 *
 * Unselected: 0.5px `border-2` hairline, hover lifts to `border-3` + faint wash.
 * Selected:   `ring`-tinted hairline + `secondary` wash; pair it with
 *             `SelectionIndicator` instead of a heavy black border.
 */
function optionCardClassName(selected: boolean, className?: string): string {
  return cn(
    "relative cursor-pointer rounded-[var(--radius-card)] border-[0.5px] text-left transition-[background-color,border-color,box-shadow] duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring/30 disabled:cursor-not-allowed disabled:opacity-60",
    selected
      ? "border-ring/45 bg-secondary/70"
      : "border-border-2 hover:border-border-3 hover:bg-secondary/35",
    className
  )
}

export interface OptionCardProps
  extends Omit<React.ComponentProps<"button">, "type"> {
  selected: boolean
}

function OptionCard({
  selected,
  className,
  role = "radio",
  ...props
}: OptionCardProps) {
  return (
    <button
      type="button"
      role={role}
      aria-checked={role === "radio" || role === "checkbox" ? selected : undefined}
      aria-pressed={role === "radio" || role === "checkbox" ? undefined : selected}
      data-slot="option-card"
      data-selected={selected ? "" : undefined}
      className={optionCardClassName(selected, className)}
      {...props}
    />
  )
}

/**
 * Radio-style check mark for `OptionCard`s: an empty hairline ring when off,
 * a small filled check when on.
 */
function SelectionIndicator({
  checked,
  className,
}: {
  checked: boolean
  className?: string
}) {
  return (
    <span
      aria-hidden="true"
      data-slot="selection-indicator"
      className={cn(
        "flex size-4 shrink-0 items-center justify-center rounded-full transition-[background-color,border-color,color] duration-150",
        checked
          ? "bg-primary text-primary-foreground"
          : "border border-border-3 text-transparent",
        className
      )}
    >
      <Check className="size-2.5" strokeWidth={3.25} />
    </span>
  )
}

/**
 * Square neutral tile that frames a leading icon or brand logo in list rows
 * and option cards (same recipe as Settings → Models connection rows).
 */
function IconTile({
  size = "default",
  className,
  ...props
}: React.ComponentProps<"span"> & {
  size?: "sm" | "default" | "lg"
}) {
  return (
    <span
      data-slot="icon-tile"
      className={cn(
        "flex shrink-0 items-center justify-center bg-secondary text-foreground",
        size === "sm" && "size-7 rounded-md [&_svg:not([class*='size-'])]:size-3.5",
        size === "default" && "size-8 rounded-md [&_svg:not([class*='size-'])]:size-4",
        size === "lg" && "size-10 rounded-lg [&_svg:not([class*='size-'])]:size-5",
        className
      )}
      {...props}
    />
  )
}

export { OptionCard, SelectionIndicator, IconTile, optionCardClassName }
