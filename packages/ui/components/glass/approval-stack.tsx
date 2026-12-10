"use client"

import * as React from "react"
import { cn } from "../../lib/utils"

export interface ApprovalStackItem {
  id: string
}

export interface ApprovalStackProps<T extends ApprovalStackItem> {
  /** Queue of pending approval requests; index 0 is shown in front. */
  items: readonly T[]
  /** Render the active front approval card. */
  renderCard: (item: T, index: number, total: number) => React.ReactNode
  className?: string
}

const EXIT_MS = 180

/**
 * Stacked approval card presenter:
 * - Animates incoming front cards and outgoing resolved cards.
 * - Renders a subtle stacked background silhouette + queued counter pill whenever
 *   multiple approval requests are waiting.
 */
export function ApprovalStack<T extends ApprovalStackItem>({
  items,
  renderCard,
  className,
}: ApprovalStackProps<T>): React.JSX.Element | null {
  const active = items[0] ?? null
  const [exiting, setExiting] = React.useState<T | null>(null)
  const prevActiveRef = React.useRef<T | null>(active)

  React.useEffect(() => {
    const prev = prevActiveRef.current
    prevActiveRef.current = active

    if (prev && (!active || prev.id !== active.id)) {
      setExiting(prev)
      const timer = window.setTimeout(() => {
        setExiting((current) => (current?.id === prev.id ? null : current))
      }, EXIT_MS)
      return () => window.clearTimeout(timer)
    }
    return undefined
  }, [active])

  if (!active && !exiting) return null

  const queuedCount = Math.max(0, items.length - 1)

  return (
    <div
      data-slot="approval-stack"
      className={cn("relative flex flex-col", queuedCount > 0 && "pt-2.5", className)}
    >
      {/* Background stacked silhouette when multiple approvals are queued */}
      {queuedCount > 0 && (
        <div
          aria-hidden="true"
          data-slot="approval-stack-silhouette"
          className="glass-approval-silhouette pointer-events-none absolute inset-x-3 top-0 flex h-6 items-start justify-end rounded-t-xl border border-b-0 border-border-2 bg-card/85 px-2.5 pt-0.5 shadow-card"
        >
          <span className="rounded-full bg-secondary px-1.5 py-px text-[10px] font-medium text-muted-foreground-1 tabular-nums">
            +{queuedCount} queued
          </span>
        </div>
      )}

      <div className="relative">
        {exiting && (!active || exiting.id !== active.id) && (
          <div
            key={`exit-${exiting.id}`}
            aria-hidden="true"
            className="glass-approval-exit pointer-events-none absolute inset-x-0 top-0 z-0"
          >
            {renderCard(exiting, 0, Math.max(1, items.length))}
          </div>
        )}

        {active && (
          <div key={active.id} className="glass-approval-enter relative z-10">
            {renderCard(active, 0, items.length)}
          </div>
        )}
      </div>
    </div>
  )
}
