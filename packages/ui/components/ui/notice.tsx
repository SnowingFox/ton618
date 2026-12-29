"use client"

import * as React from "react"
import { AlertCircle, Check, ChevronRight, Copy, Info } from "lucide-react"

import { Collapse } from "../../lib/layout-motion"
import { copyText } from "../../lib/clipboard"
import { cn } from "../../lib/utils"
import { Button } from "./button"
import { Hint } from "./hint"
import { Pressable, type PressableProps } from "./pressable"

/**
 * Restrained flat notice strip/callout for Cloud, sandboxes, offline devices and non-model errors
 * (TON-425, TON-603). Uses a flat `bg-section` well with a subtle status icon and compact outline
 * `NoticeAction` controls. What stopped a turn is an `ErrorCard` (error-card.tsx).
 *
 * - `line`: in the transcript and in lists.
 * - `block`: instead of a panel that couldn't load.
 *
 * `tone="error"` is for real errors. Limits, waiting, paused and offline are `neutral`. Request
 * ids, codes and raw messages go into `details`, never into the sentence.
 */
export type NoticeForm = "line" | "block"
export type NoticeTone = "error" | "neutral"

export interface NoticeDetail {
  label: string
  value: string
}

export interface NoticeProps extends Omit<React.ComponentProps<"div">, "children"> {
  form?: NoticeForm
  tone?: NoticeTone
  /** One sentence in plain words. */
  children: React.ReactNode
  /** What is good to know but asks for nothing: a tooltip on the sentence, behind an "i" on a touch screen (TON-535). */
  hint?: React.ReactNode
  /** One `NoticeAction`, or a component that draws one. */
  action?: React.ReactNode
  /** What support needs. Hidden until "Details" is opened, and copied as a whole. */
  details?: readonly NoticeDetail[]
  /** Say it to a screen reader when it appears. Notices of earlier turns stay quiet. */
  live?: boolean
  /** Start with the details open (pictures, tests). */
  defaultOpen?: boolean
}

const NoticeFormContext = React.createContext<NoticeForm | null>(null)

/** Whether this is drawn inside a notice, where an action has the notice's look. */
export function useInNotice(): boolean {
  return React.useContext(NoticeFormContext) !== null
}

export function Notice({
  form = "line",
  tone = "error",
  children,
  hint,
  action,
  details = [],
  live = false,
  defaultOpen = false,
  className,
  ...props
}: NoticeProps): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen)
  const panelId = React.useId()
  const block = form === "block"
  const more = details.length > 0
  const sentence = hint ? <Hint text={hint}>{children}</Hint> : children
  const StatusIcon = tone === "error" ? AlertCircle : Info
  const glyph = (
    <StatusIcon
      aria-hidden="true"
      data-slot="notice-glyph"
      className={cn(
        block ? "size-4" : "size-3.5",
        "shrink-0",
        tone === "error" ? "text-destructive/80" : "text-muted-foreground-2",
      )}
    />
  )
  const toggle = more && <NoticeDetailsToggle open={open} onOpenChange={setOpen} controls={panelId} />
  const panel = more && (
    <Collapse id={panelId} open={open} className="w-full min-w-0">
      <NoticeDetails details={details} form={form} />
    </Collapse>
  )

  return (
    <NoticeFormContext.Provider value={form}>
      <div
        data-slot="notice"
        data-form={form}
        data-tone={tone}
        role={live ? (tone === "error" ? "alert" : "status") : undefined}
        className={cn(
          "min-w-0 text-foreground/85",
          block
            ? "mx-auto flex w-full max-w-[380px] flex-col items-center gap-2.5 px-6 text-center text-label"
            : "flex flex-col rounded-[var(--radius-card)] bg-section px-3 py-1.5 text-[12.5px] leading-[18px]",
          className,
        )}
        {...props}
      >
        {block ? (
          <>
            <span className="flex size-8 items-center justify-center rounded-full bg-section">
              {glyph}
            </span>
            <p className="max-w-full text-balance break-words">
              {sentence}
            </p>
            {(action || toggle) && (
              <div className="flex flex-wrap items-center justify-center gap-2 pt-0.5">
                {action}
                {toggle}
              </div>
            )}
            {panel}
          </>
        ) : (
          <>
            <div className="flex min-w-0 items-start gap-2.5">
              <span className="flex h-[var(--button-height-xs)] shrink-0 items-center">{glyph}</span>
              <div className="flex min-w-0 flex-1 flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
                <span className="min-w-0 max-w-prose py-[3px] break-words">{sentence}</span>
                {(action || toggle) && (
                  <span className="inline-flex shrink-0 flex-wrap items-center gap-1.5">
                    {action}
                    {toggle}
                  </span>
                )}
              </div>
            </div>
            {panel}
          </>
        )}
      </div>
    </NoticeFormContext.Provider>
  )
}

