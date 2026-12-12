"use client"

import * as React from "react"
import { cn } from "../../lib/utils"

/**
 * Standard 4x4 ordered Bayer dithering threshold matrix (0..15).
 */
export const BAYER_4X4: readonly number[] = [
  0, 8, 2, 10,
  12, 4, 14, 6,
  3, 11, 1, 9,
  15, 7, 13, 5,
] as const

/**
 * Standard 8x8 ordered Bayer dithering threshold matrix (0..63).
 */
export const BAYER_8X8: readonly number[] = [
  0, 32, 8, 40, 2, 34, 10, 42,
  48, 16, 56, 24, 50, 18, 58, 26,
  12, 44, 4, 36, 14, 46, 6, 38,
  60, 28, 52, 20, 62, 30, 54, 22,
  3, 35, 11, 43, 1, 33, 9, 41,
  51, 19, 59, 27, 49, 17, 57, 25,
  15, 47, 7, 39, 13, 45, 5, 37,
  63, 31, 55, 23, 61, 29, 53, 21,
] as const

export interface BayerDitherCanvasProps {
  /** Starting density [0..1]. */
  from: number
  /** Ending density [0..1]. */
  to: number
  /** Gradient start offset [0..1) before ramp begins. Default: 0. */
  start?: number
  /** Diagonal slant [-1..1]; negative slants top-right to bottom-left. Default: 0. */
  slant?: number
  /** Pixel size of each dither cell in CSS px. Default: 2. */
  cell?: number
  className?: string
}

/**
 * Pixel-crisp 4x4 Bayer ordered-dithering `<canvas>`.
 * Uses `currentColor` (`getComputedStyle(canvas).color`) and re-draws automatically
 * on resize and theme/color-preset changes.
 */
export function BayerDitherCanvas({
  from,
  to,
  start = 0,
  slant = 0,
  cell = 2,
  className,
}: BayerDitherCanvasProps): React.JSX.Element {
  const canvasRef = React.useRef<HTMLCanvasElement>(null)

  React.useEffect(() => {
    const canvas = canvasRef.current
    const ctx = canvas?.getContext("2d")
    if (!canvas || !ctx) return

    const draw = () => {
      const cols = Math.ceil(canvas.offsetWidth / cell)
      const rows = Math.ceil(canvas.offsetHeight / cell)
      if (cols <= 0 || rows <= 0) return

      canvas.width = cols
      canvas.height = rows
      ctx.clearRect(0, 0, cols, rows)
      ctx.fillStyle = getComputedStyle(canvas).color

      const absSlant = Math.abs(slant)
      const denom = Math.max(1e-6, 1 - start)

      for (let row = 0; row < rows; row++) {
        const ny = (row + 0.5) / rows
        const yTerm = absSlant * (slant < 0 ? 1 - ny : ny)
        const rowOffset = (row % 4) * 4

        for (let col = 0; col < cols; col++) {
          const u = (1 - absSlant) * ((col + 0.5) / cols) + yTerm
          const t = Math.min(1, Math.max(0, (u - start) / denom))
          const density = from + (to - from) * t * t * (3 - 2 * t)
          const threshold = ((BAYER_4X4[rowOffset + (col % 4)] ?? 0) + 0.5) / 16
          if (density > threshold) {
            ctx.fillRect(col, row, 1, 1)
          }
        }
      }
    }

    draw()

    const resizeObserver = new ResizeObserver(draw)
    resizeObserver.observe(canvas)

    // Redraw whenever the root theme or color preset changes so currentColor stays fresh
    let themeObserver: MutationObserver | undefined
    if (typeof document !== "undefined") {
      themeObserver = new MutationObserver(draw)
      themeObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ["class", "data-color-theme", "style"],
      })
    }

    return () => {
      resizeObserver.disconnect()
      themeObserver?.disconnect()
    }
  }, [from, to, start, slant, cell])

  return (
    <canvas
      ref={canvasRef}
      aria-hidden="true"
      className={cn(
        "pointer-events-none absolute [image-rendering:pixelated]",
        className
      )}
    />
  )
}
