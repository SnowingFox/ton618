import * as React from "react"
import { cn } from "../lib/utils"

export type GalaxiaRect = readonly [x: number, y: number, w: number, h: number]

export interface GalaxiaMarkProps extends React.SVGProps<SVGSVGElement> {
  /** Pixel size shortcut (applies to width and height unless overridden by className). */
  size?: number | string
  /** Visual variant: monochrome UI mark (`"mark"`) or dark rounded-square badge (`"app-icon"`). */
  variant?: "mark" | "app-icon"
  /**
   * Level of detail. `"flat"` (the default, TON-161) is the single-colour vector mark used across
   * the UI: crisp at 16-20px, no halftone. `"small"` is the old 20x20 pixel sprite, `"detailed"`
   * the 160x160 halftone emblem (marketing/hero only), `"auto"` the old size switch between them.
   */
  detail?: "flat" | "auto" | "small" | "detailed"
}

/**
 * Flat single-colour Galaxia mark (TON-161): a solid disk with a tilted orbit ring (the back arc
 * behind the disk, the front arc in front with a clean gap) and one 4-point sparkle. Drawn on a
 * 24x24 grid for 16-20px UI sizes; everything is `currentColor`.
 */
export const GALAXIA_FLAT_VIEWBOX = 24
export const GALAXIA_FLAT_FRONT_ARC = "M1.2 13a10.8 3 0 0 0 21.6 0"
export const GALAXIA_FLAT_SPARKLE = "M19.8 1l.7 1.8l1.8.7l-1.8.7l-.7 1.8l-.7-1.8l-1.8-.7l1.8-.7Z"

/** The flat mark as a standalone SVG string (favicons, static assets); `color` fills it. */
export function galaxiaFlatMarkSvg(color = "currentColor", idSuffix = "s"): string {
  const mask = `t6-gap-${idSuffix}`
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">` +
    `<defs><mask id="${mask}" maskUnits="userSpaceOnUse" x="-6" y="-6" width="36" height="36">` +
    `<rect x="-6" y="-6" width="36" height="36" fill="#fff"/>` +
    `<path d="${GALAXIA_FLAT_FRONT_ARC}" stroke="#000" stroke-width="3.4"/></mask></defs>` +
    `<g transform="rotate(-20 12 13)">` +
    `<ellipse cx="12" cy="13" rx="10.8" ry="3" stroke="${color}" stroke-width="1.8"/>` +
    `<circle cx="12" cy="13" r="6.6" fill="${color}" mask="url(#${mask})"/>` +
    `<path d="${GALAXIA_FLAT_FRONT_ARC}" stroke="${color}" stroke-width="1.8"/></g>` +
    `<path fill="${color}" d="${GALAXIA_FLAT_SPARKLE}"/></svg>`
  )
}

function GalaxiaFlatMark({
  size,
  className,
  ...props
}: Omit<GalaxiaMarkProps, "variant" | "detail">): React.JSX.Element {
  const mask = `t6-gap-${React.useId().replace(/[^a-zA-Z0-9_-]/g, "")}`
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox={`0 0 ${GALAXIA_FLAT_VIEWBOX} ${GALAXIA_FLAT_VIEWBOX}`}
      width={size}
      height={size}
      fill="none"
      aria-hidden="true"
      data-detail="flat"
      className={cn("shrink-0", className)}
      {...props}
    >
      <defs>
        <mask id={mask} maskUnits="userSpaceOnUse" x="-6" y="-6" width="36" height="36">
          <rect x="-6" y="-6" width="36" height="36" fill="#fff" />
          <path d={GALAXIA_FLAT_FRONT_ARC} stroke="#000" strokeWidth="3.4" />
        </mask>
      </defs>
      <g transform="rotate(-20 12 13)">
        <ellipse cx="12" cy="13" rx="10.8" ry="3" stroke="currentColor" strokeWidth="1.8" />
        <circle cx="12" cy="13" r="6.6" fill="currentColor" mask={`url(#${mask})`} />
        <path d={GALAXIA_FLAT_FRONT_ARC} stroke="currentColor" strokeWidth="1.8" />
      </g>
      <path fill="currentColor" d={GALAXIA_FLAT_SPARKLE} />
    </svg>
  )
}

