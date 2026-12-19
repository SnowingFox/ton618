"use client"

import * as React from "react"

import { cn } from "../../lib/utils"
import { DropdownMenuItem, type DropdownMenuItemProps } from "./dropdown-menu"

type MenuSelectEvent = Parameters<NonNullable<DropdownMenuItemProps["onSelect"]>>[0]

export interface MenuItemProps extends Omit<DropdownMenuItemProps, "children" | "variant" | "onSelect"> {
  leading?: React.ReactNode
  trailing?: React.ReactNode
  shortcut?: React.ReactNode
  destructive?: boolean
  closeOnSelect?: boolean
  onSelect?: (event: MenuSelectEvent) => void
  children?: React.ReactNode
}

/** Menu item contract shared by dropdowns and the raw-control migration. */
function MenuItem({
  leading,
  trailing,
  shortcut,
  destructive = false,
  closeOnSelect = true,
  onSelect,
  onClick,
  children,
  className,
  ...props
}: MenuItemProps): React.JSX.Element {
  return (
    <DropdownMenuItem
      {...props}
      variant={destructive ? "destructive" : "default"}
      closeOnClick={closeOnSelect}
      onClick={(event) => {
        onClick?.(event)
        onSelect?.(event)
      }}
      className={cn(className)}
    >
      {leading ? <span className="flex shrink-0 items-center">{leading}</span> : null}
      <span className="min-w-0 flex-1 truncate">{children}</span>
      {trailing ? <span className="ml-auto flex shrink-0 items-center gap-2">{trailing}</span> : null}
      {shortcut ? <span className="ml-auto pl-3 text-caption text-muted-foreground-3 tabular-nums">{shortcut}</span> : null}
    </DropdownMenuItem>
  )
}

export { MenuItem }
