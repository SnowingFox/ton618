import { Check, GitMerge, GitPullRequest, MessageSquare } from "lucide-react"
import { cn } from "cn"

/*
 * Small glyphs for the hero app mock, drawn fresh for the site so it does not
 * depend on the app's view layer: pixel bot faces, issue status rings, the
 * pixel loader, entity chips and priority bars. All decorative.
 */

/* ── Pixel bot faces ─────────────────────────────────────────────────────── */

const FACES = {
  visor: [".######.", "########", "#oooooo#", "#oooooo#", "########", "###..###", "########", ".######."],
  antenna: ["...oo...", "...##...", ".######.", "##.##.##", "########", "##....##", "########", ".######."],
  cyclops: [".######.", "##....##", "#..oo..#", "#..oo..#", "##....##", "########", "###..###", ".######."],
  grin: [".######.", "########", "##.##.##", "##.##.##", "########", "#o####o#", "##oooo##", ".######."],
  crt: ["########", "#oooooo#", "#o#oo#o#", "#oooooo#", "#oo##oo#", "#oooooo#", "########", ".#....#."],
  headset: ["..####..", ".#....#.", "o######o", "o#.##.#o", "o######o", "o##..##o", ".######.", "..####.."],
  bolt: ["..####..", ".#o##o#.", "########", "#..##..#", "########", "##oooo##", ".######.", "..####.."],
  boxy: ["########", "#......#", "#.o..o.#", "#.o..o.#", "#......#", "#.####.#", "#......#", "########"],
} as const

export type FaceId = keyof typeof FACES

/** Tile tones from the app's avatar palette: [tile, ink, accent]. */
const TONES = {
  ember: ["oklch(56% 0.15 38)", "oklch(96% 0.02 38)", "oklch(80% 0.13 38)"],
  graphite: ["oklch(30% 0.004 286)", "oklch(96% 0.001 286)", "oklch(72% 0.01 286)"],
  sage: ["oklch(84% 0.045 150)", "oklch(26% 0.02 150)", "oklch(50% 0.09 150)"],
  mustard: ["oklch(82% 0.12 92)", "oklch(26% 0.04 92)", "oklch(52% 0.16 92)"],
  lagoon: ["oklch(54% 0.08 200)", "oklch(96% 0.02 200)", "oklch(82% 0.09 200)"],
  plum: ["oklch(44% 0.1 340)", "oklch(96% 0.02 340)", "oklch(78% 0.11 340)"],
  clay: ["oklch(76% 0.07 45)", "oklch(26% 0.035 45)", "oklch(50% 0.13 45)"],
  lilac: ["oklch(84% 0.04 320)", "oklch(26% 0.02 320)", "oklch(50% 0.08 320)"],
} as const

export type ToneId = keyof typeof TONES

export function PixelFace({
  face,
  tone,
  size = 20,
  className,
}: {
  face: FaceId
  tone: ToneId
  size?: number
  className?: string
}) {
  const [tile, ink, accent] = TONES[tone]
  const cell = Math.max(1, Math.floor((size * 0.75) / 8))
  const off = Math.floor((size - cell * 8) / 2)
  const rects: React.ReactNode[] = []
  FACES[face].forEach((row, y) => {
    let x = 0
    while (x < 8) {
      const ch = row[x]
      if (ch === ".") {
        x++
        continue
      }
      let end = x + 1
      while (end < 8 && row[end] === ch) end++
      rects.push(
        <rect
          key={`${x}-${y}`}
          x={off + x * cell}
          y={off + y * cell}
          width={(end - x) * cell}
          height={cell}
          fill={ch === "#" ? ink : accent}
        />
      )
      x = end
    }
  })
  return (
    <svg
      width={size}
      height={size}
      viewBox={`0 0 ${size} ${size}`}
      shapeRendering="crispEdges"
      className={cn("shrink-0", className)}
      style={{ borderRadius: Math.max(4, Math.round(size * 0.24)) }}
    >
      <rect width={size} height={size} fill={tile} />
      {rects}
    </svg>
  )
}

/* ── Issue status ring ───────────────────────────────────────────────────── */

export type IssueState = "todo" | "in_progress" | "in_review" | "done" | "needs_you"

const RING_COLOR: Record<IssueState, string> = {
  todo: "text-[var(--ha-muted-2)]",
  in_progress: "text-[var(--ha-warning)]",
  in_review: "text-[var(--ha-success)]",
  done: "text-[var(--ha-complete)]",
  needs_you: "text-[var(--ha-danger)]",
}

function pie(progress: number) {
  const a = 2 * Math.PI * progress
  const x = 7 + 3.5 * Math.sin(a)
  const y = 7 - 3.5 * Math.cos(a)
  return `M7,7 L7,3.5 A3.5,3.5 0 ${progress > 0.5 ? 1 : 0},1 ${x},${y} Z`
}

