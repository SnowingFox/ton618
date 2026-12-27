"use client"

import * as React from "react"
import { Info } from "lucide-react"

import { cn } from "../../lib/utils"
import { Tooltip, TooltipContent, TooltipTrigger } from "./tooltip"

export interface HintProps {
  /** The words on the page. */
  children: React.ReactNode
  /** What isn't obvious from them. Short: one sentence. */
  text: React.ReactNode
  side?: "top" | "bottom" | "left" | "right"
  className?: string
}

/**
 * An explanation that doesn't stand on the page (TON-535): the words have a dotted line, and hovering or focusing them shows it.
 * A touch screen has no hovering, so an "i" stands behind the words there, and a tap on either shows it.
 */
export function Hint({ children, text, side = "top", className }: HintProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false)
  const touched = React.useRef(false)
  const wasOpen = React.useRef(false)
  return (
    <Tooltip
      open={open}
      onOpenChange={(next) => {
        // A tap closes an open tooltip before its click arrives, and a focus that comes with the tap would open it again.
        if (!touched.current) setOpen(next)
        else if (!next) setOpen(false)
      }}
    >
      <TooltipTrigger
        closeOnClick={false}
        render={
          <span
            tabIndex={0}
            data-slot="hint"
            onPointerDown={(event) => {
              touched.current = event.pointerType === "touch"
              wasOpen.current = open
            }}
            onClick={(event) => {
              if (!touched.current) return
              event.preventDefault() // in a label the tap would also change its control
              event.stopPropagation()
              setOpen(!wasOpen.current)
            }}
            onBlur={() => {
              touched.current = false // the next focus may come from the keyboard
              setOpen(false)
            }}
            className={cn(
              "inline-flex min-w-0 max-w-full cursor-help items-center gap-1 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
              className
            )}
          />
        }
      >
        <span className="min-w-0 underline decoration-border-3 decoration-dotted underline-offset-4">{children}</span>
        <Info aria-hidden className="hidden size-3.5 shrink-0 text-muted-foreground-2 pointer-coarse:block" />
      </TooltipTrigger>
      <TooltipContent side={side}>{text}</TooltipContent>
    </Tooltip>
  )
}
