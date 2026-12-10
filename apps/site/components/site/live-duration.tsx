"use client"

import * as React from "react"
import { durationSlotWidthCh, formatDuration } from "@ton618/ui/lib/duration"

/**
 * A ticking duration in a fixed-width tabular slot, so the row around it never
 * moves as seconds roll over.
 */
export function LiveDuration({
  startMs,
  className,
}: {
  startMs: number
  className?: string
}) {
  const [ms, setMs] = React.useState(startMs)

  React.useEffect(() => {
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return
    const started = performance.now()
    const id = window.setInterval(() => {
      setMs(startMs + (performance.now() - started))
    }, 1000)
    return () => window.clearInterval(id)
  }, [startMs])

  return (
    <span
      className={className}
      style={{
        display: "inline-block",
        minWidth: `${durationSlotWidthCh(ms)}ch`,
        textAlign: "right",
        fontVariantNumeric: "tabular-nums",
      }}
    >
      {formatDuration(ms)}
    </span>
  )
}
