"use client"

import * as React from "react"

import { cn } from "../../lib/utils"
import { Button, type ButtonProps } from "./button"

export interface RowButtonProps extends Omit<ButtonProps, "children" | "size" | "shape" | "title"> {
  /** Leading icon, avatar or status marker. */
  leading?: React.ReactNode
  /** Primary row label. `children` remains available for richer labels. */
  title?: React.ReactNode
  /** Optional secondary line kept inside the same stable row footprint. */
  description?: React.ReactNode
  /** Trailing metadata, status or action affordance. */
  trailing?: React.ReactNode
  /** Marks the row as the current selection. */
  selected?: boolean
  /** Optional link target. The row remains keyboard-focusable and uses the same styles. */
  href?: React.AnchorHTMLAttributes<HTMLAnchorElement>["href"]
  children?: React.ReactNode
}

/** Full-width interactive row with the shared focus, press and reduced-motion treatment. */
function RowButton({
  className,
  leading,
  title,
  description,
  trailing,
  selected = false,
  href,
  children,
  variant = "ghost",
  render,
  ...props
}: RowButtonProps): React.JSX.Element {
  return (
    <Button
      {...props}
      variant={variant}
      size="default"
      render={href ? <a href={href} /> : render}
      data-slot="row-button"
      aria-current={selected ? "page" : undefined}
      aria-selected={selected || undefined}
      className={cn(
        "h-auto min-h-12 w-full justify-start rounded-(--radius-card) px-3 py-2 text-left",
        "hover:bg-secondary hover:text-foreground",
        selected && "bg-secondary text-foreground",
        className,
      )}
    >
      {leading ? <span className="grid size-8 shrink-0 place-items-center [&_svg]:size-(--icon-sm)">{leading}</span> : null}
      <span className="min-w-0 flex-1">
        {title !== undefined ? <span className="block truncate">{title}</span> : children}
        {description !== undefined ? <span className="mt-0.5 block truncate text-caption font-normal text-muted-foreground-2">{description}</span> : null}
      </span>
      {trailing ? <span className="ml-auto flex shrink-0 items-center gap-2">{trailing}</span> : null}
    </Button>
  )
}

/** Alias used by list-oriented call sites. */
const ListRow = RowButton
/** Short alias for shared row primitives. */
const Row = RowButton

export { ListRow, Row, RowButton }
