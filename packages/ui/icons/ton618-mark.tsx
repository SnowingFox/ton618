import type * as React from "react"
import { cn } from "../lib/utils"

export interface Ton618MarkProps extends React.SVGProps<SVGSVGElement> {
  /** Pixel size shortcut (applies to width and height unless overridden by className). */
  size?: number | string
}

/**
 * 16x16 pixel-art supermassive black hole & tilted accretion ring emblem.
 * Integer-aligned crisp edges (`shapeRendering="crispEdges"`), monochrome `currentColor`.
 */
const PIXEL_RECTS: ReadonlyArray<readonly [x: number, y: number, w: number, h: number]> = [
  // Top gravitational-lensed photon arch
  [5, 0, 6, 1],
  [3, 1, 3, 1],
  [10, 1, 3, 1],
  [2, 2, 2, 1],
  [12, 2, 2, 1],
  [2, 3, 1, 1],
  [13, 3, 1, 1],

  // Side lensed ring + tilted accretion disk sweeping bottom-left to top-right
  [1, 4, 1, 1],
  [14, 4, 2, 1],

  [1, 5, 1, 1],
  [11, 5, 4, 1],

  [1, 6, 1, 1],
  [9, 6, 4, 1],
  [14, 6, 1, 1],

  [1, 7, 1, 1],
  [7, 7, 4, 1],
  [14, 7, 1, 1],

  [1, 8, 1, 1],
  [5, 8, 4, 1],
  [14, 8, 1, 1],

  [1, 9, 1, 1],
  [3, 9, 4, 1],
  [14, 9, 1, 1],

  [1, 10, 4, 1],
  [14, 10, 1, 1],

  [0, 11, 2, 1],
  [14, 11, 1, 1],

  // Bottom gravitational-lensed photon arch
  [2, 12, 1, 1],
  [13, 12, 1, 1],
  [2, 13, 2, 1],
  [12, 13, 2, 1],
  [3, 14, 3, 1],
  [10, 14, 3, 1],
  [5, 15, 6, 1],
]

export function Ton618Mark({
  size = 16,
  className,
  ...props
}: Ton618MarkProps): React.JSX.Element {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 16 16"
      width={size}
      height={size}
      fill="currentColor"
      shapeRendering="crispEdges"
      aria-hidden="true"
      className={cn("shrink-0", className)}
      {...props}
    >
      {PIXEL_RECTS.map(([x, y, w, h]) => (
        <rect key={`${x}-${y}`} x={x} y={y} width={w} height={h} />
      ))}
    </svg>
  )
}

export interface Ton618WordmarkProps extends React.HTMLAttributes<HTMLSpanElement> {
  markSize?: number
  showMark?: boolean
}

export function Ton618Wordmark({
  markSize = 18,
  showMark = true,
  className,
  ...props
}: Ton618WordmarkProps): React.JSX.Element {
  return (
    <span
      data-slot="ton618-wordmark"
      className={cn(
        "inline-flex items-center gap-2 font-sans text-sm font-semibold tracking-tight text-foreground select-none",
        className
      )}
      {...props}
    >
      {showMark && <Ton618Mark size={markSize} />}
      <span className="tracking-[-0.03em]">TON 618</span>
    </span>
  )
}

/**
 * Self-contained adaptive SVG favicon string with embedded light/dark preference media query.
 */
export const TON618_FAVICON_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" shape-rendering="crispEdges"><style>rect{fill:#18181b}@media(prefers-color-scheme:dark){rect{fill:#f4f4f5}}</style>${PIXEL_RECTS.map(([x, y, w, h]) => `<rect x="${x}" y="${y}" width="${w}" height="${h}"/>`).join("")}</svg>`
