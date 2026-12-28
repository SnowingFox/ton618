"use client"

import * as React from "react"
import { cn } from "../../lib/utils"

export type DotGridLoaderShape = "sweep_3x3" | "sine_3x3" | "braille_3x3" | "braille_4x4"

export interface DotGridShapeSpec {
  dimension: number
  frames: readonly number[]
  defaultIntervalMs: number
}

function cellBit(dimension: number, row: number, col: number): number {
  const totalCells = dimension * dimension
  const index = row * dimension + col
  return 1 << (totalCells - 1 - index)
}

/** Build a clockwise perimeter ring orbit on an n×n grid. */
function buildOrbitFrames(dimension: number, tailLength: number): readonly number[] {
  const ring: Array<[number, number]> = []
  for (let c = 0; c < dimension; c++) ring.push([0, c])
  for (let r = 1; r < dimension; r++) ring.push([r, dimension - 1])
  for (let c = dimension - 2; c >= 0; c--) ring.push([dimension - 1, c])
  for (let r = dimension - 2; r >= 1; r--) ring.push([r, 0])

  const len = ring.length
  const frames: number[] = []
  for (let start = 0; start < len; start++) {
    let mask = 0
    for (let step = 0; step < tailLength; step++) {
      const [r, c] = ring[(start + step) % len]!
      mask |= cellBit(dimension, r, c)
    }
    frames.push(mask)
  }
  return frames
}

/**
 * Build a clockwise sweep: the center stays lit while an arc of `arcLength` border cells
 * turns clockwise one cell per frame, like a clock hand with a short trail. Frame 0 lights
 * the top row (12 o'clock), which is also the static pattern under reduced motion.
 */
function buildClockwiseSweepFrames(dimension: number, arcLength: number): readonly number[] {
  const ring: Array<[number, number]> = []
  for (let c = 0; c < dimension; c++) ring.push([0, c])
  for (let r = 1; r < dimension; r++) ring.push([r, dimension - 1])
  for (let c = dimension - 2; c >= 0; c--) ring.push([dimension - 1, c])
  for (let r = dimension - 2; r >= 1; r--) ring.push([r, 0])

  const center = Math.floor(dimension / 2)
  const centerBit = cellBit(dimension, center, center)
  const len = ring.length
  const frames: number[] = []
  for (let step = 0; step < len; step++) {
    const head = (step + arcLength - 1) % len
    let mask = centerBit
    for (let back = 0; back < arcLength; back++) {
      const [r, c] = ring[(head - back + len) % len]!
      mask |= cellBit(dimension, r, c)
    }
    frames.push(mask)
  }
  return frames
}

/** Build a diagonal wave sweeping across an n×n grid and back. */
function buildDiagonalWaveFrames(dimension: number): readonly number[] {
  const maxDiag = (dimension - 1) * 2
  const diagMasks: number[] = []
  for (let d = 0; d <= maxDiag; d++) {
    let mask = 0
    for (let r = 0; r < dimension; r++) {
      const c = d - r
      if (c >= 0 && c < dimension) {
        mask |= cellBit(dimension, r, c)
      }
    }
    diagMasks.push(mask)
  }

  const forward: number[] = []
  for (let d = 0; d < maxDiag; d++) {
    forward.push((diagMasks[d] ?? 0) | (diagMasks[d + 1] ?? 0))
  }
  const reverse = forward.slice(1, -1).reverse()
  return [...forward, ...reverse]
}

/**
 * Geometric dot-grid animation frames.
 * Bits are MSB-first from top-left cell (0,0) to bottom-right cell (n-1,n-1).
 */
export const DOT_GRID_LOADER_SHAPES: Record<DotGridLoaderShape, DotGridShapeSpec> = {
  sweep_3x3: {
    dimension: 3,
    frames: buildClockwiseSweepFrames(3, 3),
    defaultIntervalMs: 120,
  },
  sine_3x3: {
    dimension: 3,
    frames: buildDiagonalWaveFrames(3),
    defaultIntervalMs: 120,
  },
  braille_3x3: {
    dimension: 3,
    frames: buildOrbitFrames(3, 3),
    defaultIntervalMs: 110,
  },
  braille_4x4: {
    dimension: 4,
    frames: buildOrbitFrames(4, 4),
    defaultIntervalMs: 100,
  },
} as const

export interface DotGridLoaderProps
  extends Omit<React.SVGProps<SVGSVGElement>, "ref"> {
  /** Animation grid shape & frame sequence. Default: "sweep_3x3" (clockwise). */
  shape?: DotGridLoaderShape
  /** Rendered width and height in pixels (10–16 typical). Default: 12. */
  size?: number
  /** Milliseconds per frame. Default: shape-specific (100–120ms). 0 = a still frame. */
  intervalMs?: number
  /** Accessible label for screen readers. Default: "Loading". */
  label?: string
}

/**
 * Compact pixel dot-grid SVG activity indicator.
 * Renders rounded dots with smooth opacity transitions and a static pattern
 * fallback under `prefers-reduced-motion`.
 */
export function DotGridLoader({
  shape = "sweep_3x3",
  size = 12,
  intervalMs,
  label = "Loading",
  className,
  style,
  ...props
}: DotGridLoaderProps): React.JSX.Element {
  const spec = DOT_GRID_LOADER_SHAPES[shape]
  const effectiveInterval = intervalMs ?? spec.defaultIntervalMs
  const [frameIndex, setFrameIndex] = React.useState(0)
  const [reducedMotion, setReducedMotion] = React.useState(false)

  React.useEffect(() => {
    if (typeof window === "undefined" || !window.matchMedia) return
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)")
    const sync = () => setReducedMotion(mq.matches)
    sync()
    mq.addEventListener?.("change", sync)
    return () => mq.removeEventListener?.("change", sync)
  }, [])

  React.useEffect(() => {
    setFrameIndex(0)
    if (reducedMotion || spec.frames.length <= 1 || effectiveInterval <= 0) return
    const timer = window.setInterval(() => {
      setFrameIndex((prev) => (prev + 1) % spec.frames.length)
    }, effectiveInterval)
    return () => window.clearInterval(timer)
  }, [reducedMotion, spec.frames.length, effectiveInterval, shape])

  const dimension = spec.dimension
  const totalCells = dimension * dimension
  const still = reducedMotion || effectiveInterval <= 0
  const activeMask = spec.frames[still ? 0 : frameIndex % spec.frames.length] ?? 0

  const dotSize = 2.2
  const gap = 1.4
  const pitch = dotSize + gap
  const viewBoxSize = dimension * dotSize + (dimension - 1) * gap

  return (
    <svg
      role="status"
      aria-label={label}
      data-slot="dot-grid-loader"
      data-shape={shape}
      width={size}
      height={size}
      viewBox={`0 0 ${viewBoxSize} ${viewBoxSize}`}
      fill="none"
      style={{ width: size, height: size, ...style }}
      className={cn("inline-block shrink-0 text-current", className)}
      {...props}
    >
      {Array.from({ length: totalCells }, (_, idx) => {
        const row = Math.floor(idx / dimension)
        const col = idx % dimension
        const bitPosition = totalCells - 1 - idx
        const lit = ((activeMask >> bitPosition) & 1) === 1
        return (
          <rect
            key={idx}
            x={col * pitch}
            y={row * pitch}
            width={dotSize}
            height={dotSize}
            rx={0.65}
            fill="currentColor"
            style={{
              opacity: lit ? 0.85 : 0.16,
              transition: still ? "none" : "opacity 90ms ease",
            }}
          />
        )
      })}
    </svg>
  )
}
