import { cn } from "cn"

export type IssueState = "todo" | "in_progress" | "in_review" | "done" | "needs_you"

const RING_COLOR: Record<IssueState, string> = {
  todo: "text-[var(--muted-foreground)]",
  in_progress: "text-[var(--ring-progress)]",
  in_review: "text-[var(--success)]",
  done: "text-[var(--ring-done)]",
  needs_you: "text-[var(--destructive)]",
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
