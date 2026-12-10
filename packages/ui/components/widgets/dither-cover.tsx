"use client"

import * as React from "react"
import { cn } from "../../lib/utils"
import { Ton618Mark } from "../../icons/ton618-mark"

/**
 * Classic 8x8 Bayer ordered dithering threshold matrix (0..63).
 */
const BAYER_8X8: readonly number[] = [
  0, 32, 8, 40, 2, 34, 10, 42,
  48, 16, 56, 24, 50, 18, 58, 26,
  12, 44, 4, 36, 14, 46, 6, 38,
  60, 28, 52, 20, 62, 30, 54, 22,
  3, 35, 11, 43, 1, 33, 9, 41,
  51, 19, 59, 27, 49, 17, 57, 25,
  15, 47, 7, 39, 13, 45, 5, 37,
  63, 31, 55, 23, 61, 29, 53, 21,
] as const

export interface DitherCoverProps {
  /** Whether the cover animation is active. When false, renders children immediately. */
  active?: boolean
  /** Reveal duration in milliseconds. Default: 850. */
  durationMs?: number
  /** Size of each pixel dither cell. Default: 4. */
  cell?: number
  /** Callback invoked once the dither dissolve completes. */
  onComplete?: () => void
  className?: string
  children?: React.ReactNode
}

/**
 * Optional 8x8 Bayer ordered-dither dissolve splash over `<Ton618Mark />` (or custom content).
 * Automatically settles immediately when `prefers-reduced-motion: reduce` is enabled.
 */
export function DitherCover({
  active = true,
  durationMs = 850,
  cell = 4,
  onComplete,
  className,
  children,
}: DitherCoverProps): React.JSX.Element {
  const canvasRef = React.useRef<HTMLCanvasElement>(null)
  const [done, setDone] = React.useState(!active)

  React.useEffect(() => {
    if (!active) {
      setDone(true)
      return
    }

    const reducedMotion =
      typeof window !== "undefined" &&
      window.matchMedia?.("(prefers-reduced-motion: reduce)").matches

    if (reducedMotion) {
      setDone(true)
      onComplete?.()
      return
    }

    const canvas = canvasRef.current
    const ctx = canvas?.getContext("2d")
    if (!canvas || !ctx) {
      setDone(true)
      onComplete?.()
      return
    }

    setDone(false)
    let rafId = 0
    const startTime = performance.now()

    const renderFrame = (now: number) => {
      const elapsed = now - startTime
      const progress = Math.min(1, elapsed / durationMs)
      const cols = Math.max(1, Math.ceil(canvas.offsetWidth / cell))
      const rows = Math.max(1, Math.ceil(canvas.offsetHeight / cell))

      if (canvas.width !== cols || canvas.height !== rows) {
        canvas.width = cols
        canvas.height = rows
      }

      ctx.clearRect(0, 0, cols, rows)
      ctx.fillStyle = getComputedStyle(canvas).color

      // Ease-out cubic dissolve from center outward
      const eased = 1 - Math.pow(1 - progress, 3)
      const cx = cols / 2
      const cy = rows / 2
      const maxDist = Math.hypot(cx, cy) || 1

      for (let r = 0; r < rows; r++) {
        const rowOff = (r % 8) * 8
        for (let c = 0; c < cols; c++) {
          const dist = Math.hypot(c + 0.5 - cx, r + 0.5 - cy) / maxDist
          const localProgress = Math.min(1, Math.max(0, eased * 1.45 - dist * 0.45))
          const threshold = ((BAYER_8X8[rowOff + (c % 8)] ?? 0) + 0.5) / 64
          if (1 - localProgress > threshold) {
            ctx.fillRect(c, r, 1, 1)
          }
        }
      }

      if (progress < 1) {
        rafId = requestAnimationFrame(renderFrame)
      } else {
        ctx.clearRect(0, 0, cols, rows)
        setDone(true)
        onComplete?.()
      }
    }

    rafId = requestAnimationFrame(renderFrame)
    return () => cancelAnimationFrame(rafId)
  }, [active, durationMs, cell, onComplete])

  return (
    <div
      data-slot="dither-cover"
      className={cn("relative inline-flex items-center justify-center overflow-hidden", className)}
    >
      {children ?? <Ton618Mark size={48} className="text-foreground" />}
      {!done && (
        <canvas
          ref={canvasRef}
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 size-full text-panel [image-rendering:pixelated]"
        />
      )}
    </div>
  )
}
