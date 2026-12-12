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

/** Deterministic 32-bit PRNG (Mulberry32). */
export function mulberry32(seed: number): () => number {
  let state = seed >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = Math.imul(state ^ (state >>> 15), 1 | state)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** Standard 8x8 ordered Bayer threshold in (0, 1) for integer grid cell (col, row). */
export function bayerThreshold8x8(col: number, row: number): number {
  const c = ((col % 8) + 8) % 8
  const r = ((row % 8) + 8) % 8
  return ((BAYER_8X8[r * 8 + c] ?? 0) + 0.5) / 64
}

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
  /** Ordered dithering matrix resolution. Default: "4x4". */
  matrix?: "4x4" | "8x8"
  /** Gently twinkle sparkle pixels across the dithered dots. Default: false. */
  twinkle?: boolean
  /** When false, pauses twinkle animation (e.g. while a parent popover is closed). Default: true. */
  active?: boolean
  className?: string
}

interface DitherTwinkleCell {
  col: number
  row: number
  phase: number
  speed: number
  cross: boolean
}

const TWINKLE_FRAME_INTERVAL_MS = 1000 / 20
const TWINKLE_SEED = 0x618d17e2

/**
 * Pixel-crisp 4x4 or 8x8 Bayer ordered-dithering `<canvas>`.
 * Uses `currentColor` (`getComputedStyle(canvas).color`) and re-draws automatically
 * on resize and theme/color-preset changes. When `twinkle` is enabled, gently
 * shimmers a small subset of active pixels while `active`, visible, and not
 * under `prefers-reduced-motion: reduce`.
 */