/** The small controls stay easy to hit on touch screens. */
const TOUCH = "relative pointer-coarse:after:absolute pointer-coarse:after:-inset-x-1.5 pointer-coarse:after:-inset-y-2"

/** The notice's action: a compact flat outline button inside a notice, or a quiet inline action outside one. */
export function NoticeAction({ className, ...props }: PressableProps): React.JSX.Element {
  const form = React.useContext(NoticeFormContext)
  if (form === "block") {
    return (
      <Button
        type="button"
        variant="outline"
        size="sm"
        data-slot="notice-action"
        className={cn("bg-card hover:border-border-3 hover:bg-card-hover", className)}
        {...props}
      />
    )
  }
  if (form === "line") {
    return (
      <Button
        type="button"
        variant="outline"
        size="xs"
        data-slot="notice-action"
        className={cn("bg-card hover:border-border-3 hover:bg-card-hover", className)}
        {...props}
      />
    )
  }
  return (
    <Pressable
      type="button"
      data-slot="notice-action"
      className={cn(
        TOUCH,
        "inline-flex shrink-0 items-center rounded-[var(--radius-button)] px-1.5 py-0.5 text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground",
        className,
      )}
      {...props}
    />
  )
}

/** Opens the details in place. */
export function NoticeDetailsToggle({ open, onOpenChange, controls, className }: {
  open: boolean
  onOpenChange: (open: boolean) => void
  controls: string
  className?: string
}): React.JSX.Element {
  return (
    <Pressable
      type="button"
      data-slot="notice-details-toggle"
      aria-expanded={open}
      aria-controls={controls}
      onClick={() => onOpenChange(!open)}
      className={cn(
        TOUCH,
        "inline-flex h-[var(--button-height-xs)] shrink-0 items-center gap-0.5 rounded-[var(--radius-button)] px-1.5 text-caption font-medium text-muted-foreground-2 transition-colors hover:bg-secondary/80 hover:text-foreground",
        className,
      )}
    >
      Details
      <ChevronRight
        aria-hidden="true"
        className={cn(
          "size-3 transition-transform duration-150 motion-reduce:transition-none",
          open && "rotate-90",
        )}
      />
    </Pressable>
  )
}

export function NoticeDetails({
  details,
  form,
}: {
  details: readonly NoticeDetail[]
  form: NoticeForm
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false)
  React.useEffect(() => {
    if (!copied) return
    const id = window.setTimeout(() => setCopied(false), 1500)
    return () => window.clearTimeout(id)
  }, [copied])
  const Icon = copied ? Check : Copy
  return (
    <div
      data-slot="notice-details"
      className={cn(
        "mt-2 flex min-w-0 flex-col gap-1.5 text-left text-caption",
        form === "block"
          ? "rounded-[var(--radius-card)] bg-section px-3 py-2"
          : "border-t-[0.5px] border-border-1 pt-2",
      )}
    >
      <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
        {details.map((d) => (
          <React.Fragment key={d.label}>
            <dt className="text-muted-foreground-2">{d.label}</dt>
            <dd className="max-h-40 min-w-0 overflow-y-auto font-mono text-[11.5px] break-words whitespace-pre-wrap text-muted-foreground-1">
              {d.value}
            </dd>
          </React.Fragment>
        ))}
      </dl>
      <Pressable
        type="button"
        data-slot="notice-copy"
        onClick={async () => {
          if (await copyText(details.map((d) => `${d.label}: ${d.value}`).join("\n"))) setCopied(true)
        }}
        className={cn(
          TOUCH,
          "-ml-1.5 inline-flex h-[var(--button-height-xs)] w-fit items-center gap-1 rounded-[var(--radius-button)] px-1.5 text-caption font-medium text-muted-foreground-2 transition-colors hover:bg-secondary/80 hover:text-foreground",
        )}
      >
        <Icon aria-hidden="true" className="size-3" />
        {copied ? "Copied" : "Copy"}
      </Pressable>
    </div>
  )
}
