"use client"

import type * as React from "react"
import { ContextMenu as ContextMenuPrimitive } from "@base-ui/react/context-menu"
import { Menu as MenuPrimitive } from "@base-ui/react/menu"
import { Check, ChevronRight } from "lucide-react"

import { cn } from "../../lib/utils"

/**
 * One overlay recipe for every menu (TON-170, Capy study): overlay radius, a 0.5px border-2
 * hairline, popover fill, the soft overlay shadow, 4px padding. It grows from its anchor
 * (`--transform-origin`) with opacity + scale 0.97 at the fast duration on ease-out-quint and
 * leaves in 120ms; under reduced motion only the opacity changes. Instant opens (keyboard
 * re-open, hover-switching between sibling menus) skip the transition.
 */
export const OVERLAY_MENU_CLASS =
  "z-50 max-h-[min(60dvh,var(--available-height))] min-w-32 origin-(--transform-origin) overflow-x-hidden overflow-y-auto rounded-(--radius-overlay) border-[0.5px] border-border-2 bg-popover p-1 text-popover-foreground shadow-overlay outline-none transition-[opacity,scale] duration-[160ms] ease-out-quint data-[ending-style]:duration-[120ms] data-[ending-style]:scale-[0.97] data-[ending-style]:opacity-0 data-[starting-style]:scale-[0.97] data-[starting-style]:opacity-0 data-[instant]:transition-none motion-reduce:data-[ending-style]:scale-100 motion-reduce:data-[starting-style]:scale-100"

/**
 * One menu row: menu-row height (single-line rows land exactly on it; two-line rows grow), 8px gap and x-padding, a 4px highlight, normal-weight
 * label text, a muted icon-sm glyph. Danger rows (`data-variant=destructive`) tint the text and
 * icon with the muted destructive token and the highlight with its soft wash; never a fill.
 */
export const MENU_ROW_CLASS =
  "relative flex min-h-(--h-menu-row) cursor-default items-center gap-2 rounded-[4px] px-2 py-1 text-label font-normal text-foreground outline-hidden select-none transition-colors duration-[120ms] data-[highlighted]:bg-popover-hover data-[highlighted]:text-foreground data-[popup-open]:bg-popover-hover data-[inset=true]:pl-8 data-[disabled]:pointer-events-none data-[disabled]:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg]:stroke-[1.75] [&_svg:not([class*='text-'])]:text-icon-muted [&_svg:not([class*='size-'])]:size-(--icon-sm)"

const MENU_ROW_DANGER_CLASS =
  "data-[variant=destructive]:text-destructive data-[variant=destructive]:data-[highlighted]:bg-destructive-soft data-[variant=destructive]:data-[highlighted]:text-destructive data-[variant=destructive]:[&_svg]:text-destructive"

function DropdownMenu({ ...props }: MenuPrimitive.Root.Props) {
  return <MenuPrimitive.Root data-slot="dropdown-menu" {...props} />
}

function DropdownMenuPortal({ ...props }: MenuPrimitive.Portal.Props) {
  return <MenuPrimitive.Portal data-slot="dropdown-menu-portal" {...props} />
}

function DropdownMenuTrigger({ ...props }: MenuPrimitive.Trigger.Props) {
  return <MenuPrimitive.Trigger data-slot="dropdown-menu-trigger" {...props} />
}

function DropdownMenuContent({
  align = "start",
  alignOffset = 0,
  side = "bottom",
  sideOffset = 4,
  anchor,
  className,
  onClick,
  ...props
}: MenuPrimitive.Popup.Props &
  Pick<
    MenuPrimitive.Positioner.Props,
    "align" | "alignOffset" | "side" | "sideOffset" | "anchor"
  >) {
  return (
    <MenuPrimitive.Portal>
      <MenuPrimitive.Positioner
        className="isolate z-50 outline-none"
        align={align}
        alignOffset={alignOffset}
        side={side}
        sideOffset={sideOffset}
        anchor={anchor}
      >
        <MenuPrimitive.Popup
          data-slot="dropdown-menu-content"
          onClick={(e) => {
            e.stopPropagation()
            onClick?.(e)
          }}
          className={cn(OVERLAY_MENU_CLASS, className)}
          {...props}
        />
      </MenuPrimitive.Positioner>
    </MenuPrimitive.Portal>
  )
}

