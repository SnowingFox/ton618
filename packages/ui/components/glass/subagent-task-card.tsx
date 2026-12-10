"use client"

import * as React from "react"
import { Check, ChevronRight, Square, X } from "lucide-react"
import { cn } from "../../lib/utils"
import { DotGridLoader } from "./dot-grid-loader"
import { TextRoll } from "./text-roll"
import { DurationRoll } from "./work-group"

export type SubagentTaskStatus =
  | "running"
  | "waiting"
  | "completed"
  | "error"
  | "stopped"

export interface SubagentTaskCardProps {
  /** Concise task heading (e.g. "Inspect auth middleware"). */
  title: string
  /** Optional subagent role (e.g. "Explore", "general-purpose"). */
  role?: string
  /** Optional model label shown after the role. */
  model?: string
  status: SubagentTaskStatus
  /** Live rolling activity line while running, or concise final summary when done. */
  liveActivity?: string
  /** Epoch ms the task started; drives the live duration while running. */
  startedAtMs?: number
  /** Final duration once settled (falls back to completedAt - startedAt). */
  durationMs?: number
  /** Highlight the row (e.g. its side view is open). */
  selected?: boolean
  onClick?: () => void
  className?: string
}

export function getSubagentStatusText(status: SubagentTaskStatus): string {
  switch (status) {
    case "running":
      return "Planning next moves"
    case "waiting":
      return "Waiting"
    case "completed":
      return "Completed"
    case "error":
      return "Stopped with error"
    case "stopped":
      return "Stopped"
  }
}

/** Compact subagent status indicator: dot-grid while running, quiet glyph when settled. */
export function SubagentStatusIndicator({
  status,
  size = 12,
  className,
}: {
  status: SubagentTaskStatus
  size?: number
  className?: string
}): React.JSX.Element {
  if (status === "running" || status === "waiting") {
    return (
      <DotGridLoader
        shape="sine_3x3"
        size={size}
        label={status === "running" ? "Running" : "Waiting"}
        className={cn(
          "text-muted-foreground-1",
          status === "waiting" && "opacity-50",
          className
        )}
      />
    )
  }
  if (status === "error") {
    return (
      <X
        aria-label="Failed"
        className={cn("size-3 shrink-0 text-destructive", className)}
      />
    )
  }
  if (status === "stopped") {
    return (
      <Square
        aria-label="Stopped"
        className={cn("size-2.5 shrink-0 text-muted-foreground-3", className)}
      />
    )
  }
  return (
    <Check
      aria-label="Completed"
      className={cn("size-3 shrink-0 text-muted-foreground-2", className)}
    />
  )
}

/** Live-ticking elapsed duration for a running task (1s cadence), static once settled. */
export function useTaskElapsed(
  running: boolean,
  startedAtMs: number | undefined,
  durationMs: number | undefined
): number | undefined {
  const [nowMs, setNowMs] = React.useState(() => Date.now())
  React.useEffect(() => {
    if (!running) return
    setNowMs(Date.now())
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [running])
  if (!running) return durationMs
  if (startedAtMs === undefined || !Number.isFinite(startedAtMs)) return undefined
  return Math.max(0, nowMs - startedAtMs)
}

/**
 * Compact `SubagentTaskCard` row:
 * - Left indicator: 3x3 `DotGridLoader` while running, check / x / square when settled.
 * - Title + muted role/model on the first line, shimmering rolling activity on the second.
 * - Muted tabular duration on the right; hover reveals an "open" chevron.
 */
export function SubagentTaskCard({
  title,
  role,
  model,
  status,
  liveActivity,
  startedAtMs,
  durationMs,
  selected = false,
  onClick,
  className,
}: SubagentTaskCardProps): React.JSX.Element {
  const isRunning = status === "running" || status === "waiting"
  const activityText = liveActivity?.trim() || getSubagentStatusText(status)
  const meta = [role, model].filter(
    (part): part is string => typeof part === "string" && part.trim().length > 0
  )
  const elapsedMs = useTaskElapsed(isRunning, startedAtMs, durationMs)

  const content = (
    <>
      <span className="flex h-[18px] w-3.5 shrink-0 items-center justify-center">
        <SubagentStatusIndicator status={status} />
      </span>

      <span className="flex min-w-0 flex-1 flex-col">
        <span className="flex min-w-0 items-baseline gap-1.5">
          <span className="truncate text-[13px] leading-[18px] font-medium text-foreground">
            {title}
          </span>
          {meta.length > 0 && (
            <span className="min-w-0 shrink truncate text-[12.5px] leading-[18px] text-muted-foreground-3">
              {meta.join(" · ")}
            </span>
          )}
        </span>

        <span className="flex h-[18px] min-w-0 items-center">
          {isRunning ? (
            <TextRoll
              text={activityText}
              shimmer
              shimmerTone="tertiary"
              minHoldMs={1200}
              className="h-[18px] min-w-0 text-[12.5px] leading-[18px]"
            />
          ) : (
            <span
              className={cn(
                "truncate text-[12.5px] leading-[18px]",
                status === "error" ? "text-destructive" : "text-muted-foreground-2"
              )}
            >
              {activityText}
            </span>
          )}
        </span>
      </span>

      <span className="flex h-[18px] shrink-0 items-center gap-1 text-[12px] text-muted-foreground-3 tabular-nums">
        {elapsedMs !== undefined && <DurationRoll ms={elapsedMs} />}
        {onClick && (
          <ChevronRight
            aria-hidden="true"
            className="size-3.5 opacity-0 transition-opacity group-hover/subagent:opacity-100 group-focus-visible/subagent:opacity-100"
          />
        )}
      </span>
    </>
  )

  // Rounded card on a subtle surface. No negative outdent: the collapsible
  // wrapper is overflow-hidden and would clip the left edge + radius.
  const sharedClassName = cn(
    "group/subagent flex w-full items-start gap-2.5 rounded-[10px] border-[0.5px] border-border-1 bg-secondary/40 px-3.5 py-2.5 text-left outline-none transition-[background-color,border-color] duration-150",
    onClick &&
      "cursor-pointer hover:border-border-2 hover:bg-secondary/70 focus-visible:border-border-2 focus-visible:bg-secondary/70",
    selected && "border-border-2 bg-secondary/80",
    className
  )

  if (onClick) {
    return (
      <button
        type="button"
        data-slot="subagent-task-card"
        data-status={status}
        data-selected={selected || undefined}
        onClick={onClick}
        className={sharedClassName}
      >
        {content}
      </button>
    )
  }

  return (
    <div
      data-slot="subagent-task-card"
      data-status={status}
      className={sharedClassName}
    >
      {content}
    </div>
  )
}