export function BayerDitherCanvas({
  from,
  to,
  start = 0,
  slant = 0,
  cell = 2,
  matrix = "4x4",
  twinkle = false,
  active = true,
  className,
}: BayerDitherCanvasProps): React.JSX.Element {
  const canvasRef = React.useRef<HTMLCanvasElement>(null)

  React.useEffect(() => {
    const canvas = canvasRef.current
    const ctx = canvas?.getContext("2d")
    if (!canvas || !ctx || typeof window === "undefined") return

    const offscreen = twinkle ? document.createElement("canvas") : null
    const offCtx = offscreen?.getContext("2d") ?? null
    let inkColor = ""
    let cols = 0
    let rows = 0
    let sparkles: DitherTwinkleCell[] = []
    let rafId = 0
    let lastFrameWallMs = 0
    let elapsedSec = 0

    const motionQuery = window.matchMedia?.("(prefers-reduced-motion: reduce)")
    let reducedMotion = Boolean(motionQuery?.matches)

    const buildStatic = () => {
      const nextCols = Math.ceil(canvas.offsetWidth / cell)
      const nextRows = Math.ceil(canvas.offsetHeight / cell)
      if (nextCols <= 0 || nextRows <= 0) return false

      cols = nextCols
      rows = nextRows
      canvas.width = cols
      canvas.height = rows
      inkColor = getComputedStyle(canvas).color

      const targetCanvas = offscreen ?? canvas
      const targetCtx = offCtx ?? ctx
      if (offscreen) {
        offscreen.width = cols
        offscreen.height = rows
      }

      targetCtx.clearRect(0, 0, cols, rows)
      targetCtx.fillStyle = inkColor
      targetCtx.globalAlpha = 1

      const absSlant = Math.abs(slant)
      const denom = Math.max(1e-6, 1 - start)
      const activeCells: Array<{ col: number; row: number; density: number }> = []

      for (let row = 0; row < rows; row++) {
        const ny = (row + 0.5) / rows
        const yTerm = absSlant * (slant < 0 ? 1 - ny : ny)
        const rowOffset4 = (row % 4) * 4

        for (let col = 0; col < cols; col++) {
          const u = (1 - absSlant) * ((col + 0.5) / cols) + yTerm
          const t = Math.min(1, Math.max(0, (u - start) / denom))
          const density = from + (to - from) * t * t * (3 - 2 * t)
          const threshold =
            matrix === "8x8"
              ? bayerThreshold8x8(col, row)
              : ((BAYER_4X4[rowOffset4 + (col % 4)] ?? 0) + 0.5) / 16
          if (density > threshold) {
            targetCtx.fillRect(col, row, 1, 1)
            if (twinkle && density > 0.14) {
              activeCells.push({ col, row, density })
            }
          }
        }
      }

      if (twinkle) {
        const rng = mulberry32(TWINKLE_SEED ^ (cols * 31 + rows))
        const desired = Math.min(20, Math.max(6, Math.round(activeCells.length * 0.045)))
        sparkles = []
        if (activeCells.length > 0) {
          let crosses = 0
          for (let i = 0; i < desired; i++) {
            const pick = activeCells[Math.floor(rng() * activeCells.length)]!
            const makeCross =
              crosses < 2 &&
              pick.density > 0.34 &&
              pick.col > 1 &&
              pick.col < cols - 2 &&
              pick.row > 1 &&
              pick.row < rows - 2
            if (makeCross) crosses++
            sparkles.push({
              col: pick.col,
              row: pick.row,
              phase: rng() * Math.PI * 2,
              speed: 1.0 + rng() * 1.6,
              cross: makeCross,
            })
          }
        }
      }

      return true
    }

    const drawTwinkleFrame = (tSec: number, animated: boolean) => {
      if (!offscreen || cols <= 0 || rows <= 0) return
      ctx.clearRect(0, 0, cols, rows)

      if (!animated) {
        ctx.globalAlpha = 1
        ctx.drawImage(offscreen, 0, 0)
        return
      }

      // Base halftone stays quiet while selected dither dots softly twinkle
      ctx.globalAlpha = 0.72
      ctx.drawImage(offscreen, 0, 0)

      ctx.fillStyle = inkColor
      for (let i = 0; i < sparkles.length; i++) {
        const s = sparkles[i]!
        const wave = 0.5 + 0.5 * Math.sin(tSec * s.speed + s.phase)
        const glint = Math.pow(wave, 1.6)
        ctx.globalAlpha = 0.28 + 0.72 * glint
        ctx.fillRect(s.col, s.row, 1, 1)

        if (s.cross && glint > 0.35) {
          ctx.globalAlpha = (glint - 0.35) * 0.65
          ctx.fillRect(s.col - 1, s.row, 1, 1)
          ctx.fillRect(s.col + 1, s.row, 1, 1)
          ctx.fillRect(s.col, s.row - 1, 1, 1)
          ctx.fillRect(s.col, s.row + 1, 1, 1)
        }
      }
      ctx.globalAlpha = 1
    }

    const stopLoop = () => {
      if (rafId !== 0) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
    }

    const shouldAnimate = () =>
      twinkle &&
      active &&
      !reducedMotion &&
      !(typeof document !== "undefined" && document.hidden)

    const tick = (nowMs: number) => {
      rafId = 0
      if (!shouldAnimate()) return
      if (lastFrameWallMs === 0) lastFrameWallMs = nowMs
      const deltaMs = nowMs - lastFrameWallMs
      if (deltaMs >= TWINKLE_FRAME_INTERVAL_MS) {
        elapsedSec += Math.min(0.15, deltaMs / 1000)
        lastFrameWallMs = nowMs
        drawTwinkleFrame(elapsedSec, true)
      }
      rafId = requestAnimationFrame(tick)
    }

    const syncLoop = () => {
      stopLoop()
      if (!twinkle) return
      if (!shouldAnimate()) {
        drawTwinkleFrame(0, false)
        return
      }
      lastFrameWallMs = 0
      drawTwinkleFrame(elapsedSec, true)
      rafId = requestAnimationFrame(tick)
    }

    const redraw = () => {
      if (buildStatic() && twinkle) {
        drawTwinkleFrame(shouldAnimate() ? elapsedSec : 0, shouldAnimate())
      }
    }

    if (buildStatic()) {
      syncLoop()
    }

    const resizeObserver =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(redraw)
        : undefined
    resizeObserver?.observe(canvas)

    // Redraw whenever the root theme or color preset changes so currentColor stays fresh
    let themeObserver: MutationObserver | undefined
    if (typeof document !== "undefined" && typeof MutationObserver !== "undefined") {
      themeObserver = new MutationObserver(redraw)
      themeObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ["class", "data-color-theme", "style"],
      })
    }

    const onVisibilityChange = () => {
      if (!twinkle) return
      if (document.hidden) {
        stopLoop()
        lastFrameWallMs = 0
      } else {
        syncLoop()
      }
    }
    if (twinkle && typeof document !== "undefined") {
      document.addEventListener("visibilitychange", onVisibilityChange)
    }

    const onMotionChange = (event: MediaQueryListEvent) => {
      reducedMotion = event.matches
      syncLoop()
    }
    if (twinkle) {
      motionQuery?.addEventListener?.("change", onMotionChange)
    }

    return () => {
      stopLoop()
      resizeObserver?.disconnect()
      themeObserver?.disconnect()
      if (twinkle && typeof document !== "undefined") {
        document.removeEventListener("visibilitychange", onVisibilityChange)
      }
      if (twinkle) {
        motionQuery?.removeEventListener?.("change", onMotionChange)
      }
    }
  }, [from, to, start, slant, cell, matrix, twinkle, active])

  return (
    <canvas
      ref={canvasRef}
      data-slot="bayer-dither-canvas"
      aria-hidden="true"
      className={cn(
        "pointer-events-none absolute [image-rendering:pixelated]",
        className
      )}
    />
  )
}
