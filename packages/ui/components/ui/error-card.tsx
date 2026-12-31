"use client"

import * as React from "react"
import { CircleAlert, Info, TriangleAlert } from "lucide-react"

import { Collapse } from "../../lib/layout-motion"
import { cn } from "../../lib/utils"
import { Button, type ButtonProps } from "./button"
import { NoticeDetails, NoticeDetailsToggle, type NoticeDetail } from "./notice"

/**
 * What stopped a turn (TON-618): one quiet card in the transcript. The small icon carries the severity,
 * the title says what happened, one or two muted lines say what helps, then the actions. No wash and no
 * coloured text. A provider's own words go into `details`.
 */
export type ErrorCardTone = "error" | "warning" | "neutral"

export interface ErrorCardProps extends Omit<React.ComponentProps<"div">, "title"> {
  /** `error`: something broke. `warning`: a limit or a refusal. `neutral`: the person has to choose. */
  tone?: ErrorCardTone
  title: React.ReactNode
  /** One main `ErrorCardAction`, then at most two quiet ones. */
  actions?: React.ReactNode
  details?: readonly NoticeDetail[]
  /** Say it to a screen reader when it appears. Cards of earlier turns stay quiet. */
  live?: boolean
  /** Start with the details open (pictures, tests). */
  defaultOpen?: boolean
}

const ICON = {
  error: [CircleAlert, "text-destructive"],
  warning: [TriangleAlert, "text-warning-fg"],
  neutral: [Info, "text-muted-foreground-2"],
} as const

export function ErrorCard({
  tone = "error",
  title,
  children,
  actions,
  details = [],
  live = false,
  defaultOpen = false,
  className,
  ...props
}: ErrorCardProps): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen)
  const panelId = React.useId()
  const [Icon, color] = ICON[tone]
  const more = details.length > 0
  return (
    <div
      data-slot="error-card"
      data-tone={tone}
      role={live ? "alert" : undefined}
      className={cn(
        "flex min-w-0 flex-col rounded-[var(--radius-card)] border-[0.5px] border-border-2 bg-card px-3 py-2 text-[13px] leading-[18px]",
        className,
      )}
      {...props}
    >
      <div className="flex min-w-0 items-start gap-1.5">
        <span className="flex h-[18px] shrink-0 items-center">
          <Icon aria-hidden="true" data-slot="error-card-icon" strokeWidth={2} className={cn("size-3.5", color)} />
        </span>
        <span data-slot="error-card-title" className="min-w-0 font-medium break-words text-foreground">
          {title}
        </span>
      </div>
      {children && (
        <div data-slot="error-card-text" className="mt-0.5 min-w-0 break-words text-muted-foreground-1">
          {children}
        </div>
      )}
      {(actions || more) && (
        <div data-slot="error-card-actions" className="mt-2 flex min-w-0 flex-wrap items-center gap-1.5">
          {actions}
          {more && <NoticeDetailsToggle open={open} onOpenChange={setOpen} controls={panelId} className="h-[var(--button-height-sm)]" />}
        </div>
      )}
      {more && (
        <Collapse id={panelId} open={open} className="w-full min-w-0">
          <NoticeDetails details={details} form="line" />
        </Collapse>
      )}
    </div>
  )
}

/** An action of the card. `quiet` for all but the main one. */
export function ErrorCardAction({ quiet = false, ...props }: Omit<ButtonProps, "variant" | "size"> & { quiet?: boolean }): React.JSX.Element {
  return <Button type="button" variant={quiet ? "ghost" : "outline"} size="sm" data-slot="error-card-action" {...props} />
}
