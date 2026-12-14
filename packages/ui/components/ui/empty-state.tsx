import * as React from "react"

import { cn } from "../../lib/utils"

/**
 * Small original pixel illustrations for empty / error states, drawn on a 22×14 grid in the
 * same cell-art language as the DotGridLoader and the captain pixel faces. Cells:
 *   `.` empty
 *   `#` ink (foreground at low opacity)
 *   `o` accent (half the ink opacity)
 *   `z` / `Z` sleep glyphs (ink, gently pulsing, staggered; static under reduced motion)
 * Everything renders in `currentColor`, so the art is monochrome in both themes.
 */
const PIXEL_ILLUSTRATIONS = {
  // A small monitor dozing: closed eyes, an open mouth, a small and a big Z drifting up.
  "machine-asleep": [
    ".................ZZZZZ",
    "....................Z.",
    "............zzzz...Z..",
    "..............z...Z...",
    ".............z...ZZZZZ",
    "............zzzz......",
    ".############.........",
    ".#..........#.........",
    ".#..##..##..#.........",
    ".#..........#.........",
    ".#....oo....#.........",
    ".############.........",
    "......##..............",
    "...########...........",
  ],
  // Same monitor, eyes open, a few sparks where the Zs were.
  "machine-waking": [
    "......................",
    "..................o...",
    "..............o.......",
    "..................#...",
    ".................###..",
    "..................#...",
    ".############.........",
    ".#..........#.........",
    ".#..##..##..#.........",
    ".#..##..##..#.........",
    ".#..........#.........",
    ".############.........",
    "......##..............",
    "...########...........",
  ],
  // Monitor with crossed-out eyes: a host that is unreachable and cannot be woken from here.
  "machine-offline": [
    "......................",
    "......................",
    "......................",
    "......................",
    "......................",
    "......................",
    ".############.........",
    ".#..........#.........",
    ".#.#.#..#.#.#.........",
    ".#..#....#..#.........",
    ".#.#.#..#.#.#.........",
    ".############.........",
    "......##..............",
    "...########...........",
  ],
  // A folder drawn in dotted outline with a small plus: it will exist, it does not yet.
  "folder-pending": [
    "......................",
    "..#.#.#.#.............",
    "..........#...........",
    "..#.#.#.#.#.#.#.#.#.#.",
    "......................",
    "..#.................#.",
    "...........o..........",
    "..#.......ooo.......#.",
    "...........o..........",
    "..#.................#.",
    "......................",
    "..#.................#.",
    "......................",
    "..#.#.#.#.#.#.#.#.#.#.",
  ],
  // A solid, empty folder.
  "folder-empty": [
    "......................",
    "..#######.............",
    "..#.....##............",
    "..#......###########..",
    "..#................#..",
    "..##################..",
    "..#................#..",
    "..#................#..",
    "..#................#..",
    "..#................#..",
    "..#................#..",
    "..#................#..",
    "..##################..",
    "......................",
  ],
  // Two chat bubbles: a message waiting for an answer (no chat connected yet).
  chat: [
    "......................",
    "..############........",
    "..#..........#........",
    "..#..oo.oo.o.#........",
    "..#..........#........",
    "..####.#######........",
    ".....#.#..............",
    "......##...#########..",
    "...........#.......#..",
    "...........#.oo.oo.#..",
    "...........#.......#..",
    "...........######.##..",
    "................#.#...",
    "................##....",
  ],
  // A magnifier with nothing under it.
  magnifier: [
    "......####............",
    "....##....##..........",
    "...#........#.........",
    "..#..........#........",
    "..#..........#........",
    "..#..........#........",
    "..#..........#........",
    "...#........#.........",
    "....##....##..........",
    "......####.##.........",
    "............###.......",
    ".............###......",
    "..............###.....",
    "...............##.....",
  ],
  // The magnifier with an exclamation mark: something went wrong while looking.
  error: [
    "......####............",
    "....##....##..........",
    "...#........#.........",
    "..#....oo....#........",
    "..#....oo....#........",
    "..#....oo....#........",
    "..#..........#........",
    "...#...oo...#.........",
    "....##....##..........",
    "......####.##.........",
    "............###.......",
    ".............###......",
    "..............###.....",
    "...............##.....",
  ],
} as const satisfies Record<string, readonly string[]>

export type EmptyStateIllustration = keyof typeof PIXEL_ILLUSTRATIONS

/** Raw rows of a built-in illustration (for tests and custom renderers). */
export function pixelIllustrationRows(name: EmptyStateIllustration): readonly string[] {
  return PIXEL_ILLUSTRATIONS[name]
}

export const EMPTY_STATE_ILLUSTRATIONS = Object.keys(
  PIXEL_ILLUSTRATIONS
) as EmptyStateIllustration[]

const PIXEL_COLS = 22
const PIXEL_ROWS = 14

type PixelTone = "ink" | "accent" | "z1" | "z2"

interface PixelRun {
  x: number
  y: number
  width: number
  tone: PixelTone
}

const TONE_BY_CHAR: Record<string, PixelTone | undefined> = {
  "#": "ink",
  o: "accent",
  z: "z1",
  Z: "z2",
}

