"use client"

import * as React from "react"
import { cn } from "../../lib/utils"
import { TextShimmer, type TextShimmerTone } from "./text-shimmer"

export interface TextRollProps {
  /** Current status label to roll to. */
  text: string
  /** Minimum hold time in ms before switching to a newer status message. Default: 1200. */
  minHoldMs?: number
  /** Render the active label with GPU shimmer. */
  shimmer?: boolean
  shimmerTone?: TextShimmerTone
  /** Apply right-edge horizontal clipping fade mask. Default: true. */
  fadeRight?: boolean
  className?: string
}

const TRANSITION_MS = 300

/**
 * Rolling vertical status ticker (`minHoldMs = 1200`) with smooth enter/exit
 * transitions and soft vertical + horizontal edge fade masks.
 */
export function TextRoll({
  text,
  minHoldMs = 1200,
  shimmer = false,
  shimmerTone = "secondary",
  fadeRight = true,
  className,
}: TextRollProps): React.JSX.Element {
  const [displayed, setDisplayed] = React.useState(text)
  const [exiting, setExiting] = React.useState<string | null>(null)
  const [generation, setGeneration] = React.useState(0)

  const lastCommitRef = React.useRef<number>(Date.now())
  const pendingRef = React.useRef<string>(text)

  React.useEffect(() => {
    pendingRef.current = text
    if (text === displayed) return

    const elapsed = Date.now() - lastCommitRef.current
    const wait = Math.max(0, minHoldMs - elapsed)

    const holdTimer = window.setTimeout(() => {
      const next = pendingRef.current
      if (next === displayed) return
      lastCommitRef.current = Date.now()
      setExiting(displayed)
      setDisplayed(next)
      setGeneration((g) => g + 1)
    }, wait)

    return () => window.clearTimeout(holdTimer)
  }, [text, displayed, minHoldMs])

  React.useEffect(() => {
    if (exiting === null) return
    const clearTimer = window.setTimeout(() => {
      setExiting(null)
    }, TRANSITION_MS)
    return () => window.clearTimeout(clearTimer)
  }, [exiting, generation])

  const rootRef = React.useRef<HTMLSpanElement>(null)
  const enterRowRef = React.useRef<HTMLSpanElement>(null)
  const [overflowing, setOverflowing] = React.useState(false)

  React.useLayoutEffect(() => {
    if (!fadeRight) {
      setOverflowing(false)
      return
    }
    const measure = () => {
      const row = enterRowRef.current
      const labelEl = (row?.firstElementChild as HTMLElement | null) ?? row
      if (!labelEl) return
      setOverflowing(labelEl.scrollWidth > labelEl.clientWidth + 1)
    }
    measure()
    if (typeof ResizeObserver === "undefined") return
    const root = rootRef.current
    if (!root) return
    const observer = new ResizeObserver(measure)
    observer.observe(root)
    return () => observer.disconnect()
  }, [displayed, fadeRight, shimmer])

  const renderLabel = (label: string) =>
    shimmer ? (
      <TextShimmer tone={shimmerTone} className="truncate">
        {label}
      </TextShimmer>
    ) : (
      <span className="truncate">{label}</span>
    )

  const rolling = exiting !== null

  return (
    <span
      ref={rootRef}
      data-slot="text-roll"
      data-overflowing={overflowing || undefined}
      className={cn(
        "relative inline-grid h-5 min-w-0 items-center overflow-hidden text-[13px] leading-5",
        rolling && "glass-text-roll-mask-y",
        !rolling && fadeRight && overflowing && "glass-text-roll-mask-x",
        className
      )}
    >
      {exiting !== null && (
        <span
          key={`exit-${generation}`}
          aria-hidden="true"
          className="glass-text-roll-exit col-start-1 row-start-1 flex min-w-0 items-center whitespace-nowrap"
        >
          {renderLabel(exiting)}
        </span>
      )}
      <span
        ref={enterRowRef}
        key={`enter-${generation}`}
        className={cn(
          "col-start-1 row-start-1 flex min-w-0 items-center whitespace-nowrap",
          generation > 0 && "glass-text-roll-enter"
        )}
      >
        {renderLabel(displayed)}
      </span>
    </span>
  )
}
