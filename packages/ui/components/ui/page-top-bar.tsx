import * as React from "react"
import { ChevronRight } from "lucide-react"

import { cn } from "../../lib/utils"

export interface PageCrumb {
  label: React.ReactNode
  /** Renders the crumb as a link-like button (the parent page). */
  onClick?: () => void
  /** Or an href, for a real link. */
  href?: string
}

/**
 * A page's top bar (TON-170, Capy study): sticky, 44px, panel background, a 0.5px bottom
 * hairline. Left: an optional leading slot (the sidebar toggle when the sidebar is collapsed),
 * then a 13px medium title or breadcrumb (muted parent › current, current truncates). Right:
 * actions with a 6px gap. Desktop drag regions stay draggable except on its controls.
 */
function PageTopBar({
  leading,
  title,
  crumbs,
  actions,
  className,
  children,
}: {
  leading?: React.ReactNode
  /** Plain title (used when there are no crumbs). */
  title?: React.ReactNode
  /** Breadcrumb trail; the last crumb is the current page. */
  crumbs?: readonly PageCrumb[]
  actions?: React.ReactNode
  className?: string
  children?: React.ReactNode
}) {
  return (
    <header
      data-slot="page-top-bar"
      className={cn(
        "desktop-drag-region sticky top-0 z-10 flex min-h-11 shrink-0 items-center gap-2 border-b-[0.5px] border-border-1 bg-panel px-2 select-none",
        className
      )}
    >
      <div className="desktop-no-drag flex min-w-0 flex-1 items-center gap-1.5 pl-1">
        {leading}
        {(title || (crumbs && crumbs.length > 0)) && (
          <h1 className="flex min-w-0 items-center gap-1 overflow-hidden text-label font-medium text-foreground">
            {crumbs && crumbs.length > 0 ? <Breadcrumb crumbs={crumbs} /> : <span className="truncate">{title}</span>}
          </h1>
        )}
        {children}
      </div>
      {actions && <div className="desktop-no-drag ml-auto flex shrink-0 items-center gap-1.5">{actions}</div>}
    </header>
  )
}

function Breadcrumb({ crumbs }: { crumbs: readonly PageCrumb[] }) {
  return (
    <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1 overflow-hidden">
      {crumbs.map((c, i) => {
        const last = i === crumbs.length - 1
        // Parents give way first (truncate, capped), so the current page keeps its name on phones.
        const parentClass =
          "min-w-0 max-w-[12rem] shrink-[2] cursor-pointer truncate rounded-[3px] text-muted-foreground-2 outline-none transition-colors duration-100 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
        return (
          <React.Fragment key={i}>
            {last ? (
              <span aria-current="page" className="min-w-[3rem] shrink truncate text-foreground">
                {c.label}
              </span>
            ) : c.href ? (
              <a href={c.href} onClick={c.onClick ? (e) => { e.preventDefault(); c.onClick?.() } : undefined} className={parentClass}>
                {c.label}
              </a>
            ) : c.onClick ? (
              <button type="button" onClick={c.onClick} className={parentClass}>
                {c.label}
              </button>
            ) : (
              <span className="min-w-0 max-w-[12rem] shrink-[2] truncate text-muted-foreground-2">{c.label}</span>
            )}
            {!last && <ChevronRight aria-hidden className="size-(--icon-sm) shrink-0 text-muted-foreground-3" />}
          </React.Fragment>
        )
      })}
    </nav>
  )
}

export { PageTopBar }