/** Merge horizontal runs of same-tone cells into single rects (fewer DOM nodes). */
export function pixelIllustrationRuns(rows: readonly string[]): PixelRun[] {
  const runs: PixelRun[] = []
  rows.forEach((row, y) => {
    let x = 0
    while (x < row.length) {
      const tone = TONE_BY_CHAR[row[x]!]
      if (!tone) {
        x += 1
        continue
      }
      let end = x + 1
      while (end < row.length && TONE_BY_CHAR[row[end]!] === tone) end += 1
      runs.push({ x, y, width: end - x, tone })
      x = end
    }
  })
  return runs
}

const TONE_OPACITY: Record<PixelTone, number> = {
  ink: 0.34,
  accent: 0.18,
  z1: 0.34,
  z2: 0.34,
}

export interface PixelIllustrationProps
  extends Omit<React.SVGProps<SVGSVGElement>, "ref" | "name"> {
  name: EmptyStateIllustration
  /** Pixel size of one grid cell. Default 4 (88×56). */
  cell?: number
}

/** Monochrome pixel art used by `EmptyState`; exported for other empty screens. */
export function PixelIllustration({
  name,
  cell = 4,
  className,
  ...props
}: PixelIllustrationProps): React.JSX.Element {
  const runs = React.useMemo(() => pixelIllustrationRuns(PIXEL_ILLUSTRATIONS[name]), [name])
  const width = PIXEL_COLS * cell
  const height = PIXEL_ROWS * cell
  const rect = (r: PixelRun) => (
    <rect
      key={`${r.x}-${r.y}`}
      x={r.x * cell}
      y={r.y * cell}
      width={r.width * cell}
      height={cell}
      fill="currentColor"
      fillOpacity={TONE_OPACITY[r.tone]}
    />
  )
  return (
    <svg
      aria-hidden="true"
      data-slot="pixel-illustration"
      data-name={name}
      width={width}
      height={height}
      viewBox={`0 0 ${width} ${height}`}
      shapeRendering="crispEdges"
      className={cn("shrink-0 text-foreground", className)}
      {...props}
    >
      {runs.filter((r) => r.tone === "ink" || r.tone === "accent").map(rect)}
      <g className="animate-pulse motion-reduce:animate-none">
        {runs.filter((r) => r.tone === "z1").map(rect)}
      </g>
      <g
        className="animate-pulse motion-reduce:animate-none"
        style={{ animationDelay: "700ms" }}
      >
        {runs.filter((r) => r.tone === "z2").map(rect)}
      </g>
    </svg>
  )
}

export interface EmptyStateProps extends Omit<React.ComponentProps<"div">, "title"> {
  /** A built-in pixel illustration, or any custom node. */
  illustration?: EmptyStateIllustration | React.ReactNode
  title: React.ReactNode
  /** One line under the title. */
  description?: React.ReactNode
  /** Muted mono line for raw detail (error message, path). Clamped to three lines. */
  detail?: React.ReactNode
  /** Optional action, usually one `Button variant="outline" size="xs"`. */
  action?: React.ReactNode
  /** `sm` for rails and narrow panes. */
  size?: "default" | "sm"
}

function isBuiltInIllustration(value: unknown): value is EmptyStateIllustration {
  return typeof value === "string" && value in PIXEL_ILLUSTRATIONS
}

/**
 * Centered empty / error state: pixel illustration, title, one-line description, optional
 * mono detail and an optional action. It grows to fill its flex parent so it occupies the
 * same area as the content it stands in for.
 */
export function EmptyState({
  illustration,
  title,
  description,
  detail,
  action,
  size = "default",
  className,
  ...props
}: EmptyStateProps): React.JSX.Element {
  const sm = size === "sm"
  return (
    <div
      data-slot="empty-state"
      data-size={size}
      className={cn(
        "flex min-h-0 flex-1 flex-col items-center justify-center text-center",
        sm ? "gap-2.5 px-4 py-6" : "gap-3.5 px-6 py-10",
        className
      )}
      {...props}
    >
      {illustration !== undefined && illustration !== null && (
        isBuiltInIllustration(illustration) ? (
          <PixelIllustration name={illustration} cell={sm ? 3 : 4} />
        ) : (
          illustration
        )
      )}
      <div className={cn("flex flex-col items-center gap-1", sm ? "max-w-[260px]" : "max-w-[380px]")}>
        <p
          className={cn(
            "font-semibold tracking-[-0.01em] text-foreground",
            sm ? "text-caption" : "text-label"
          )}
        >
          {title}
        </p>
        {description && (
          <p
            className={cn(
              "text-muted-foreground-2",
              sm ? "text-micro leading-relaxed" : "text-caption"
            )}
          >
            {description}
          </p>
        )}
        {detail && (
          <p
            className={cn(
              "mt-1 line-clamp-3 font-mono break-all text-muted-foreground-3",
              sm ? "text-[10.5px]" : "text-micro"
            )}
          >
            {detail}
          </p>
        )}
      </div>
      {action && <div className="flex items-center justify-center gap-2">{action}</div>}
    </div>
  )
}