/**
 * Hand-cleaned 20x20 1-bit pixel black-hole sprite for small UI sizes (< 28px),
 * sidebar headers, browser favicons, and desktop tab strips:
 * solid round disk, tilted elliptical ring passing behind at top and in front at
 * bottom with a crisp 1px negative-space gap, and one 4-point sparkle star.
 */
export const GALAXIA_SMALL_VIEWBOX = 20
export const GALAXIA_SMALL_RECTS: ReadonlyArray<GalaxiaRect> = [
  [17,1,1,1], [16,2,3,1], [17,3,1,1], [7,5,6,1], [5,6,10,2], [4,8,12,1],
  [17,8,3,1], [4,9,10,1], [16,9,3,1], [4,10,8,1], [15,10,3,1], [1,11,2,1],
  [4,11,6,1], [13,11,4,1], [0,12,3,1], [11,12,6,1], [1,13,12,1], [14,14,2,1],
  [5,15,10,1], [7,16,6,1],
]

/**
 * Procedural 160x160 halftone black-hole emblem for hero sizes (28px+), the
 * marketing site, and the desktop app icon:
 * solid core surrounded by a 32x32 square-dot halftone glow, split by a clean
 * diagonal gap, encircled by a tilted pixel orbit ring with bold solid near-end
 * arcs, dotted orbital trails, and crisp 4-point pixel sparkles.
 */
