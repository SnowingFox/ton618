"use client"

import * as React from "react"
import { Check, ChevronRight, Cloud, Square, X } from "lucide-react"
import { cn } from "../../lib/utils"
import { DotGridLoader } from "./dot-grid-loader"
import { TextRoll } from "./text-roll"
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
  /** Optional harness display label (e.g. "Claude Code"). */
  harness?: string
  /** Optional launch prompt (shown compactly on settled cards). */
  prompt?: string
  status: SubagentTaskStatus
  /** Live rolling activity line while running, or concise final summary when done. */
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
  /** Small trailing control after the duration (e.g. Resume on a failed task). */
  action?: React.ReactNode
  /** Show a subtle cloud icon indicating this subagent runs on a cloud machine / remote sandbox. */
  cloud?: boolean
  /** Accessible label / tooltip for the cloud icon. */
  cloudLabel?: string
  /** Optional inline badge after the role/meta (e.g. clickable PR pill `galaxia#137`). */
  metaTrailing?: React.ReactNode
  /** Nested child rows (subagents this one launched). */
  children?: React.ReactNode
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
        shape="sweep_3x3"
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
        className={cn(
          "size-2.5 shrink-0 fill-destructive/20 text-destructive",
          className
        )}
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

/** Compact `45.2k tok · +1 subagent` stats, monospace digits. */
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
 * - Left indicator: 3x3 `DotGridLoader` while running, check / x / square when settled.
 * - Title + muted role/model on the first line, shimmering rolling activity on the second.
 * - Muted stats + tabular duration on the right; hover reveals an "open" chevron.
 * - Optional trailing action (e.g. Resume) and nested child rows below.
 */