function DropdownMenuGroup({ ...props }: MenuPrimitive.Group.Props) {
  return <MenuPrimitive.Group data-slot="dropdown-menu-group" {...props} />
}

function DropdownMenuLabel({
  className,
  inset,
  ...props
}: React.ComponentProps<"div"> & {
  inset?: boolean
}) {
  return (
    <div
      data-slot="dropdown-menu-label"
      role="presentation"
      data-inset={inset ? "true" : undefined}
      className={cn(
        "flex min-h-[22px] items-center px-2 text-caption font-medium text-muted-foreground-2 data-[inset=true]:pl-8 [&:not(:first-child)]:mt-1",
        className
      )}
      {...props}
    />
  )
}

function DropdownMenuItem({
  className,
  inset,
  variant = "default",
  ...props
}: MenuPrimitive.Item.Props & {
  inset?: boolean
  variant?: "default" | "destructive"
}) {
  return (
    <MenuPrimitive.Item
      data-slot="dropdown-menu-item"
      data-inset={inset ? "true" : undefined}
      data-variant={variant}
      className={cn(
        "group/dropdown-menu-item",
        MENU_ROW_CLASS,
        MENU_ROW_DANGER_CLASS,
        className
      )}
      {...props}
    />
  )
}

export type DropdownMenuItemProps = MenuPrimitive.Item.Props & {
  inset?: boolean
  variant?: "default" | "destructive"
}

function DropdownMenuSub({ ...props }: MenuPrimitive.SubmenuRoot.Props) {
  return <MenuPrimitive.SubmenuRoot data-slot="dropdown-menu-sub" {...props} />
}

function DropdownMenuSubTrigger({
  className,
  inset,
  children,
  ...props
}: MenuPrimitive.SubmenuTrigger.Props & {
  inset?: boolean
}) {
  return (
    <MenuPrimitive.SubmenuTrigger
      data-slot="dropdown-menu-sub-trigger"
      data-inset={inset ? "true" : undefined}
      className={cn(MENU_ROW_CLASS, className)}
      {...props}
    >
      {children}
      <ChevronRight data-slot="dropdown-menu-chevron" className="ml-auto size-3.5 text-muted-foreground-3" />
    </MenuPrimitive.SubmenuTrigger>
  )
}

function DropdownMenuSubContent({
  align = "start",
  alignOffset = -5,
  side = "right",
  sideOffset = 4,
  className,
  ...props
}: React.ComponentProps<typeof DropdownMenuContent>) {
  return (
    <DropdownMenuContent
      data-slot="dropdown-menu-sub-content"
      className={cn(
        // Submenus slide 8px in from the side they open on (push direction) with the fade.
        "w-auto min-w-32 transition-[opacity,scale,translate] data-[side=right]:data-[starting-style]:-translate-x-2 data-[side=right]:data-[ending-style]:-translate-x-2 data-[side=left]:data-[starting-style]:translate-x-2 data-[side=left]:data-[ending-style]:translate-x-2 motion-reduce:data-[starting-style]:translate-x-0 motion-reduce:data-[ending-style]:translate-x-0",
        className
      )}
      align={align}
      alignOffset={alignOffset}
      side={side}
      sideOffset={sideOffset}
      {...props}
    />
  )
}

function DropdownMenuCheckboxItem({
  className,
  children,
  checked,
  inset,
  ...props
}: MenuPrimitive.CheckboxItem.Props & {
  inset?: boolean
}) {
  return (
    <MenuPrimitive.CheckboxItem
      data-slot="dropdown-menu-checkbox-item"
      data-inset={inset ? "true" : undefined}
      className={cn(
        MENU_ROW_CLASS,
        "pr-8",
        className
      )}
      checked={checked}
      {...props}
    >
      <span
        className="pointer-events-none absolute right-2 flex items-center justify-center"
        data-slot="dropdown-menu-checkbox-item-indicator"
      >
        <MenuPrimitive.CheckboxItemIndicator>
          <Check className="size-3.5" />
        </MenuPrimitive.CheckboxItemIndicator>
      </span>
      {children}
    </MenuPrimitive.CheckboxItem>
  )
}

