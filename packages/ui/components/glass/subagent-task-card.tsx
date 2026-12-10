"use client"

import * as React from "react"
import { Check, ChevronRight, Square, X } from "lucide-react"
import { cn } from "../../lib/utils"
import { ActivitySpinner } from "./activity-spinner"
import { TextShimmer } from "./text-shimmer"
import { DurationRoll, formatCompactTokens } from "./work-group"

export type SubagentTaskStatus =
  | "running"
  | "waiting"
  | "completed"
  | "error"
  | "stopped"

export interface SubagentTaskStats {
  files?: number
  additions?: number
  deletions?: number
  tokens?: number
  /** Subagents this one launched. */
  children?: number
}

export interface SubagentTaskCardProps {
  /** Concise task heading (e.g. "Inspect auth middleware"). */
  title: string
  /** Optional subagent role (e.g. "Explore", "general-purpose"). */
  role?: string
  /** Optional model label shown after the role. */
  model?: string
  status: SubagentTaskStatus
  /** Live activity line while running, or concise final summary when done. */
  liveActivity?: string
  /** Shown after the live line when the subagent has been quiet for a while. */
  idleLabel?: string
  /** Epoch ms the task started; drives the live duration while running. */
  startedAtMs?: number
  /** Final duration once settled (falls back to completedAt - startedAt). */
  durationMs?: number
  /** Files changed / tokens / child subagents, shown before the duration. */
  stats?: SubagentTaskStats
  /** Stopped because the harness session ended (shows its own state line). */
  interrupted?: boolean
  /** Highlight the row (e.g. its side view is open). */
  selected?: boolean
  /** Nested child rows (subagents this one launched). */
  children?: React.ReactNode
  onClick?: () => void
  className?: string
}