export function SubagentTaskCard({
  title,
  role,
  model,
  harness,
  prompt,
  status,
  liveActivity,
  idleLabel,
  startedAtMs,
  durationMs,
  stats,
  interrupted = false,
  selected = false,
  action,
  cloud = false,
  cloudLabel = "Running on cloud",
  metaTrailing,
  children,
  onClick,
  className,
}: SubagentTaskCardProps): React.JSX.Element {
  const isRunning = status === "running" || status === "waiting"
  const activityText = interrupted
    ? "Interrupted — session restarted"
    : liveActivity?.trim() || getSubagentStatusText(status)
  // Omit the noisy default "general-purpose" role when harness/model are already shown so the model name fits cleanly
  const compactRole =
    role && role.toLowerCase() === "general-purpose" && (harness || model)
      ? undefined
      : role
  const meta = [compactRole, harness, model].filter(
    (part): part is string => typeof part === "string" && part.trim().length > 0
  )
  const promptSnippet = prompt?.replace(/\s+/g, " ").trim()
  const elapsedMs = useTaskElapsed(isRunning, startedAtMs, durationMs)

  const row = (
    <div className="flex w-full min-w-0 items-start gap-2.5">
      <span className="flex h-[18px] w-3.5 shrink-0 items-center justify-center">
        <SubagentStatusIndicator status={status} />
      </span>

      <span className="flex min-w-0 flex-1 flex-col">
        <span className="flex h-[18px] min-w-0 items-baseline gap-1.5">
          <span className="min-w-0 truncate text-[13px] leading-[18px] font-medium text-foreground">
            {title}
          </span>
          {cloud && (
            <span
              data-slot="subagent-cloud-icon"
              title={cloudLabel}
              aria-label={cloudLabel}
              className="inline-flex shrink-0 items-center self-center text-muted-foreground-3"
            >
              <Cloud aria-hidden="true" className="size-3" />
            </span>
          )}
          {meta.length > 0 && (
            <span className="shrink-0 text-[12px] leading-[18px] text-muted-foreground-3">
              {meta.join(" · ")}
            </span>
          )}
          {metaTrailing && (
            <span className="inline-flex shrink-0 items-center gap-1 leading-[18px]">
              {meta.length > 0 && (
                <span aria-hidden="true" className="text-[12px] text-muted-foreground-3">
                  ·
                </span>
              )}
              {metaTrailing}
            </span>
          )}
        </span>

        <span className="flex h-[18px] min-w-0 items-center gap-1.5">
          {isRunning ? (
            <TextRoll
              text={activityText}
              shimmer
              shimmerTone="tertiary"
              minHoldMs={1200}
              fadeRight={false}
              className="h-[18px] min-w-0 text-[12.5px] leading-[18px]"
            />
          ) : (
            <span
              title={promptSnippet || undefined}
              className={cn(
                "flex min-w-0 items-baseline gap-1.5 truncate text-[12.5px] leading-[18px]",
                status === "error" ? "text-destructive" : "text-muted-foreground-2"
              )}
            >
              <span className="shrink-0">{activityText}</span>
              {status !== "error" && !interrupted && promptSnippet && (
                <span className="min-w-0 truncate text-muted-foreground-3">
                  · {promptSnippet}
                </span>
              )}
            </span>
          )}
          {isRunning && idleLabel && (
            <span className="shrink-0 text-[12px] leading-[18px] text-muted-foreground-3 tabular-nums">
              · {idleLabel}
            </span>
          )}
        </span>
      </span>

      <span className="flex h-[18px] shrink-0 items-center gap-1.5 text-[12px] text-muted-foreground-3 tabular-nums">
        <SubagentStatsInline
          stats={stats}
          trailingSeparator={elapsedMs !== undefined}
          className="hidden @[440px]/subagent-card:inline-flex"
        />
        {/* Start-aligned: the fixed slot's spare width goes after the time, not between it and "·" */}
        {elapsedMs !== undefined && <DurationRoll ms={elapsedMs} align="start" />}
        {action}
        {onClick && (
          <ChevronRight
            aria-hidden="true"
            className="size-3.5 opacity-0 transition-opacity group-hover/subagent:opacity-100 group-focus-visible/subagent:opacity-100"
          />
        )}
      </span>
    </div>
  )

  // Rounded card on a whisper-light surface. No negative outdent: the collapsible
  // wrapper is overflow-hidden and would clip the left edge + radius.
  const sharedClassName = cn(
    "@container/subagent-card group/subagent flex w-full flex-col rounded-[10px] border-[0.5px] border-border-1/85 bg-secondary/[0.18] px-3.5 py-2.5 text-left outline-none transition-[background-color,border-color] duration-150",
    onClick &&
      "cursor-pointer hover:border-border-2 hover:bg-secondary/40 focus-visible:border-border-2 focus-visible:bg-secondary/40",
    selected && "border-border-2 bg-secondary/50",
    className
  )

  const nested = children ? (
    <div
      data-slot="subagent-children"
      className="mt-2 -mb-1 flex flex-col border-t-[0.5px] border-border-1 pt-1 pl-5"
    >
      {children}
    </div>
  ) : null

  if (onClick) {
    // A div with button semantics so the card can hold its own action and
    // nested child rows (buttons can't nest).
    return (
      <div
        role="button"
        tabIndex={0}
        data-slot="subagent-task-card"
        data-status={status}
        data-selected={selected || undefined}
        onClick={(event) => {
          const target = event.target as HTMLElement
          if (target !== event.currentTarget && target.closest("button, a")) return
          onClick()
        }}
        onKeyDown={(event) => {
          if (event.target !== event.currentTarget) return
          if (event.key === "Enter" || event.key === " ") {
            event.preventDefault()
            onClick()
          }
        }}
        className={sharedClassName}
      >
        {row}
        {nested}
      </div>
    )
  }

  return (
    <div
      data-slot="subagent-task-card"
      data-status={status}
      className={sharedClassName}
    >
      {row}
      {nested}
    </div>
  )
}

function hasAnyStat(stats: SubagentTaskStats): boolean {
  return Boolean(
    (stats.tokens && stats.tokens > 0) ||
      (stats.children && stats.children > 0)
  )
}
