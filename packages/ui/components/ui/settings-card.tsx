import * as React from "react"

import { cn } from "../../lib/utils"

/**
 * `page` (TON-622): the look of Settings, with 64px rows, both lines at 13px, hairlines that stop
 * 16px before the edge and 14px section titles. `compact` is that of drawers, dialogs, Usage and Admin.
 */
export type SettingsLook = "compact" | "page"

const SettingsLookContext = React.createContext<SettingsLook>("compact")

export const SettingsLookProvider = SettingsLookContext.Provider

export function useSettingsLook(): SettingsLook {
  return React.useContext(SettingsLookContext)
}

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
  const page = useSettingsLook() === "page"
  return (
    <section
      data-slot="settings-section"
      data-titled={title ? "" : undefined}
      className={cn("flex min-w-0 flex-col", page ? "scroll-mt-10 gap-3" : "gap-2.5", className)}
      {...props}
    >
      {(title || description || action) && (
        <div className={cn("flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 px-0.5", page && "min-h-7 px-0")}>
          <div className="flex min-w-0 flex-col gap-0.5">
            {title && (
              <h2
                className={cn(
                  "flex items-center gap-1.5",
                  tone === "muted" ? "text-caption font-normal text-muted-foreground-2" : cn("font-medium text-foreground", page ? "text-body" : "text-label")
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
              <p className={cn("text-muted-foreground-2", page ? "text-label" : "text-caption")}>{description}</p>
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

/** A hairline above every row but the first, 16px in from both edges. */
const INSET_HAIRLINES =
  "[&>*+*]:relative [&>*+*]:before:pointer-events-none [&>*+*]:before:absolute [&>*+*]:before:inset-x-4 [&>*+*]:before:top-0 [&>*+*]:before:h-[0.5px] [&>*+*]:before:bg-border-1 [&>*+*]:before:content-['']"

/**
 * Grouped settings card: the card surface with 0.5px border-1 row dividers.
 */
function SettingsCard({ className, ...props }: React.ComponentProps<"div">) {
  const page = useSettingsLook() === "page"
  return (
    <div
      data-slot="settings-card"
      className={cn(
        "overflow-hidden",
        // On a phone the cards are wider than the titles, so that the rows have room.
        page ? cn(INSET_HAIRLINES, "max-md:-mx-4") : "divide-y-[0.5px] divide-border-1",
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
  icon,
  control,
  stacked = false,
  size = "default",
  className,
  children,
  ...props
}: SettingsRowProps) {
  const page = useSettingsLook() === "page"
  const roomy = size === "roomy"
  return (
    <div
      data-slot="settings-row"
      className={cn(
        "flex px-4 text-label",
        roomy ? "py-4" : "py-3",
        page && "min-h-16",
        stacked ? "flex-col gap-3" : cn("items-center justify-between", page ? "gap-6" : "gap-4"),
        className
      )}
      {...props}
    >
      <div className={cn("flex min-w-0", page ? "items-center gap-3" : "items-start gap-2.5")}>
        {icon && (
          <span className={cn("flex shrink-0 items-center text-muted-foreground-1", !page && "mt-0.5")}>
            {icon}
          </span>
        )}
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="font-medium text-foreground">{title}</div>
          {description && (
            <div className={cn("text-muted-foreground-2", page ? "text-label" : roomy ? "text-label leading-relaxed" : "text-caption leading-relaxed")}>
              {description}
            </div>
          )}
        </div>
      </div>
      {control && (
        <div className={cn("shrink-0", stacked ? "w-full" : page && "-my-1 flex items-center justify-end gap-2")}>{control}</div>
      )}
      {children}
    </div>
  )
}

export { SettingsSection, SettingsCard, SettingsRow }
