"use client"

import * as React from "react"
import { Check, ChevronRight, Copy } from "lucide-react"

import { Collapse } from "../../lib/layout-motion"
import { copyText } from "../../lib/clipboard"
import { cn } from "../../lib/utils"
import { Button } from "./button"
import { Hint } from "./hint"
import { Pressable, type PressableProps } from "./pressable"

/**
 * The quiet line for Cloud and its sandboxes (TON-425): one sentence that says what happened and
 * what to do, and at most one action. No card, no border, no red text. Errors of model calls keep
 * their card (docs/design-system.md, "Errors").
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
  const glyph = (
    <span
      aria-hidden="true"
      data-slot="notice-glyph"
      className={cn(
        "size-1.5 shrink-0 rounded-full",
        tone === "error" ? "bg-destructive/60" : "bg-muted-foreground-3",
        block && "mr-2 inline-block align-middle"
      )}
    />
  )
  const toggle = more && (
    <Pressable
      type="button"
      data-slot="notice-details-toggle"
      aria-expanded={open}
      aria-controls={panelId}
      onClick={() => setOpen(!open)}
      className={cn(TOUCH, "inline-flex shrink-0 items-center gap-0.5 rounded-sm text-muted-foreground-2 transition-colors hover:text-foreground")}
    >
      Details
      <ChevronRight
        aria-hidden="true"
        className={cn(
          "size-3 transition-transform duration-150 motion-reduce:transition-none",
          open && "rotate-90"
        )}
      />
    </Pressable>
  )
  const panel = more && (
    <Collapse id={panelId} open={open} className="w-full min-w-0">
      <NoticeDetails details={details} />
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
          "min-w-0 text-label text-foreground/85",
          block
            ? "mx-auto flex w-full max-w-[380px] flex-col items-center gap-3 px-6 text-center"
            : "flex flex-col",
          className
        )}
        {...props}
      >
        {block ? (
          <>
            <p className="max-w-full text-balance break-words">
              {glyph}
              {sentence}
            </p>
            {action}
            {toggle}
            {panel}
          </>
        ) : (
          <>
            <div className="flex min-w-0 gap-2">
              <span className="flex h-[1lh] shrink-0 items-center">{glyph}</span>
              <div className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
                <span className="min-w-0 break-words">{sentence}</span>
                {(action || toggle) && (
                  <span className="inline-flex items-baseline gap-3 whitespace-nowrap">
                    {action}
                    {toggle}
                  </span>
                )}
              </div>
            </div>
            {more && <div className="pl-3.5">{panel}</div>}
          </>
        )}
      </div>
    </NoticeFormContext.Provider>
  )
}

/** The small text links are easier to hit with a finger than they look. */
const TOUCH = "relative pointer-coarse:after:absolute pointer-coarse:after:-inset-x-1.5 pointer-coarse:after:-inset-y-3"

/** The notice's one action: a quiet text link, or the outline button of a block. */
export function NoticeAction({ className, ...props }: PressableProps): React.JSX.Element {
  if (React.useContext(NoticeFormContext) === "block") {
    return <Button type="button" variant="outline" size="sm" data-slot="notice-action" {...props} />
  }
  return (
    <Pressable
      type="button"
      data-slot="notice-action"
      className={cn(
        TOUCH,
        "shrink-0 rounded-sm font-medium text-muted-foreground-1 transition-colors hover:text-foreground",
        className
      )}
      {...props}
    />
  )
}

function NoticeDetails({ details }: { details: readonly NoticeDetail[] }): React.JSX.Element {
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
      className="mt-1.5 flex min-w-0 flex-col gap-1.5 border-l-[0.5px] border-border-2 pl-3 text-left text-caption"
    >
      <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
        {details.map((d) => (
          <React.Fragment key={d.label}>
            <dt className="text-muted-foreground-2">{d.label}</dt>
            <dd className="max-h-40 min-w-0 overflow-y-auto break-words whitespace-pre-wrap text-muted-foreground-1">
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
        className={cn(TOUCH, "inline-flex w-fit items-center gap-1 rounded-sm text-muted-foreground-2 transition-colors hover:text-foreground")}
      >
        <Icon aria-hidden="true" className="size-3" />
        {copied ? "Copied" : "Copy"}
      </Pressable>
    </div>
  )
}
