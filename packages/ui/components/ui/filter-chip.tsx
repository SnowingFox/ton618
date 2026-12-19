import type * as React from "react"
import { X } from "lucide-react"

import { cn } from "../../lib/utils"

export interface FilterChipProps extends Omit<React.ComponentProps<"span">, "children"> {
  /** Field name ("Participants"). */
  field: React.ReactNode
  /** Leading line icon for the field. */
  icon?: React.ReactNode
  /** Operator between field and value; default "is". */
  op?: React.ReactNode
  /** The value ("Me"). */
  value: React.ReactNode
  /**
   * Wraps the value cell so it can open a value picker (pass a render function that receives the
   * cell's className and children and returns e.g. a menu trigger). Without it the value is text.
   */
  renderValue?: (cell: { className: string; children: React.ReactNode }) => React.ReactNode
  /** Removes the filter; renders the × cell. */
  onRemove?: () => void
  /** Accessible name of the remove button; default "Remove filter". */
  removeLabel?: string
}

const CELL = "inline-flex h-full items-center gap-1.5 px-2"

/**
 * An active filter as one segmented chip (TON-170, Capy study): `[icon Field | is | Value | ×]`,
 * a 0.5px hairline pill with hairline dividers between cells. The field is foreground, the
 * operator muted, the value medium; × is a muted icon button. Height is the xs control height.
 */
function FilterChip({
  field,
  icon,
  op = "is",
  value,
  renderValue,
  onRemove,
  removeLabel = "Remove filter",
  className,
  ...props
}: FilterChipProps) {
  const valueClass = cn(CELL, "min-w-0 max-w-[180px] font-medium text-foreground")
  const valueChildren = <span className="truncate">{value}</span>
  return (
    <span
      data-slot="filter-chip"
      className={cn(
        "inline-flex h-(--h-control-xs) shrink-0 items-stretch divide-x-[0.5px] divide-border-2 overflow-hidden rounded-[var(--radius-button)] border-[0.5px] border-border-2 bg-card text-caption",
        className
      )}
      {...props}
    >
      <span className={cn(CELL, "text-foreground [&_svg]:size-(--icon-xs) [&_svg]:shrink-0 [&_svg]:text-icon-muted")}>
        {icon}
        <span className="whitespace-nowrap">{field}</span>
      </span>
      <span className={cn(CELL, "text-muted-foreground-2")}>{op}</span>
      {renderValue ? renderValue({ className: valueClass, children: valueChildren }) : (
        <span className={valueClass}>{valueChildren}</span>
      )}
      {onRemove && (
        <button
          type="button"
          aria-label={removeLabel}
          onClick={onRemove}
          className="inline-flex h-full w-6 cursor-pointer items-center justify-center text-muted-foreground-3 outline-none transition-[color,background-color,transform] duration-[120ms] hover:bg-popover-hover hover:text-foreground focus-visible:bg-popover-hover"
        >
          <X className="size-3" />
        </button>
      )}
    </span>
  )
}

/** Shared className for a chip cell that is also a menu trigger (hover wash, focus ring). */
const FILTER_CHIP_TRIGGER_CLASS =
  "cursor-pointer outline-none transition-[color,background-color,transform] duration-[120ms] hover:bg-popover-hover focus-visible:bg-popover-hover data-[popup-open]:bg-popover-hover"

export { FilterChip, FILTER_CHIP_TRIGGER_CLASS }
