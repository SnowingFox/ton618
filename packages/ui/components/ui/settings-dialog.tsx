"use client"

import * as React from "react"
import { Dialog as DialogPrimitive } from "@base-ui/react/dialog"
import { X } from "lucide-react"

import { cn } from "../../lib/utils"
import { Dialog, DialogContent } from "./dialog"

/**
 * Settings modal shell (TON-170, Capy study): a two-pane dialog. The left nav sits on the page
 * `bg` surface behind a 0.5px hairline; the right pane sits on `panel`, scrolls on its own and
 * starts with an optional entity header (avatar, name, scope line). On phones it becomes a full
 * screen sheet with the nav as a horizontal strip above the pane.
 */
function SettingsDialog({
  open,
  onOpenChange,
  className,
  children,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  className?: string
  children: React.ReactNode
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        data-slot="settings-dialog"
        className={cn(
          "gap-0 overflow-hidden bg-panel p-0 sm:h-[min(680px,calc(100dvh-4rem))] sm:max-w-[880px]",
          // Phone: a full-screen sheet that rises 16px instead of scaling.
          "max-sm:top-0 max-sm:left-0 max-sm:flex max-sm:h-dvh max-sm:max-h-dvh max-sm:w-full max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:flex-col max-sm:rounded-none max-sm:border-0 max-sm:data-[starting-style]:translate-y-4 max-sm:data-[starting-style]:scale-100 max-sm:data-[ending-style]:translate-y-4 max-sm:data-[ending-style]:scale-100",
          className
        )}
      >
        <div className="flex h-full min-h-0 flex-col sm:flex-row">{children}</div>
      </DialogContent>
    </Dialog>
  )
}

export interface SettingsNavItem<T extends string = string> {
  id: T
  label: string
  icon?: React.ReactNode
}

function SettingsDialogNav<T extends string>({
  items,
  active,
  onSelect,
  label,
  footer,
}: {
  items: readonly SettingsNavItem<T>[]
  active: T
  onSelect: (id: T) => void
  /** Accessible name of the nav ("Captain settings"). */
  label: string
  /** Optional quiet line at the bottom of the nav (desktop only). */
  footer?: React.ReactNode
}) {
  return (
    <nav
      aria-label={label}
      data-slot="settings-dialog-nav"
      className="no-scrollbar flex shrink-0 gap-0.5 overflow-x-auto border-b-[0.5px] border-border-1 bg-bg px-2 py-2 pt-[calc(var(--safe-top)+0.5rem)] sm:w-[208px] sm:flex-col sm:overflow-visible sm:border-r-[0.5px] sm:border-b-0 sm:px-2.5 sm:pt-2.5"
    >
      {items.map((item) => {
        const isActive = item.id === active
        return (
          <button
            key={item.id}
            type="button"
            aria-current={isActive ? "page" : undefined}
            data-pane={item.id}
            onClick={() => onSelect(item.id)}
            className={cn(
              "flex h-8 shrink-0 cursor-pointer items-center gap-2 rounded-[var(--radius-button)] px-2.5 text-label whitespace-nowrap outline-none transition-colors duration-100 focus-visible:ring-2 focus-visible:ring-ring/25 [&_svg]:size-(--icon-base) [&_svg]:shrink-0",
              isActive
                ? "bg-secondary text-foreground [&_svg]:text-foreground"
                : "text-muted-foreground-1 hover:bg-secondary/60 hover:text-foreground [&_svg]:text-icon-muted"
            )}
          >
            {item.icon}
            {item.label}
          </button>
        )
      })}
      {footer && <div className="mt-auto hidden px-2.5 pb-1 text-caption text-muted-foreground-3 sm:block">{footer}</div>}
    </nav>
  )
}

/** The right pane: a scroll container with a close button pinned top right. */
function SettingsDialogPane({
  children,
  paneKey,
  className,
}: {
  children: React.ReactNode
  /** Changing it replays the pane's fade-in (pane switch). */
  paneKey?: string
  className?: string
}) {
  return (
    <section data-slot="settings-dialog-pane" className="relative flex min-h-0 flex-1 flex-col">
      <DialogPrimitive.Close
        aria-label="Close"
        className="absolute top-3 right-3 z-10 inline-flex size-7 cursor-pointer items-center justify-center rounded-[var(--radius-button)] text-muted-foreground-2 outline-none transition-colors duration-100 hover:bg-secondary hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 max-sm:top-[calc(var(--safe-top)+0.5rem)]"
      >
        <X className="size-4" />
      </DialogPrimitive.Close>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        <div key={paneKey} className={cn("galaxia-pane-in mx-auto flex w-full max-w-[600px] flex-col gap-6 px-5 pt-8 pb-10 sm:px-8 sm:pt-10", className)}>
          {children}
        </div>
      </div>
    </section>
  )
}

/** The entity header at the top of the pane: avatar, name, scope line. */
function SettingsDialogHeader({
  avatar,
  title,
  scope,
}: {
  avatar?: React.ReactNode
  title: React.ReactNode
  scope?: React.ReactNode
}) {
  return (
    <header data-slot="settings-dialog-header" className="flex min-w-0 items-center gap-3.5 pr-8">
      {avatar && <span className="shrink-0">{avatar}</span>}
      <div className="flex min-w-0 flex-col gap-0.5">
        <DialogPrimitive.Title className="truncate text-title-lg font-semibold tracking-[-0.015em] text-foreground">
          {title}
        </DialogPrimitive.Title>
        {scope && (
          <div className="flex min-w-0 items-center gap-1.5 text-label text-muted-foreground-2 [&_svg]:size-(--icon-sm) [&_svg]:shrink-0 [&_svg]:text-icon-muted">
            {scope}
          </div>
        )}
      </div>
    </header>
  )
}

export { SettingsDialog, SettingsDialogNav, SettingsDialogPane, SettingsDialogHeader }
