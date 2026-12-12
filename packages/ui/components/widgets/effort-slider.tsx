"use client"

import * as React from "react"
import { cn } from "../../lib/utils"
import {
  EFFORT_DITHER_SEED,
  EFFORT_SWEEP_DURATION_MS,
  buildEffortSparks,
  evaluateEffortSweep,
  passesEffortBayer,
  sampleEffortHalftoneDensity,
  sampleSweepFrontierDensity,
  type EffortSweepState,
} from "./effort-slider-dither"

const THUMB_ZONE_PX = 18
const DITHER_CELL_PX = 2
const IDLE_FRAME_INTERVAL_MS = 1000 / 24
const SWEEP_FRAME_INTERVAL_MS = 1000 / 60

const useIsomorphicLayoutEffect =
  typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect

export interface EffortSliderProps<T extends string = string> {
  /** Ordered effort levels from lowest to highest (e.g. ["low", "medium", "high", "max"]). */
  efforts: readonly T[]
  /** Currently selected effort level. */
  value?: T
  /** Called as pointer drags or keyboard steps across levels. */
  onChange: (effort: T) => void
  /** Called when pointer capture ends or keyboard adjustment commits. */
  onCommit?: () => void
  disabled?: boolean
  /** Larger hit area for touch layouts. */
  touch?: boolean
  /** When true, clicking the currently selected step still fires onChange (e.g. to re-enable from off). */
  off?: boolean
  /** Show compact clickable step labels beneath the track (e.g. Low · Med · High · XHigh · Max). Default: true. */
  showLabels?: boolean
  /** Human-readable formatter for aria-valuetext and tooltips. */
  formatLabel?: (effort: T) => string
  /** Enable subtle pixel-star dither animation while visible (e.g. while a popover is open). Default: true. */
  animate?: boolean
  ariaLabel?: string
  className?: string
}

function defaultFormatLabel(effort: string): string {
  const lower = effort.toLowerCase()
  if (lower === "xhigh") return "XHigh"
  return effort.charAt(0).toUpperCase() + effort.slice(1)
}

function formatCompactStepLabel(effort: string, fullLabel: string): string {
  const lower = effort.toLowerCase()
  if (lower === "medium") return "Med"
  if (lower === "xhigh") return "XHigh"
  if (lower === "minimal") return "Min"
  return fullLabel
}

function thumbLeftCss(ratio: number): string {
  return `calc(2px + (100% - ${THUMB_ZONE_PX}px) * ${ratio})`
}

function drawMicroStar(
  ctx: CanvasRenderingContext2D,
  gx: number,
  gy: number,
  kind: "dot" | "cross",
  alpha: number,
  glint: number,
  minCol: number,
  maxCol: number,
  rows: number
): void {
  if (alpha < 0.02 || gx < minCol || gx > maxCol || gy < 0 || gy >= rows) return

  ctx.globalAlpha = alpha
  ctx.fillRect(gx, gy, 1, 1)

  if (kind === "cross" && glint > 0.28) {
    const armAlpha = alpha * (0.22 + 0.36 * glint)
    if (armAlpha >= 0.02) {
      ctx.globalAlpha = armAlpha
      if (gx - 1 >= minCol) ctx.fillRect(gx - 1, gy, 1, 1)
      if (gx + 1 <= maxCol) ctx.fillRect(gx + 1, gy, 1, 1)
      if (gy - 1 >= 0) ctx.fillRect(gx, gy - 1, 1, 1)
      if (gy + 1 < rows) ctx.fillRect(gx, gy + 1, 1, 1)
    }
  }
}

/**
 * Restrained monochrome stepped Reasoning Effort slider featuring pointer-capture
 * drag, crisp step notches, an animated 8x8 Bayer pixel-star dither fill bar with
 * sweeping effort-change transitions and thumb sparkles, clickable step labels,
 * and full ArrowLeft/ArrowRight keyboard navigation.
 */