function DropdownMenuRadioGroup({ ...props }: MenuPrimitive.RadioGroup.Props) {
  return (
    <MenuPrimitive.RadioGroup
      data-slot="dropdown-menu-radio-group"
      {...props}
    />
  )
}

function DropdownMenuRadioItem({
  className,
  children,
  inset,
  closeOnClick = true,
  ...props
}: MenuPrimitive.RadioItem.Props & {
  inset?: boolean
}) {
  return (
    <MenuPrimitive.RadioItem
      data-slot="dropdown-menu-radio-item"
      data-inset={inset ? "true" : undefined}
      closeOnClick={closeOnClick}
      className={cn(
        MENU_ROW_CLASS,
        "pr-8",
        className
      )}
      {...props}
    >
      <span
        className="pointer-events-none absolute right-2 flex items-center justify-center"
        data-slot="dropdown-menu-radio-item-indicator"
      >
        <MenuPrimitive.RadioItemIndicator>
          <Check className="size-3.5" />
        </MenuPrimitive.RadioItemIndicator>
      </span>
      {children}
    </MenuPrimitive.RadioItem>
  )
}

function DropdownMenuSeparator({
  className,
  ...props
}: MenuPrimitive.Separator.Props) {
  return (
    <MenuPrimitive.Separator
      data-slot="dropdown-menu-separator"
      className={cn("-mx-1 my-1 h-[0.5px] bg-border-2", className)}
      {...props}
    />
  )
}

function DropdownMenuShortcut({
  className,
  ...props
}: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="dropdown-menu-shortcut"
      className={cn(
        "ml-auto pl-3 text-caption text-muted-foreground-3 tabular-nums",
        className
      )}
      {...props}
    />
  )
}

/**
 * A muted query hint on the right of a row, before its chevron (`repo:`, `status:`), so a
 * filter menu teaches the search syntax it maps to.
 */
function DropdownMenuHint({
  className,
  ...props
}: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="dropdown-menu-hint"
      className={cn(
        "ml-auto pl-3 text-caption text-muted-foreground-3",
        className
      )}
      {...props}
    />
  )
}

export {
  DropdownMenu,
  DropdownMenuHint,
  DropdownMenuPortal,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuItem,
  DropdownMenuCheckboxItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubTrigger,
  DropdownMenuSubContent,
}

/* -------------------------------------------------------------------------- */
/* Context menu (right click): same popup and rows as DropdownMenu (TON-170)   */
/* -------------------------------------------------------------------------- */

function ContextMenu({ ...props }: ContextMenuPrimitive.Root.Props) {
  return <ContextMenuPrimitive.Root data-slot="context-menu" {...props} />
}

function ContextMenuTrigger({ ...props }: ContextMenuPrimitive.Trigger.Props) {
  return <ContextMenuPrimitive.Trigger data-slot="context-menu-trigger" {...props} />
}

/** The right-click popup: opens at the pointer, same overlay recipe as a dropdown. */
function ContextMenuContent({ className, onClick, ...props }: ContextMenuPrimitive.Popup.Props) {
  return (
    <ContextMenuPrimitive.Portal>
      <ContextMenuPrimitive.Positioner className="isolate z-50 outline-none">
        <ContextMenuPrimitive.Popup
          data-slot="context-menu-content"
          onClick={(e) => {
            e.stopPropagation()
            onClick?.(e)
          }}
          className={cn(OVERLAY_MENU_CLASS, className)}
          {...props}
        />
      </ContextMenuPrimitive.Positioner>
    </ContextMenuPrimitive.Portal>
  )
}

export { ContextMenu, ContextMenuTrigger, ContextMenuContent }