export const GALAXIA_DETAILED_VIEWBOX = 160
export const GALAXIA_DETAILED_RECTS: ReadonlyArray<GalaxiaRect> = [
  [137,19,3,3], [125,20,1,8], [74,24,2,2], [61,27,2,2], [124,28,3,1], [116,29,19,1],
  [124,30,3,1], [125,31,1,8], [49,33,2,2], [39,40,2,2], [72,42,1,1], [77,42,1,1],
  [82,42,1,1], [87,42,1,1], [92,42,1,1], [66,46,2,2], [71,46,2,2], [76,46,3,3],
  [81,46,3,3], [86,46,3,3], [91,46,2,2], [96,46,2,2], [62,47,1,1], [102,47,1,1],
  [124,48,14,2], [30,49,2,2], [75,50,4,4], [80,50,4,4], [85,50,4,4], [114,50,30,2],
  [56,51,2,2], [61,51,3,3], [66,51,3,3], [71,51,3,3], [91,51,3,3], [96,51,3,3],
  [101,51,2,2], [106,51,2,2], [52,52,1,1], [110,52,38,2], [116,54,34,2], [65,55,4,4],
  [70,55,4,4], [90,55,4,4], [95,55,4,4], [51,56,2,2], [56,56,3,3], [61,56,3,3],
  [101,56,3,3], [106,56,3,3], [111,56,2,2], [134,56,16,2], [47,57,1,1], [117,57,1,1],
  [23,58,3,3], [75,58,13,1], [140,58,10,2], [72,59,19,1], [55,60,4,4], [60,60,4,4],
  [69,60,24,1], [100,60,4,4], [142,60,10,2], [46,61,2,2], [51,61,3,3], [68,61,27,1],
  [106,61,3,3], [111,61,2,2], [42,62,1,1], [66,62,30,1], [117,62,1,1], [144,62,6,4],
  [65,63,33,1], [64,64,35,1], [55,65,4,4], [63,65,37,1], [105,65,4,4], [46,66,2,2],
  [51,66,3,3], [62,66,38,1], [111,66,3,3], [116,66,2,2], [144,66,4,2], [42,67,1,1],
  [61,67,40,1], [60,68,42,1], [142,68,4,2], [59,69,43,1], [19,70,2,2], [50,70,4,4],
  [59,70,44,1], [105,70,4,4], [41,71,2,2], [46,71,3,3], [58,71,45,2], [139,72,3,3],
  [57,73,47,2], [40,75,2,1], [50,75,4,4], [56,75,48,1], [20,76,2,2], [40,76,3,1],
  [46,76,3,3], [56,76,46,1], [134,76,3,3], [37,77,1,1], [41,77,2,1], [56,77,44,1],
  [141,77,2,2], [56,78,41,1], [32,79,2,2], [56,79,38,1], [50,80,4,4], [56,80,35,1],
  [129,80,2,2], [17,81,2,2], [41,81,2,2], [46,81,3,3], [56,81,32,1], [116,81,2,2],
  [37,82,1,1], [56,82,29,1], [111,82,3,2], [122,82,1,1], [56,83,26,1], [24,84,3,3],
  [56,84,23,1], [50,85,4,4], [56,85,20,1], [105,85,4,4], [122,85,2,2], [41,86,2,2],
  [46,86,3,3], [56,86,16,1], [100,86,3,1], [111,86,3,3], [116,86,2,2], [138,86,2,2],
  [37,87,1,1], [57,87,12,1], [97,87,5,1], [19,88,3,3], [57,88,9,1], [94,88,8,1],
  [139,88,2,2], [57,89,6,1], [91,89,10,1], [114,89,2,2], [58,90,1,1], [88,90,16,1],
  [41,91,2,2], [46,91,3,3], [85,91,19,1], [106,91,3,2], [111,91,2,2], [16,92,2,2],
  [82,92,17,1], [100,92,4,2], [117,92,1,1], [79,93,19,1], [105,93,4,1], [14,94,4,2],
  [76,94,21,1], [105,94,2,1], [72,95,27,1], [100,95,4,4], [12,96,6,2], [69,96,30,1],
  [106,96,3,3], [111,96,2,2], [66,97,28,1], [95,97,4,2], [117,97,1,1], [10,98,6,2],
  [65,98,27,1], [67,99,24,1], [134,99,3,3], [10,100,8,2], [60,100,4,4], [65,100,24,1],
  [90,100,4,4], [52,101,2,1], [56,101,3,3], [65,101,4,3], [72,101,17,1], [96,101,3,3],
  [101,101,3,3], [106,101,2,2], [10,102,10,2], [51,102,3,2], [85,102,4,2], [112,102,1,1],
  [77,103,2,2], [10,104,14,2], [66,105,3,4], [70,105,4,4], [75,105,4,4], [80,105,4,4],
  [12,106,22,2], [51,106,2,2], [56,106,2,1], [61,106,3,3], [86,106,3,3], [91,106,3,3],
  [96,106,3,3], [101,106,2,2], [47,107,1,1], [56,107,4,1], [107,107,1,1], [12,108,40,2],
  [57,108,3,2], [128,109,2,2], [14,110,36,2], [61,111,2,2], [66,111,2,2], [71,111,3,3],
  [76,111,3,3], [81,111,3,3], [86,111,2,2], [91,111,2,2], [20,112,22,2], [57,112,1,1],
  [97,112,1,1], [67,117,1,1], [72,117,1,1], [77,117,1,1], [82,117,1,1], [87,117,1,1],
  [119,118,2,2], [36,123,1,6], [109,125,2,2], [35,129,3,1], [29,130,15,1], [35,131,3,1],
  [97,131,2,2], [36,132,1,6], [84,134,2,2], [25,139,2,2],
]

/** Backwards-compatible alias pointing to the small 20x20 sprite geometry. */
export const GALAXIA_MARK_RECTS = GALAXIA_SMALL_RECTS

/** Threshold (in CSS px) at which `GalaxiaMark` switches to the detailed halftone mark. */
export const GALAXIA_DETAILED_MIN_SIZE = 28

function parseSizePx(size: number | string | undefined): number {
  if (typeof size === "number") return Number.isFinite(size) ? size : 16
  if (typeof size === "string") {
    const trimmed = size.trim().toLowerCase()
    const num = Number.parseFloat(trimmed)
    if (!Number.isFinite(num)) return 16
    if (trimmed.endsWith("rem") || trimmed.endsWith("em")) return num * 16
    return num
  }
  return 16
}

export interface GalaxiaAppIconProps extends React.SVGProps<SVGSVGElement> {
  /** Pixel size shortcut (applies to width and height unless overridden by className). */
  size?: number | string
}

/**
 * Dark rounded-square app-icon variant of the Galaxia halftone black-hole mark.
 */
