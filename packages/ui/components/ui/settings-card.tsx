import type * as React from "react"

import { cn } from "../../lib/utils"
import { Tooltip, TooltipContent, TooltipTrigger } from "./tooltip"

export interface SettingsSectionProps extends Omit<React.ComponentProps<"section">, "title"> {
  title?: React.ReactNode
  /** Optional muted item count displayed inline beside the section title. */
  count?: number
  description?: React.ReactNode
  action?: React.ReactNode
  /**
   * `muted` (TON-170, Capy study): the title is a small muted label above the card, the way
   * captain settings and automation pages read. Default keeps the foreground title.
   */
  tone?: "default" | "muted"
}

/**
 * Titled settings section wrapping one or more grouped `SettingsCard`s.
 */
function SettingsSection({
  title,
  count,
  description,
  action,
  tone = "default",
  className,
  children,
  ...props
}: SettingsSectionProps) {
  return (
    <section
      data-slot="settings-section"
      className={cn("flex flex-col gap-2.5", className)}
      {...props}
    >
      {(title || description || action) && (
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 px-0.5">
          <div className="flex min-w-0 flex-col gap-0.5">
            {title && (
              <h2
                className={cn(
                  "flex items-center gap-1.5",
                  tone === "muted" ? "text-caption font-normal text-muted-foreground-2" : "text-label font-medium text-foreground"
                )}
              >
                <span>{title}</span>
                {typeof count === "number" && (
                  <span className="text-caption font-normal text-muted-foreground-3 tabular-nums">
                    {count}
                  </span>
                )}
              </h2>
            )}
            {description && (
              <p className="text-caption text-muted-foreground-2">{description}</p>
            )}
          </div>
          {action && <div className="shrink-0">{action}</div>}
        </div>
      )}
      {children}
    </section>
  )
}

/**
 * The card surface (TON-170, Capy recipe): white card, radius-card, and the edge drawn by
 * `shadow-card`, a 0.5px ring (11% black in light; in dark a 1px dark ring plus the border-1
 * hairline). Never a drop shadow, never a border-2 line stacked on a ring. Use it for any in-page
 * card or callout that is not a SettingsCard.
 */
export const CARD_CLASS =
  "rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card"

/**
 * Grouped settings card: the card surface with 0.5px border-1 row dividers.
 */
function SettingsCard({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="settings-card"
      className={cn(
        "divide-y-[0.5px] divide-border-1 overflow-hidden",
        CARD_CLASS,
        className
      )}
      {...props}
    />
  )
}

export interface SettingsRowProps extends Omit<React.ComponentProps<"div">, "title"> {
  title: React.ReactNode
  description?: React.ReactNode
  /** What isn't obvious from the title: a tooltip on it, so nothing stands on the page unasked. */
  hint?: React.ReactNode
  icon?: React.ReactNode
  /** Trailing control (switch, select, button, badge). */
  control?: React.ReactNode
  /** Stack control underneath title/description for wider controls like swatch grids. */
  stacked?: boolean
  /**
   * `roomy` (TON-170): 16px padding and a label-size description, for modal settings cards
   * (captain settings). Default keeps the compact settings-page row.
   */
  size?: "default" | "roomy"
}

function SettingsRow({
  title,
  description,
  hint,
  icon,
  control,
  stacked = false,
  size = "default",
  className,
  children,
  ...props
}: SettingsRowProps) {
  const roomy = size === "roomy"
  return (
    <div
      data-slot="settings-row"
      className={cn(
        "flex px-4 text-label",
        roomy ? "py-4" : "py-3",
        stacked ? "flex-col gap-3" : "items-center justify-between gap-4",
        className
      )}
      {...props}
    >
      <div className="flex min-w-0 items-start gap-2.5">
        {icon && (
          <span className="mt-0.5 flex shrink-0 items-center text-muted-foreground-1">
            {icon}
          </span>
        )}
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="font-medium text-foreground">
            {hint ? (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <span
                      tabIndex={0}
                      className="cursor-help rounded-sm underline decoration-border-3 decoration-dotted underline-offset-4 outline-none focus-visible:ring-2 focus-visible:ring-ring/25"
                    />
                  }
                >
                  {title}
                </TooltipTrigger>
                <TooltipContent>{hint}</TooltipContent>
              </Tooltip>
            ) : (
              title
            )}
          </div>
          {description && (
            <div className={cn("leading-relaxed text-muted-foreground-2", roomy ? "text-label" : "text-caption")}>
              {description}
            </div>
          )}
        </div>
      </div>
      {control && <div className={cn("shrink-0", stacked && "w-full")}>{control}</div>}
      {children}
    </div>
  )
}

export { SettingsSection, SettingsCard, SettingsRow }
