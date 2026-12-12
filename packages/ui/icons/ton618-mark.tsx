import * as React from "react"
import { cn } from "../lib/utils"

export interface Ton618MarkProps extends React.SVGProps<SVGSVGElement> {
  /** Pixel size shortcut (applies to width and height unless overridden by className). */
  size?: number | string
  /** Visual variant: monochrome UI mark (`"mark"`) or dark rounded-square badge (`"app-icon"`). */
  variant?: "mark" | "app-icon"
}

/**
 * 16x16 "Einstein Horizon" pixel black-hole mark:
 * two symmetrical gravitationally lensed photon arcs framing a dark event-horizon
 * void and a full-width equatorial accretion disk.
 *
 * Pure 2px module geometry on an integer 16x16 grid (7 rects, 4-way mirror symmetric)
 * so every stroke stays crisp from 11px tab icons up to 1024px desktop artwork.
 */
export const TON618_MARK_RECTS: ReadonlyArray<
  readonly [x: number, y: number, w: number, h: number]
> = [
  // Top gravitational-lensed photon arc
  [4, 1, 8, 2],
  [2, 3, 2, 2],
  [12, 3, 2, 2],

  // Full-width equatorial accretion disk
  [0, 7, 16, 2],

  // Bottom gravitational-lensed photon arc
  [2, 11, 2, 2],
  [12, 11, 2, 2],
  [4, 13, 8, 2],
]

export interface Ton618AppIconProps extends React.SVGProps<SVGSVGElement> {
  /** Pixel size shortcut (applies to width and height unless overridden by className). */
  size?: number | string
}

/**
 * Dark rounded-square app-icon variant of the TON 618 mark.
 */
export function Ton618AppIcon({
  size = 32,
  className,
  ...props
}: Ton618AppIconProps): React.JSX.Element {
  const uid = React.useId().replace(/[^a-zA-Z0-9_-]/g, "")
  const bgId = `ton618-bg-${uid}`
  const sheenId = `ton618-sheen-${uid}`
  const rimId = `ton618-rim-${uid}`

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 24 24"
      width={size}
      height={size}
      aria-hidden="true"
      className={cn("shrink-0", className)}
      {...props}
    >
      <defs>
        <linearGradient id={bgId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#222120" />
          <stop offset="100%" stopColor="#0b0b0c" />
        </linearGradient>
        <radialGradient id={sheenId} cx="50%" cy="44%" r="54%">
          <stop offset="0%" stopColor="#ffffff" stopOpacity="0.08" />
          <stop offset="60%" stopColor="#ffffff" stopOpacity="0.015" />
          <stop offset="100%" stopColor="#000000" stopOpacity="0" />
        </radialGradient>
        <linearGradient id={rimId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#ffffff" stopOpacity="0.2" />
          <stop offset="45%" stopColor="#ffffff" stopOpacity="0.06" />
          <stop offset="100%" stopColor="#ffffff" stopOpacity="0.02" />
        </linearGradient>
      </defs>
      <rect width="24" height="24" rx="5.5" fill={`url(#${bgId})`} />
      <rect width="24" height="24" rx="5.5" fill={`url(#${sheenId})`} />
      <rect
        x="0.375"
        y="0.375"
        width="23.25"
        height="23.25"
        rx="5.125"
        fill="none"
        stroke={`url(#${rimId})`}
        strokeWidth="0.75"
      />
      <g transform="translate(4 4)" fill="#f4f4f2" shapeRendering="crispEdges">
        {TON618_MARK_RECTS.map(([x, y, w, h]) => (
          <rect key={`${x}-${y}`} x={x} y={y} width={w} height={h} />
        ))}
      </g>
    </svg>
  )
}

export function Ton618Mark({
  size = 16,
  variant = "mark",
  className,
  ...props
}: Ton618MarkProps): React.JSX.Element {
  if (variant === "app-icon") {
    return <Ton618AppIcon size={size} className={className} {...props} />
  }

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
      {TON618_MARK_RECTS.map(([x, y, w, h]) => (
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
 * Self-contained dark rounded-square SVG favicon matching `apps/web/public/favicon.svg`
 * and `apps/site/app/icon.svg`.
 */
export const TON618_FAVICON_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 22 22"><rect width="22" height="22" rx="5" fill="#141413"/><rect x="0.5" y="0.5" width="21" height="21" rx="4.5" fill="none" stroke="#fff" stroke-opacity="0.14" stroke-width="1"/><g transform="translate(3 3)" fill="#f4f4f2" shape-rendering="crispEdges">${TON618_MARK_RECTS.map(([x, y, w, h]) => `<rect x="${x}" y="${y}" width="${w}" height="${h}"/>`).join("")}</g></svg>`