export function GalaxiaAppIcon({
  size = 32,
  className,
  ...props
}: GalaxiaAppIconProps): React.JSX.Element {
  const uid = React.useId().replace(/[^a-zA-Z0-9_-]/g, "")
  const bgId = `galaxia-bg-${uid}`
  const rimId = `galaxia-rim-${uid}`
  const useSmall = parseSizePx(size) < 24
  const rects = useSmall ? GALAXIA_SMALL_RECTS : GALAXIA_DETAILED_RECTS
  const innerTransform = useSmall ? "translate(20 20) scale(8)" : "translate(20 20)"

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 200 200"
      width={size}
      height={size}
      aria-hidden="true"
      className={cn("shrink-0", className)}
      {...props}
    >
      <defs>
        <linearGradient id={bgId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#1b1b1e" />
          <stop offset="100%" stopColor="#09090b" />
        </linearGradient>
        <linearGradient id={rimId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#ffffff" stopOpacity="0.2" />
          <stop offset="45%" stopColor="#ffffff" stopOpacity="0.06" />
          <stop offset="100%" stopColor="#ffffff" stopOpacity="0.02" />
        </linearGradient>
      </defs>
      <rect width="200" height="200" rx="44" fill={`url(#${bgId})`} />
      <rect
        x="1.5"
        y="1.5"
        width="197"
        height="197"
        rx="42.5"
        fill="none"
        stroke={`url(#${rimId})`}
        strokeWidth="3"
      />
      <g transform={innerTransform} fill="#f4f4f2" shapeRendering="crispEdges">
        {rects.map(([x, y, w, h]) => (
          <rect key={`${x}-${y}`} x={x} y={y} width={w} height={h} />
        ))}
      </g>
    </svg>
  )
}

export function GalaxiaMark({
  size = 16,
  variant = "mark",
  detail = "flat",
  className,
  ...props
}: GalaxiaMarkProps): React.JSX.Element {
  if (variant === "app-icon") {
    return <GalaxiaAppIcon size={size} className={className} {...props} />
  }
  if (detail === "flat") {
    return <GalaxiaFlatMark size={size} className={className} {...props} />
  }

  const useDetailed =
    detail === "detailed" ||
    (detail === "auto" && parseSizePx(size) >= GALAXIA_DETAILED_MIN_SIZE)
  const vb = useDetailed ? GALAXIA_DETAILED_VIEWBOX : GALAXIA_SMALL_VIEWBOX
  const rects = useDetailed ? GALAXIA_DETAILED_RECTS : GALAXIA_SMALL_RECTS

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox={`0 0 ${vb} ${vb}`}
      width={size}
      height={size}
      fill="currentColor"
      shapeRendering="crispEdges"
      aria-hidden="true"
      className={cn("shrink-0", className)}
      {...props}
    >
      {rects.map(([x, y, w, h]) => (
        <rect key={`${x}-${y}`} x={x} y={y} width={w} height={h} />
      ))}
    </svg>
  )
}

export interface GalaxiaWordmarkProps extends React.HTMLAttributes<HTMLSpanElement> {
  markSize?: number
  showMark?: boolean
}

export function GalaxiaWordmark({
  markSize = 18,
  showMark = true,
  className,
  ...props
}: GalaxiaWordmarkProps): React.JSX.Element {
  return (
    <span
      data-slot="galaxia-wordmark"
      className={cn(
        "inline-flex items-center gap-2 font-sans text-sm font-semibold tracking-tight text-foreground select-none",
        className
      )}
      {...props}
    >
      {showMark && <GalaxiaMark size={markSize} />}
      <span className="tracking-[-0.03em]">Galaxia</span>
    </span>
  )
}

/**
 * Self-contained favicon (TON-161): the flat mark in light ink on a flat dark rounded square
 * (no rim, no gradient), matching `apps/web/public/favicon.svg` and `apps/site/app/icon.svg`.
 */
export const GALAXIA_FAVICON_SVG =
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` +
  `<rect width="24" height="24" rx="5.5" fill="#121214"/>` +
  galaxiaFlatMarkSvg("#f4f4f2", "fav")
    .replace(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">`, `<g transform="translate(3 3) scale(0.75)" fill="none">`)
    .replace(/<\/svg>$/, "</g>") +
  `</svg>`
