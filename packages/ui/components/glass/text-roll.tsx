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
  /**
   * Words the label is at least as wide as (invisible, in the same grid cell), so text after
   * the roll can line up with another line's column (e.g. "Thinking for 11s" under
   * "Working for 38s").
   */
  minWidthText?: readonly string[]
  className?: string
}

const TRANSITION_MS = 300

const useIsomorphicLayoutEffect =
  typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect

/** Remaining hold time in ms before TextRoll may roll to newer text. */
export function computeTextRollHoldDelay(
  lastCommitMs: number,
  nowMs: number,
  minHoldMs: number
): number {
  const elapsed = Math.max(0, nowMs - lastCommitMs)
  return Math.max(0, minHoldMs - elapsed)
}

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
  minWidthText,
  className,
}: TextRollProps): React.JSX.Element {
  const [displayed, setDisplayed] = React.useState(text)
  const [exiting, setExiting] = React.useState<string | null>(null)
  const [generation, setGeneration] = React.useState(0)

  const lastCommitRef = React.useRef<number>(Date.now())
  const pendingRef = React.useRef<string>(text)
  const displayedRef = React.useRef<string>(displayed)
  displayedRef.current = displayed

  const holdTimerRef = React.useRef<number | null>(null)
  const clearTimerRef = React.useRef<number | null>(null)

  const cancelHoldTimer = React.useCallback(() => {
    if (holdTimerRef.current !== null) {
      window.clearTimeout(holdTimerRef.current)
      holdTimerRef.current = null
    }
  }, [])

  const cancelClearTimer = React.useCallback(() => {
    if (clearTimerRef.current !== null) {
      window.clearTimeout(clearTimerRef.current)
      clearTimerRef.current = null
    }
  }, [])

  React.useEffect(() => {
    return () => {
      cancelHoldTimer()
      cancelClearTimer()
    }
  }, [cancelHoldTimer, cancelClearTimer])

  React.useEffect(() => {
    pendingRef.current = text
    cancelHoldTimer()
    if (text === displayedRef.current) return

    const commit = () => {
      holdTimerRef.current = null
      const next = pendingRef.current
      const prev = displayedRef.current
      if (next === prev) return
      lastCommitRef.current = Date.now()
      displayedRef.current = next
      setExiting(prev)
      setDisplayed(next)
      setGeneration((g) => g + 1)
    }

    const wait = computeTextRollHoldDelay(
      lastCommitRef.current,
      Date.now(),
      minHoldMs
    )
    if (wait === 0) {
      commit()
      return
    }

    holdTimerRef.current = window.setTimeout(commit, wait)
    return cancelHoldTimer
  }, [text, minHoldMs, cancelHoldTimer])

  React.useEffect(() => {
    cancelClearTimer()
    if (exiting === null) return
    clearTimerRef.current = window.setTimeout(() => {
      clearTimerRef.current = null
      setExiting(null)
    }, TRANSITION_MS)
    return cancelClearTimer
  }, [exiting, generation, cancelClearTimer])

  const rootRef = React.useRef<HTMLSpanElement>(null)
  const enterRowRef = React.useRef<HTMLSpanElement>(null)
  const [overflowing, setOverflowing] = React.useState(false)

  const measureOverflow = React.useCallback(() => {
    if (!fadeRight) {
      setOverflowing((prev) => (prev ? false : prev))
      return
    }
    const row = enterRowRef.current
    const labelEl = (row?.firstElementChild as HTMLElement | null) ?? row
    if (!labelEl) return
    const next = labelEl.scrollWidth > labelEl.clientWidth + 1
    setOverflowing((prev) => (prev === next ? prev : next))
  }, [fadeRight])

  useIsomorphicLayoutEffect(() => {
    measureOverflow()
  }, [measureOverflow, displayed, shimmer])

  React.useEffect(() => {
    if (!fadeRight || typeof ResizeObserver === "undefined") return
    const root = rootRef.current
    if (!root) return
    const observer = new ResizeObserver(measureOverflow)
    observer.observe(root)
    return () => observer.disconnect()
  }, [fadeRight, measureOverflow])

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
      style={{ contain: "layout paint" }}
      className={cn(
        "relative inline-grid h-5 min-w-0 items-center overflow-hidden text-[13px] leading-5",
        rolling && "glass-text-roll-mask-y",
        !rolling && fadeRight && overflowing && "glass-text-roll-mask-x",
        className
      )}
    >
      {minWidthText?.map((word) => (
        <span
          key={`min-${word}`}
          aria-hidden="true"
          className="invisible col-start-1 row-start-1 h-5 whitespace-nowrap"
        >
          {word}
        </span>
      ))}
      {/* Reduced motion drops the roll, so hide the outgoing label instead of painting it over the new one. */}
      {exiting !== null && (
        <span
          key={`exit-${generation}`}
          aria-hidden="true"
          className="glass-text-roll-exit col-start-1 row-start-1 flex h-5 min-w-0 items-center whitespace-nowrap motion-reduce:invisible"
        >
          {renderLabel(exiting)}
        </span>
      )}
      <span
        ref={enterRowRef}
        key={`enter-${generation}`}
        className={cn(
          "col-start-1 row-start-1 flex h-5 min-w-0 items-center whitespace-nowrap",
          generation > 0 && "glass-text-roll-enter"
        )}
      >
        {renderLabel(displayed)}
      </span>
    </span>
  )
}