export function EffortSlider<T extends string = string>({
  efforts,
  value,
  onChange,
  onCommit,
  disabled = false,
  touch = false,
  off = false,
  showLabels = true,
  formatLabel = defaultFormatLabel,
  animate = true,
  ariaLabel = "Reasoning effort",
  className,
}: EffortSliderProps<T>): React.JSX.Element {
  const rawIndex = value === undefined ? 0 : efforts.indexOf(value)
  const activeIndex = Math.max(0, rawIndex)
  const maxStep = Math.max(1, efforts.length - 1)
  const targetRatio = efforts.length <= 1 ? 1 : activeIndex / maxStep
  const currentEffort = efforts[activeIndex]
  const [hoveredIndex, setHoveredIndex] = React.useState<number | null>(null)

  const canvasRef = React.useRef<HTMLCanvasElement>(null)
  const thumbRef = React.useRef<HTMLSpanElement>(null)
  const hoveredRef = React.useRef(false)

  // Mutable sweep state shared between value updates and the canvas rAF loop
  const sweepRef = React.useRef<EffortSweepState>({
    fromRatio: targetRatio,
    toRatio: targetRatio,
    startMs: 0,
    durationMs: EFFORT_SWEEP_DURATION_MS,
  })
  const lastDisplayRatioRef = React.useRef(targetRatio)
  const triggerRedrawRef = React.useRef<(() => void) | null>(null)

  // Whenever targetRatio changes, start a smooth sweep from the current visual ratio
  useIsomorphicLayoutEffect(() => {
    if (Math.abs(sweepRef.current.toRatio - targetRatio) > 1e-4) {
      sweepRef.current = {
        fromRatio: lastDisplayRatioRef.current,
        toRatio: targetRatio,
        startMs: typeof performance !== "undefined" ? performance.now() : 0,
        durationMs: EFFORT_SWEEP_DURATION_MS,
      }
      triggerRedrawRef.current?.()
    }
  }, [targetRatio])

  useIsomorphicLayoutEffect(() => {
    const canvas = canvasRef.current
    const thumb = thumbRef.current
    const ctx = canvas?.getContext("2d")
    if (!canvas || !thumb || !ctx || typeof window === "undefined") return

    const { trackSparks, thumbSparks } = buildEffortSparks(EFFORT_DITHER_SEED)
    let primaryColor = ""
    let primaryFgColor = ""
    let isDark = false
    let cols = 0
    let rows = 0
    let rafId = 0
    let lastFrameWallMs = 0
    let elapsedSec = 0

    const motionQuery = window.matchMedia?.("(prefers-reduced-motion: reduce)")
    let reducedMotion = Boolean(motionQuery?.matches)

    const syncColorsAndSize = (): boolean => {
      const width = canvas.offsetWidth
      const height = canvas.offsetHeight
      const nextCols = Math.ceil(width / DITHER_CELL_PX)
      const nextRows = Math.ceil(height / DITHER_CELL_PX)
      if (nextCols <= 0 || nextRows <= 0) return false

      if (nextCols !== cols || nextRows !== rows) {
        cols = nextCols
        rows = nextRows
        canvas.width = cols
        canvas.height = rows
      }

      isDark =
        typeof document !== "undefined" &&
        document.documentElement.classList.contains("dark")
      primaryColor = getComputedStyle(canvas).color
      primaryFgColor = getComputedStyle(thumb).backgroundColor
      return true
    }

    const isAnimated = () => animate && !reducedMotion

    const drawFrame = (nowMs: number, tSec: number) => {
      if (cols <= 0 || rows <= 0) return
      const animated = isAnimated()
      const sweep = evaluateEffortSweep(sweepRef.current, nowMs, !animated)
      const ratio = sweep.displayRatio
      lastDisplayRatioRef.current = ratio

      // Keep thumb locked pixel-for-pixel to the sweeping dither edge
      thumb.style.left = thumbLeftCss(ratio)

      const thumbZoneCells = THUMB_ZONE_PX / DITHER_CELL_PX
      const usableCols = Math.max(0, cols - thumbZoneCells)
      const barRightCol = Math.min(cols, Math.round(thumbZoneCells + usableCols * ratio))
      const thumbLeftCol = Math.max(0, barRightCol - Math.round(thumbZoneCells))
      const hoverBoost = hoveredRef.current ? 1.16 : 1
      const sweepBoost = 1 + sweep.sweepEnergy * 0.45

      ctx.clearRect(0, 0, cols, rows)

      if (isDark) {
        // Dark mode: foreground-to-transparent 8x8 Bayer dither blending into the dark card
        // rather than rendering as an opaque pale slab.
        ctx.fillStyle = primaryColor

        // 1. Subtle translucent wash across the active fill so progress reads cleanly at rest
        if (barRightCol > 0) {
          const roundRightCap = barRightCol < cols && sweep.sweepEnergy < 0.15
          ctx.globalAlpha = 0.06
          if (roundRightCap && rows >= 4 && barRightCol >= 2) {
            ctx.fillRect(0, 0, barRightCol - 1, rows)
            ctx.fillRect(barRightCol - 1, 1, 1, rows - 2)
          } else {
            ctx.fillRect(0, 0, barRightCol, rows)
          }
        }

        // 2. Sweeping 8x8 Bayer dither frontier ahead of the moving edge
        if (animated && sweep.sweepEnergy > 0.01) {
          const frontierMax = Math.min(cols, barRightCol + 15)
          for (let row = 0; row < rows; row++) {
            for (let col = barRightCol; col < frontierMax; col++) {
              const fd = sampleSweepFrontierDensity(
                col,
                barRightCol,
                sweep.sweepEnergy,
                sweep.sweepDir
              )
              if (fd > 0 && passesEffortBayer(col, row, fd)) {
                ctx.globalAlpha = 0.22 + 0.32 * fd
                ctx.fillRect(col, row, 1, 1)
              }
            }
          }
        }

        // 3. Foreground-to-transparent 8x8 Bayer dither + traveling pixel shimmer
        if (thumbLeftCol > 0) {
          const span = Math.max(1, thumbLeftCol)
          for (let row = 0; row < rows; row++) {
            const ny = (row + 0.5) / rows
            for (let col = 0; col < thumbLeftCol; col++) {
              const u = (col + 0.5) / span
              const { density, shimmer } = sampleEffortHalftoneDensity(
                u,
                ny,
                tSec,
                animated
              )
              const edgeFade =
                animated && sweep.sweepEnergy > 0.01 && col >= thumbLeftCol - 5
                  ? sweep.sweepEnergy * 0.14
                  : 0
              // Dense foreground dither on the left dissolving smoothly to transparent dots near the thumb
              const fgDensity = Math.max(0.1, 0.88 - (density * 1.45 + edgeFade))
              if (passesEffortBayer(col, row, fgDensity)) {
                const baseAlpha = 0.24 + 0.14 * u
                ctx.globalAlpha = Math.min(0.66, (baseAlpha + shimmer * 0.24) * hoverBoost)
                ctx.fillRect(col, row, 1, 1)
              }
            }
          }

          // 4. Twinkling pixel stars embedded inside the dithered dark fill
          const maxStarCol = thumbLeftCol - 1
          for (let i = 0; i < trackSparks.length; i++) {
            const s = trackSparks[i]!
            const gx = Math.round(s.nx * cols)
            if (gx < 1 || gx > maxStarCol) continue
            const gy = Math.min(rows - 1, Math.max(0, Math.round(s.ny * (rows - 1))))

            const wave = animated
              ? 0.5 + 0.5 * Math.sin(tSec * s.speed + s.phase)
              : 0.65
            const glint = Math.pow(wave, 1.65)
            const alpha = s.brightness * (0.28 + 0.56 * glint) * hoverBoost
            drawMicroStar(ctx, gx, gy, s.kind, Math.min(0.85, alpha), glint, 1, maxStarCol, rows)
          }
        }

        // 5. Sparkle pixels clustered around the thumb (wake behind + quiet stardust ahead)
        for (let i = 0; i < thumbSparks.length; i++) {
          const sp = thumbSparks[i]!
          const bob = animated
            ? Math.sin(tSec * sp.speed * 0.65 + sp.phase) * sp.driftAmp
            : 0
          const anchor = sp.ahead ? barRightCol : thumbLeftCol
          const gx = Math.round(anchor + sp.offsetCols + bob)
          const gy = Math.min(rows - 1, Math.max(0, Math.round(sp.ny * (rows - 1))))

          const wave = animated
            ? 0.5 + 0.5 * Math.sin(tSec * sp.speed + sp.phase)
            : 0.58
          const glint = Math.pow(wave, 1.5)

          if (!sp.ahead) {
            if (gx < 1 || gx >= thumbLeftCol) continue
            const alpha = Math.min(
              0.88,
              sp.brightness * (0.3 + 0.54 * glint) * hoverBoost * sweepBoost
            )
            drawMicroStar(
              ctx,
              gx,
              gy,
              i === 0 ? "cross" : "dot",
              alpha,
              glint,
              1,
              thumbLeftCol - 1,
              rows
            )
          } else {
            if (gx <= barRightCol || gx >= cols - 1) continue
            const alpha = Math.min(
              0.52,
              sp.brightness * (0.14 + 0.34 * glint) * hoverBoost * sweepBoost
            )
            drawMicroStar(ctx, gx, gy, "dot", alpha, glint, barRightCol + 1, cols - 2, rows)
          }
        }

        ctx.globalAlpha = 1
        return
      }

      // Light mode: solid ink anchor on the left opening via 8x8 Bayer halftone toward the thumb
      // 1. Base solid primary fill with subtle rounded right cap when resting
      ctx.fillStyle = primaryColor
      ctx.globalAlpha = 1
      if (barRightCol > 0) {
        const roundRightCap = barRightCol < cols && sweep.sweepEnergy < 0.15
        if (roundRightCap && rows >= 4 && barRightCol >= 2) {
          ctx.fillRect(0, 0, barRightCol - 1, rows)
          ctx.fillRect(barRightCol - 1, 1, 1, rows - 2)
        } else {
          ctx.fillRect(0, 0, barRightCol, rows)
        }
      }

      // 2. Sweeping 8x8 Bayer dither frontier ahead of the moving edge
      if (animated && sweep.sweepEnergy > 0.01) {
        const frontierMax = Math.min(cols, barRightCol + 15)
        for (let row = 0; row < rows; row++) {
          for (let col = barRightCol; col < frontierMax; col++) {
            const fd = sampleSweepFrontierDensity(
              col,
              barRightCol,
              sweep.sweepEnergy,
              sweep.sweepDir
            )
            if (fd > 0 && passesEffortBayer(col, row, fd)) {
              ctx.globalAlpha = 0.72 + 0.28 * fd
              ctx.fillRect(col, row, 1, 1)
            }
          }
        }
      }

      // 3. 8x8 Bayer dotted gradient + traveling pixel shimmer inside the filled bar
      if (thumbLeftCol > 0) {
        ctx.fillStyle = primaryFgColor
        const span = Math.max(1, thumbLeftCol)

        for (let row = 0; row < rows; row++) {
          const ny = (row + 0.5) / rows
          for (let col = 0; col < thumbLeftCol; col++) {
            const u = (col + 0.5) / span
            const { density, shimmer } = sampleEffortHalftoneDensity(
              u,
              ny,
              tSec,
              animated
            )
            // During sweep transitions, open the trailing edge slightly for crisp pixel dissolve
            const edgeFade =
              animated && sweep.sweepEnergy > 0.01 && col >= thumbLeftCol - 5
                ? sweep.sweepEnergy * 0.12
                : 0

            if (passesEffortBayer(col, row, density + edgeFade)) {
              ctx.globalAlpha = 0.34 + shimmer * 0.26
              ctx.fillRect(col, row, 1, 1)
            }
          }
        }

        // 4. Twinkling pixel stars embedded inside the filled dark/dithered region
        const maxStarCol = thumbLeftCol - 1
        for (let i = 0; i < trackSparks.length; i++) {
          const s = trackSparks[i]!
          const gx = Math.round(s.nx * cols)
          if (gx < 1 || gx > maxStarCol) continue
          const gy = Math.min(rows - 1, Math.max(0, Math.round(s.ny * (rows - 1))))

          const wave = animated
            ? 0.5 + 0.5 * Math.sin(tSec * s.speed + s.phase)
            : 0.65
          const glint = Math.pow(wave, 1.65)
          const alpha = s.brightness * (0.24 + 0.62 * glint) * hoverBoost
          drawMicroStar(ctx, gx, gy, s.kind, Math.min(0.9, alpha), glint, 1, maxStarCol, rows)
        }
      }

      // 5. Sparkle pixels clustered around the thumb (wake behind + quiet stardust ahead)
      for (let i = 0; i < thumbSparks.length; i++) {
        const sp = thumbSparks[i]!
        const bob = animated
          ? Math.sin(tSec * sp.speed * 0.65 + sp.phase) * sp.driftAmp
          : 0
        const anchor = sp.ahead ? barRightCol : thumbLeftCol
        const gx = Math.round(anchor + sp.offsetCols + bob)
        const gy = Math.min(rows - 1, Math.max(0, Math.round(sp.ny * (rows - 1))))

        const wave = animated
          ? 0.5 + 0.5 * Math.sin(tSec * sp.speed + sp.phase)
          : 0.58
        const glint = Math.pow(wave, 1.5)

        if (!sp.ahead) {
          if (gx < 1 || gx >= thumbLeftCol) continue
          ctx.fillStyle = primaryFgColor
          const alpha = Math.min(
            0.94,
            sp.brightness * (0.34 + 0.58 * glint) * hoverBoost * sweepBoost
          )
          drawMicroStar(
            ctx,
            gx,
            gy,
            i === 0 ? "cross" : "dot",
            alpha,
            glint,
            1,
            thumbLeftCol - 1,
            rows
          )
        } else {
          if (gx <= barRightCol || gx >= cols - 1) continue
          ctx.fillStyle = primaryColor
          const alpha = Math.min(
            0.72,
            sp.brightness * (0.2 + 0.42 * glint) * hoverBoost * sweepBoost
          )
          drawMicroStar(ctx, gx, gy, "dot", alpha, glint, barRightCol + 1, cols - 2, rows)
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

    const shouldRunLoop = () =>
      isAnimated() && !(typeof document !== "undefined" && document.hidden)

    const tick = (nowMs: number) => {
      rafId = 0
      if (!shouldRunLoop()) return
      if (lastFrameWallMs === 0) lastFrameWallMs = nowMs

      const sweep = evaluateEffortSweep(sweepRef.current, nowMs, false)
      const interval = sweep.active
        ? SWEEP_FRAME_INTERVAL_MS
        : IDLE_FRAME_INTERVAL_MS
      const deltaMs = nowMs - lastFrameWallMs

      if (deltaMs >= interval) {
        elapsedSec += Math.min(0.12, deltaMs / 1000)
        lastFrameWallMs = nowMs
        drawFrame(nowMs, elapsedSec)
      }

      rafId = requestAnimationFrame(tick)
    }

    const syncLoop = () => {
      stopLoop()
      const nowMs = typeof performance !== "undefined" ? performance.now() : 0
      if (!shouldRunLoop()) {
        drawFrame(nowMs, 0)
        return
      }
      lastFrameWallMs = 0
      drawFrame(nowMs, elapsedSec)
      rafId = requestAnimationFrame(tick)
    }

    triggerRedrawRef.current = () => {
      const nowMs = typeof performance !== "undefined" ? performance.now() : 0
      drawFrame(nowMs, isAnimated() ? elapsedSec : 0)
      if (shouldRunLoop() && rafId === 0) {
        lastFrameWallMs = 0
        rafId = requestAnimationFrame(tick)
      }
    }

    if (syncColorsAndSize()) {
      syncLoop()
    }

    const onResizeOrTheme = () => {
      if (syncColorsAndSize()) {
        const nowMs = typeof performance !== "undefined" ? performance.now() : 0
        drawFrame(nowMs, isAnimated() ? elapsedSec : 0)
      }
    }

    const resizeObserver =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(onResizeOrTheme)
        : undefined
    resizeObserver?.observe(canvas)

    let themeObserver: MutationObserver | undefined
    if (typeof document !== "undefined" && typeof MutationObserver !== "undefined") {
      themeObserver = new MutationObserver(onResizeOrTheme)
      themeObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ["class", "data-color-theme", "style"],
      })
    }

    const onVisibilityChange = () => {
      if (document.hidden) {
        stopLoop()
        lastFrameWallMs = 0
      } else {
        syncLoop()
      }
    }
    if (typeof document !== "undefined") {
      document.addEventListener("visibilitychange", onVisibilityChange)
    }

    const onMotionChange = (event: MediaQueryListEvent) => {
      reducedMotion = event.matches
      syncLoop()
    }
    motionQuery?.addEventListener?.("change", onMotionChange)

    return () => {
      triggerRedrawRef.current = null
      stopLoop()
      resizeObserver?.disconnect()
      themeObserver?.disconnect()
      if (typeof document !== "undefined") {
        document.removeEventListener("visibilitychange", onVisibilityChange)
      }
      motionQuery?.removeEventListener?.("change", onMotionChange)
    }
  }, [animate, touch])

  const resolveIndexFromClientX = React.useCallback(
    (e: React.PointerEvent<HTMLDivElement>): number => {
      const rect = e.currentTarget.getBoundingClientRect()
      const usableWidth = Math.max(1, rect.width - THUMB_ZONE_PX)
      const ratio = Math.min(
        1,
        Math.max(0, (e.clientX - rect.left - THUMB_ZONE_PX / 2) / usableWidth)
      )
      return Math.round(ratio * (efforts.length - 1))
    },
    [efforts.length]
  )

  const pickFromClientX = React.useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (disabled || efforts.length === 0) return
      const next = efforts[resolveIndexFromClientX(e)]
      if (next !== undefined && (off || next !== value)) {
        onChange(next)
      }
    },
    [disabled, efforts, off, value, onChange, resolveIndexFromClientX]
  )

  const tickLeft = (index: number) =>
    `calc(${THUMB_ZONE_PX / 2}px + (100% - ${THUMB_ZONE_PX}px) * ${index / maxStep})`

  const handlePointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (disabled) return
    e.stopPropagation()
    e.currentTarget.setPointerCapture(e.pointerId)
    pickFromClientX(e)
  }

  const handlePointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    if (disabled || efforts.length === 0) return
    hoveredRef.current = true
    setHoveredIndex(resolveIndexFromClientX(e))
    if (e.buttons === 1) {
      pickFromClientX(e)
    }
  }

  const handlePointerLeave = () => {
    hoveredRef.current = false
    setHoveredIndex(null)
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (disabled || efforts.length === 0) return
    let nextIndex = activeIndex
    if (e.key === "ArrowLeft" || e.key === "ArrowDown") {
      nextIndex = Math.max(0, activeIndex - 1)
    } else if (e.key === "ArrowRight" || e.key === "ArrowUp") {
      nextIndex = Math.min(efforts.length - 1, activeIndex + 1)
    } else if (e.key === "Home") {
      nextIndex = 0
    } else if (e.key === "End") {
      nextIndex = efforts.length - 1
    } else {
      return
    }

    e.preventDefault()
    const next = efforts[nextIndex]
    if (next !== undefined && (off || next !== value)) {
      onChange(next)
      onCommit?.()
    }
  }

  const handleStepSelect = (effort: T) => {
    if (disabled) return
    if (off || effort !== value) {
      onChange(effort)
      onCommit?.()
    }
  }

  const hoveredEffort =
    hoveredIndex !== null ? efforts[hoveredIndex] : undefined

  return (
    <div
      data-slot="effort-slider-root"
      className={cn("flex w-full flex-col gap-1", className)}
    >
      <div
        role="slider"
        data-slot="effort-slider"
        tabIndex={disabled ? -1 : 0}
        aria-label={ariaLabel}
        aria-disabled={disabled || undefined}
        aria-valuemin={0}
        aria-valuemax={Math.max(0, efforts.length - 1)}
        aria-valuenow={activeIndex}
        aria-valuetext={currentEffort ? formatLabel(currentEffort) : undefined}
        title={hoveredEffort ? formatLabel(hoveredEffort) : currentEffort ? formatLabel(currentEffort) : undefined}
        className={cn(
          "group/slider w-full touch-none rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring/60",
          disabled ? "cursor-not-allowed opacity-50" : "cursor-pointer",
          touch && "-my-2 py-2"
        )}
        onMouseDown={(e) => {
          if (!disabled) e.preventDefault()
        }}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerLeave={handlePointerLeave}
        onLostPointerCapture={() => {
          if (!disabled) onCommit?.()
        }}
        onKeyDown={handleKeyDown}
      >
        <div
          className={cn(
            "relative w-full overflow-hidden rounded-md bg-secondary ring-1 ring-inset ring-border-1 dark:bg-black/25",
            touch ? "h-9" : "h-7"
          )}
        >
          {/* Subtle step notches (naturally covered as the opaque dither fill sweeps over them) */}
          {efforts.map((effort, index) =>
            index === 0 ? null : (
              <span
                key={effort}
                aria-hidden="true"
                className={cn(
                  "absolute top-1/2 h-2 w-px -translate-x-1/2 -translate-y-1/2 transition-colors duration-150",
                  hoveredIndex === index ? "bg-foreground/50" : "bg-border-3"
                )}
                style={{ left: tickLeft(index) }}
              />
            )
          )}

          {/* Pixel-star 8x8 Bayer dithered fill + sweeping transition frontier */}
          <canvas
            ref={canvasRef}
            data-slot="effort-slider-canvas"
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 size-full text-primary [image-rendering:pixelated]"
          />

          {/* Sleek thumb locked to the animated dither fill ratio */}
          <span
            ref={thumbRef}
            data-slot="effort-slider-thumb"
            aria-hidden="true"
            style={{ left: thumbLeftCss(targetRatio) }}
            className="pointer-events-none absolute inset-y-1 w-3.5 rounded-[3px] bg-primary-foreground shadow-sm transition-transform duration-150 ease-out group-active/slider:scale-95 motion-reduce:transition-none dark:bg-foreground/90 dark:shadow-[0_1px_2px_oklch(0%_0_0/0.6)]"
          />
        </div>
      </div>

      {showLabels && efforts.length > 1 && (
        <div
          data-slot="effort-slider-labels"
          className="flex items-center justify-between gap-1 px-0.5"
        >
          {efforts.map((effort, index) => {
            const full = formatLabel(effort)
            const compact = formatCompactStepLabel(effort, full)
            const isSelected = index === activeIndex
            const isHovered = index === hoveredIndex
            return (
              <button
                key={effort}
                type="button"
                disabled={disabled}
                title={full}
                onClick={() => handleStepSelect(effort)}
                className={cn(
                  "rounded-xs px-0.5 py-0.5 text-[10.5px] leading-none transition-colors outline-none select-none focus-visible:ring-1 focus-visible:ring-ring/50",
                  disabled ? "cursor-not-allowed opacity-50" : "cursor-pointer",
                  isSelected
                    ? "font-medium text-foreground"
                    : isHovered
                      ? "text-muted-foreground-1"
                      : "text-muted-foreground-3 hover:text-muted-foreground-1"
                )}
              >
                {compact}
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}