export function getSubagentStatusText(status: SubagentTaskStatus): string {
  switch (status) {
    case "running":
      return "Working…"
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
      <ActivitySpinner
        size={size}
        paused={status === "waiting"}
        label={status === "running" ? "Running" : "Waiting"}
        className={cn("text-muted-foreground-1", className)}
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

/** Compact `3 files +120 −8 · 45.2k tok · +1 subagent` stats, monospace digits. */
export function SubagentStatsInline({
  stats,
  leadingSeparator = false,
  trailingSeparator = false,
  className,
}: {
  stats: SubagentTaskStats | undefined
  /** Prepend a "·" that is hidden together with the stats (so nothing dangles). */
  leadingSeparator?: boolean
  /** Append a "·" that is hidden together with the stats (so nothing dangles). */
  trailingSeparator?: boolean
  className?: string
}): React.JSX.Element | null {
  if (!stats || !hasAnyStat(stats)) return null
  const parts: React.ReactNode[] = []
  if (stats.files && stats.files > 0) {
    parts.push(
      <span key="files" className="inline-flex items-baseline gap-1">
        <span>
          {stats.files} {stats.files === 1 ? "file" : "files"}
        </span>
        {(stats.additions ?? 0) > 0 && (
          <span className="text-diff-add/80">+{stats.additions}</span>
        )}
        {(stats.deletions ?? 0) > 0 && (
          <span className="text-diff-del/80">−{stats.deletions}</span>
        )}
      </span>
    )
  }
  if (stats.tokens && stats.tokens > 0) {
    // Fixed-width number slot so live token updates never nudge the row
    parts.push(
      <span key="tokens" data-slot="subagent-stats-tokens" className="inline-flex items-baseline gap-1">
        <span className="inline-block min-w-[5ch] text-right">{formatCompactTokens(stats.tokens)}</span>
        <span>tok</span>
      </span>
    )
  }
  if (stats.children && stats.children > 0) {
    parts.push(
      <span key="children">
        +{stats.children} {stats.children === 1 ? "subagent" : "subagents"}
      </span>
    )
  }
  return (
    <span
      data-slot="subagent-stats"
      className={cn("inline-flex items-baseline gap-1.5 whitespace-nowrap tabular-nums", className)}
    >
      {leadingSeparator && <span aria-hidden="true">·</span>}
      {parts.map((part, index) => (
        <React.Fragment key={index}>
          {index > 0 && <span aria-hidden="true">·</span>}
          {part}
        </React.Fragment>
      ))}
      {trailingSeparator && <span aria-hidden="true">·</span>}
    </span>
  )
}

/**
 * Compact `SubagentTaskCard` row:
 * - Left indicator: ring spinner while running, check / x / square when settled.
 * - Title + muted role/model on the first line; the live activity (latest step)
 *   or final summary on the second, in a readable muted tone.
 * - Stats (files, tokens, children) and a fixed-width duration on the right.
 * - Optional nested child rows below (subagents this one launched).
 */
export function SubagentTaskCard({
  title,
  role,
  model,
  status,
  liveActivity,
  idleLabel,
  startedAtMs,
  durationMs,
  stats,
  interrupted = false,
  selected = false,
  children,
  onClick,
  className,
}: SubagentTaskCardProps): React.JSX.Element {
  const isRunning = status === "running" || status === "waiting"
  const activityText = interrupted
    ? "Interrupted — session restarted"
    : liveActivity?.trim() || getSubagentStatusText(status)
  const meta = [role, model].filter(
    (part): part is string => typeof part === "string" && part.trim().length > 0
  )
  const elapsedMs = useTaskElapsed(isRunning, startedAtMs, durationMs)

  const row = (
    <>
      <span className="flex h-[18px] w-3.5 shrink-0 items-center justify-center">
        <SubagentStatusIndicator status={status} />
      </span>

      <span className="flex min-w-0 flex-1 flex-col">
        {/* Title wins: meta parts that don't fit wrap onto a clipped second
            line (model drops first, then the subagent type), so the title only
            truncates once both are gone. */}
        <span
          data-slot="subagent-title-line"
          className="flex h-[18px] min-w-0 flex-wrap items-baseline gap-x-1.5 overflow-hidden"
        >
          <span className="max-w-full min-w-0 truncate text-[12.5px] leading-[18px] font-medium text-foreground">
            {title}
          </span>
          {meta.map((part, index) => (
            <span
              key={part}
              className="shrink-0 whitespace-nowrap text-[12px] leading-[18px] text-muted-foreground-3"
            >
              {index > 0 && <span aria-hidden="true">· </span>}
              {part}
            </span>
          ))}
        </span>

        <span className="flex h-[18px] min-w-0 items-center gap-1.5 text-[12px] leading-[18px]">
          {isRunning ? (
            <TextShimmer
              tone="primary"
              data-slot="subagent-live-line"
              className="min-w-0 truncate"
            >
              {activityText}
            </TextShimmer>
          ) : (
            <span
              className={cn(
                "min-w-0 truncate",
                status === "error"
                  ? "text-destructive"
                  : interrupted
                    ? "text-foreground/80"
                    : "text-muted-foreground-1"
              )}
            >
              {activityText}
            </span>
          )}
          {isRunning && idleLabel && (
            <span className="shrink-0 text-muted-foreground-3 tabular-nums">
              · {idleLabel}
            </span>
          )}
        </span>
      </span>

      <span className="flex h-[18px] shrink-0 items-center gap-1.5 text-[11.5px] text-muted-foreground-2 tabular-nums">
        <SubagentStatsInline
          stats={stats}
          trailingSeparator={elapsedMs !== undefined}
          className="hidden @[420px]/subagent-card:inline-flex"
        />
        {elapsedMs !== undefined && <DurationRoll ms={elapsedMs} align="end" />}
        {onClick && (
          <ChevronRight
            aria-hidden="true"
            className="size-3.5 opacity-0 transition-opacity group-hover/subagent:opacity-100 group-focus-visible/subagent:opacity-100"
          />
        )}
      </span>
    </>
  )

  const rowClassName = cn(
    "group/subagent flex w-full items-start gap-2 px-2.5 py-1.5 text-left outline-none transition-colors duration-150",
    onClick && "cursor-pointer hover:bg-secondary/55 focus-visible:bg-secondary/55",
    selected && "bg-secondary/70"
  )

  // Hairline card; no negative outdent (the collapsible wrapper is
  // overflow-hidden and would clip the left edge + radius).
  return (
    <div
      data-slot="subagent-task-card"
      data-status={status}
      data-selected={selected || undefined}
      className={cn(
        "@container/subagent-card flex w-full flex-col overflow-hidden rounded-lg border-[0.5px] border-[var(--card-hairline)] bg-card shadow-[var(--sh-card)]",
        selected && "border-border-2",
        className
      )}
    >
      {onClick ? (
        <button type="button" onClick={onClick} className={rowClassName}>
          {row}
        </button>
      ) : (
        <div className={rowClassName}>{row}</div>
      )}
      {children && (
        <div
          data-slot="subagent-children"
          className="flex flex-col border-t-[0.5px] border-border-1/70 py-0.5 pl-5"
        >
          {children}
        </div>
      )}
    </div>
  )
}

function hasAnyStat(stats: SubagentTaskStats): boolean {
  return Boolean(
    (stats.files && stats.files > 0) ||
      (stats.tokens && stats.tokens > 0) ||
      (stats.children && stats.children > 0)
  )
}
