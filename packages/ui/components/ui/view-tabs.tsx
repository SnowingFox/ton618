import type * as React from "react"

import { cn } from "../../lib/utils"

export interface ViewTabItem<T extends string = string> {
  id: T
  label: React.ReactNode
  /** Optional muted count after the label (hidden when 0). */
  count?: number
}

/**
 * A row of view chips (TON-170, Capy study): "My automations / All automations / Scheduled".
 * Each chip is a 28px hairline plate with 12px medium muted text; the selected one sits on the
 * secondary fill with foreground text and no lift. The row scrolls sideways with a hidden
 * scrollbar and fades out at the right edge when it overflows.
 */
function ViewTabs<T extends string>({
  items,
  value,
  onValueChange,
  label,
  className,
}: {
  items: readonly ViewTabItem<T>[]
  value: T
  onValueChange: (value: T) => void
  /** Accessible name of the tab list. */
  label: string
  className?: string
}) {
  return (
    <div
      role="tablist"
      aria-label={label}
      data-slot="view-tabs"
      className={cn(
        "no-scrollbar scroll-fade-x flex min-w-0 items-center gap-1.5 overflow-x-auto py-1.5 [--scroll-fade-ramp:24px]",
        className
      )}
    >
      {items.map((item) => {
        const selected = item.id === value
        return (
          <button
            key={item.id}
            type="button"
            role="tab"
            aria-selected={selected}
            data-tab={item.id}
            onClick={() => onValueChange(item.id)}
            className={cn(
              "inline-flex h-(--h-control-sm) shrink-0 cursor-pointer items-center gap-1.5 rounded-[4px] border-[0.5px] border-border-2 px-2.5 text-caption font-medium whitespace-nowrap outline-none transition-[color,background-color,box-shadow] duration-100 ease-out focus-visible:ring-2 focus-visible:ring-ring/25 active:brightness-97",
              selected
                ? "bg-secondary text-foreground"
                : "bg-button text-muted-foreground-1 shadow-plate hover:bg-button-hover hover:text-foreground"
            )}
          >
            {item.label}
            {typeof item.count === "number" && item.count > 0 && (
              <span className="text-muted-foreground-3 tabular-nums">{item.count}</span>
            )}
          </button>
        )
      })}
    </div>
  )
}

export { ViewTabs }