export function IssueRing({ state, size = 14, className }: { state: IssueState; size?: number; className?: string }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 14 14"
      fill="none"
      className={cn("shrink-0 transition-colors duration-300", RING_COLOR[state], className)}
    >
      <circle cx="7" cy="7" r="6" stroke="currentColor" strokeWidth="1.5" />
      {state === "in_progress" ? <path d={pie(0.5)} fill="currentColor" /> : null}
      {state === "in_review" ? <path d={pie(0.75)} fill="currentColor" /> : null}
      {state === "done" ? (
        <>
          <circle cx="7" cy="7" r="6" fill="currentColor" />
          <path d="M4.2 7.2 6 9l3.8-3.9" stroke="white" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
        </>
      ) : null}
      {state === "needs_you" ? (
        <>
          <line x1="7" y1="3.8" x2="7" y2="7.5" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
          <circle cx="7" cy="9.9" r="0.9" fill="currentColor" />
        </>
      ) : null}
    </svg>
  )
}

/* ── Live state ──────────────────────────────────────────────────────────── */

/**
 * The app's pixel 3×3 sweep loader in CSS: the center stays lit while an arc
 * turns clockwise around the ring.
 */
export function PixelLoader({ className }: { className?: string }) {
  // Ring order, clockwise from top-left; grid order for rendering.
  const ring = [0, 1, 2, 5, 8, 7, 6, 3]
  return (
    <span className={cn("grid size-[11px] shrink-0 grid-cols-3 gap-[1px]", className)}>
      {Array.from({ length: 9 }, (_, i) => {
        const pos = ring.indexOf(i)
        return (
          <span
            key={i}
            className={cn("size-[3px] bg-current", pos >= 0 ? "ha-sweep" : "opacity-90")}
            style={pos >= 0 ? { animationDelay: `${pos * 110 - 880}ms` } : undefined}
          />
        )
      })}
    </span>
  )
}

export function DoneCheck({ className }: { className?: string }) {
  return (
    <span
      className={cn(
        "grid size-[13px] shrink-0 place-items-center rounded-full bg-[var(--ha-success)] text-white",
        className
      )}
    >
      <Check className="size-[9px]" strokeWidth={3.4} />
    </span>
  )
}

export function NeedsDot({ className }: { className?: string }) {
  return (
    <span className={cn("relative grid size-[13px] shrink-0 place-items-center", className)}>
      <span className="ha-ping absolute size-[7px] rounded-full bg-[var(--ha-attention)]" />
      <span className="size-[7px] rounded-full bg-[var(--ha-attention)]" />
    </span>
  )
}

/* ── Entity chips ────────────────────────────────────────────────────────── */

export function IssueChip({ code, state = "in_progress" }: { code: string; state?: IssueState }) {
  return (
    <span className="inline-flex items-baseline gap-1 align-baseline whitespace-nowrap">
      <IssueRing state={state} size={12} className="relative top-[1.5px] self-center" />
      <span className="font-mono text-[12.5px] tracking-[-0.01em] text-[var(--ha-link)]">{code}</span>
    </span>
  )
}

export function ThreadChip({ code }: { code: string }) {
  return (
    <span className="inline-flex items-baseline gap-1 align-baseline whitespace-nowrap">
      <MessageSquare className="relative top-[1.5px] size-[12px] self-center text-[var(--ha-muted-2)]" strokeWidth={2} />
      <span className="font-mono text-[12.5px] tracking-[-0.01em] text-[var(--ha-link)]">{code}</span>
    </span>
  )
}

export function PrChip({ n, merged = false }: { n: number; merged?: boolean }) {
  const Icon = merged ? GitMerge : GitPullRequest
  return (
    <span className="inline-flex items-baseline gap-1 align-baseline whitespace-nowrap">
      <Icon
        className={cn(
          "relative top-[1.5px] size-[12px] self-center",
          merged ? "text-[var(--ha-complete)]" : "text-[var(--ha-success)]"
        )}
        strokeWidth={2}
      />
      <span className="font-mono text-[12.5px] tracking-[-0.01em] text-[var(--ha-link)]">#{n}</span>
    </span>
  )
}

/** Four ascending bars; `filled` of them inked. */
export function PriorityBars({ filled = 3 }: { filled?: number }) {
  return (
    <span className="inline-flex h-[10px] w-[13px] shrink-0 items-end gap-[1.5px]">
      {[0, 1, 2, 3].map((i) => (
        <span
          key={i}
          className={cn("w-[2px] rounded-[0.5px]", i < filled ? "bg-[var(--ha-muted-1)]" : "bg-[var(--ha-muted-3)] opacity-50")}
          style={{ height: `${(i + 1) * 25}%` }}
        />
      ))}
    </span>
  )
}

/** The arrow pointer that clicks Approve. */
export function Pointer({ className, style }: { className?: string; style?: React.CSSProperties }) {
  return (
    <svg width="18" height="22" viewBox="0 0 18 22" className={className} style={style}>
      <path
        d="M2 1.5v16.2l4.2-3.9 2.7 6.2 2.9-1.3-2.7-6.1 5.8-.2z"
        fill="black"
        stroke="white"
        strokeWidth="1.4"
        strokeLinejoin="round"
      />
    </svg>
  )
}
