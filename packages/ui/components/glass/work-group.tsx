"use client"

import * as React from "react"
import { Collapsible as CollapsiblePrimitive } from "@base-ui/react/collapsible"
import { ChevronRight } from "lucide-react"

import {
  formatDuration,
  splitDuration,
  type DurationPart,
} from "../../lib/duration"
import { cn } from "../../lib/utils"
import { NumberRoll } from "./number-roll"
import { THINKING_VERBS, pickSpinnerVerb } from "./spinner-verbs"
import type { StepDetailPart } from "./step-grouping"
import { StepDetailPartsInline } from "./step-group-summary"
import { TextRoll } from "./text-roll"
import { TextShimmer } from "./text-shimmer"

export type DurationSegment = DurationPart

/** Duration split into per-unit segments (delegates to the shared `splitDuration`). */
export function splitWorkDuration(ms: number): DurationSegment[] {
  return splitDuration(ms)
}

/** Compact duration ("59s", "1m 0s", "1h 0m"); delegates to the shared `formatDuration`. */
export function formatWorkDuration(ms: number): string {
  return formatDuration(ms)
}

export interface DurationRollProps {
  /** Duration in milliseconds. */
  ms: number
  /**
   * Reserve a fixed-width slot (per segment count) so ticking digits never
   * shift neighbours. `end` right-aligns (cards, rows); `start` left-aligns
   * (inline sentences). Default: `start`.
   */
  align?: "start" | "end"
  className?: string
}

/**
 * Per-digit rolling odometer for `formatWorkDuration`-formatted durations
 * (`28s`, `1m 3s`, `1h 5m`). Each numeric unit rolls independently so a
 * ticking seconds digit never disturbs the minutes segment or unit suffix.
 */
export function DurationRoll({
  ms,
  align = "start",
  className,
}: DurationRollProps): React.JSX.Element {
  const segments = splitWorkDuration(ms)
  // An invisible copy in the same font sizes the slot. Ticking units (and plain
  // seconds) reserve two digits so "9s"→"10s" never nudges the row; the leading
  // unit keeps its real digit count, so "6m 10s" leaves no gap after it.
  const sizer = segments
    .map((seg, index) => {
      const digits =
        index === 0 && seg.unit !== "s" ? String(seg.value).length : 2
      return `${"0".repeat(Math.max(1, digits))}${seg.unit}`
    })
    .join(" ")
  return (
    <span
      data-slot="duration-roll"
      // Baseline-align the sizer and the digits so the timer sits on the text line
      // ("for 10s") whatever the surrounding line height
      className={cn("inline-grid items-baseline font-sans tabular-nums", className)}
    >
      <span
        aria-hidden="true"
        className="invisible col-start-1 row-start-1 whitespace-pre"
      >
        {sizer}
      </span>
      <span
        className={cn(
          "col-start-1 row-start-1 inline-flex items-baseline whitespace-pre",
          align === "end" ? "justify-end" : "justify-start"
        )}
      >
        {segments.map((seg, index) => (
          <React.Fragment key={seg.unit}>
            {index > 0 && <span>{" "}</span>}
            <NumberRoll
              value={seg.value}
              suffix={seg.unit}
              className="font-sans"
            />
          </React.Fragment>
        ))}
      </span>
    </span>
  )
}

export function formatCompactTokens(tokens: number): string {
  if (!Number.isFinite(tokens) || tokens <= 0) return "0"
  if (tokens >= 1_000_000) return `${(tokens / 1_000_000).toFixed(1)}M`
  if (tokens >= 1_000) return `${(tokens / 1_000).toFixed(1)}k`
  return String(Math.round(tokens))
}

/**
 * Pick the token count shown in the WorkGroup header. Real usage always wins;
 * while the turn is live and the harness has not reported usage yet, fall back
 * to the streamed-length estimate. Never returns a non-positive count, so the
 * header never reads "0 tokens".
 */
export function resolveWorkGroupTokens(
  outputTokens: number | undefined,
  estimatedTokens: number | undefined,
  isActive: boolean
): number | undefined {
  if (outputTokens !== undefined && Number.isFinite(outputTokens) && outputTokens > 0) {
    return Math.round(outputTokens)
  }
  if (
    isActive &&
    estimatedTokens !== undefined &&
    Number.isFinite(estimatedTokens) &&
    estimatedTokens >= 1
  ) {
    return Math.round(estimatedTokens)
  }
  return undefined
}

/**
 * Whether the live line may show its own phase seconds ("Thinking for 12s")
 * without repeating the header's "Working for …" duration. The phase must have
 * started at least 2s after the turn so both numbers visibly differ.
 */
export function shouldShowPhaseSeconds(
  turnElapsedMs: number,
  phaseElapsedMs: number
): boolean {
  if (!Number.isFinite(turnElapsedMs) || !Number.isFinite(phaseElapsedMs)) return false
  if (phaseElapsedMs < 1000) return false
  return turnElapsedMs - phaseElapsedMs >= 2000
}

export interface WorkGroupLineStats {
  additions: number
  deletions: number
}

const formatLineCount = (value: number): string =>
  Math.max(0, Math.round(value)).toLocaleString("en-US")

/** Compact inline line stats (`+1,204 −87`): muted green/red, rolling digits, tabular. */
export function WorkGroupLineStatsInline({
  stats,
  className,
}: {
  stats: WorkGroupLineStats
  className?: string
}): React.JSX.Element | null {
  if (stats.additions <= 0 && stats.deletions <= 0) return null
  // Reserve a digit slot per character so a growing count doesn't shove text
  const width = (value: number) => `${formatLineCount(value).length + 1}ch`
  return (
    <span
      data-slot="work-group-line-stats"
      className={cn("inline-flex shrink-0 items-baseline gap-1.5 tabular-nums", className)}
    >
      <span className="text-diff-add/80" style={{ minWidth: width(stats.additions) }}>
        <NumberRoll value={stats.additions} prefix="+" format={formatLineCount} />
      </span>
      <span className="text-diff-del/80" style={{ minWidth: width(stats.deletions) }}>
        <NumberRoll value={stats.deletions} prefix="−" format={formatLineCount} />
      </span>
    </span>
  )
}

export interface WorkGroupAggregateSummary {
  action: string
  detailParts: StepDetailPart[]
}

export interface WorkGroupActivity {
  kind: "thinking" | "tool" | "waiting" | "planning"
  /** For `thinking`, an explicit title; empty string falls back to rotating verbs. */
  label: string
  startedAtMs?: number
}

export interface WorkGroupProps {
  isActive: boolean
  startedAtMs?: number
  durationMs?: number
  /** Real output tokens reported by the harness (turn usage). */
  outputTokens?: number
  /** Live estimate from streamed content, used only until real usage arrives. */
  estimatedTokens?: number
  hasFinalAnswer: boolean
  stepCount: number
  /** Back-compat: free-text live status (converted into a calm live line). */
  liveStatusText?: string
  /** Aggregate single-line summary ("Explored 2 files, ran 6 commands"). */
  aggregateSummary?: WorkGroupAggregateSummary
  /** Lines added/removed by this turn's edits (live while running). */
  lineStats?: WorkGroupLineStats
  /** The ONE live line beneath the summary while active. */
  currentActivity?: WorkGroupActivity
  /** Seed for the rotating thinking verb (usually the turn id). */
  verbSeed?: string
  /** Show the live activity row while active. Default: true. */
  showLiveActivity?: boolean
  defaultOpen?: boolean
  children: React.ReactNode
  /** Deprecated and ignored: the collapsed state never renders a stack of rows. */
  previewChildren?: React.ReactNode
  className?: string
}

/**
 * Collapsible turn activity container (`WorkGroup`):
 * - Header: `Working for 42s · ↓ 12.3k tokens` (live) / `Worked for 1m 3s · ↓ 12.3k tokens`.
 *   The only turn-level duration on screen.
 * - Collapsed while active: ONE summary line (`Explored 2 files, ran 6 commands`, rolling
 *   counts) and ONE live line (`Thinking for 12s` with calm rotating verbs, or the
 *   current command). Text changes roll with a minimum hold so nothing flickers.
 * - Expanded: the full step list (children).
 */
export function WorkGroup({
  isActive,
  startedAtMs,
  durationMs,
  outputTokens,
  estimatedTokens,
  hasFinalAnswer,
  stepCount,
  liveStatusText,
  aggregateSummary,
  lineStats,
  currentActivity,
  verbSeed = "",
  showLiveActivity = true,
  defaultOpen,
  children,
  className,
}: WorkGroupProps): React.JSX.Element {
  const initialOpen =
    defaultOpen !== undefined
      ? defaultOpen
      : !isActive && !hasFinalAnswer && stepCount > 0

  const [open, setOpen] = React.useState<boolean>(initialOpen)
  const userPinnedOpenRef = React.useRef<boolean>(false)
  const prevActiveRef = React.useRef<boolean>(isActive)
  const mountStartRef = React.useRef<number>(startedAtMs ?? Date.now())

  const effectiveStartMs = startedAtMs ?? mountStartRef.current
  const [nowMs, setNowMs] = React.useState<number>(() => Date.now())
  const [measuredDurationMs, setMeasuredDurationMs] = React.useState<
    number | undefined
  >(durationMs)

  const resolvedActivity: WorkGroupActivity | undefined = currentActivity
    ? currentActivity
    : liveStatusText
      ? { kind: "tool", label: liveStatusText }
      : undefined

  // Local fallback start for the current phase when the caller has no timestamp.
  const activitySignature = resolvedActivity
    ? `${resolvedActivity.kind}:${resolvedActivity.kind === "thinking" ? "" : resolvedActivity.label}`
    : ""
  const [phaseFallback, setPhaseFallback] = React.useState<{
    signature: string
    startedAtMs: number
  }>(() => ({ signature: activitySignature, startedAtMs: Date.now() }))
  if (phaseFallback.signature !== activitySignature) {
    setPhaseFallback({ signature: activitySignature, startedAtMs: Date.now() })
  }

  React.useEffect(() => {
    if (durationMs !== undefined) {
      setMeasuredDurationMs(durationMs)
    }
  }, [durationMs])

  // Single 1-second clock while the turn is active
  React.useEffect(() => {
    if (!isActive) return
    const tick = () => setNowMs(Date.now())
    tick()
    const timer = window.setInterval(tick, 1000)
    return () => window.clearInterval(timer)
  }, [isActive])

  // Auto-collapse when transitioning active <-> completed cleanly
  React.useEffect(() => {
    const wasActive = prevActiveRef.current
    prevActiveRef.current = isActive

    if (!wasActive && isActive && !userPinnedOpenRef.current) {
      setOpen(false)
    } else if (wasActive && !isActive) {
      if (durationMs === undefined) {
        setMeasuredDurationMs(Math.max(1000, Date.now() - effectiveStartMs))
      }
      if (hasFinalAnswer && !userPinnedOpenRef.current) {
        setOpen(false)
      }
    }
  }, [isActive, hasFinalAnswer, durationMs, effectiveStartMs])

  const handleOpenChange = React.useCallback((nextOpen: boolean) => {
    userPinnedOpenRef.current = nextOpen
    setOpen(nextOpen)
  }, [])

  const turnElapsedMs = Math.max(0, nowMs - effectiveStartMs)
  const displayDurationMs = isActive
    ? turnElapsedMs
    : (durationMs ?? measuredDurationMs)
  const tokens = resolveWorkGroupTokens(outputTokens, estimatedTokens, isActive)
  const hasExpandableSteps = stepCount > 0

  const hasAggregateSummary = Boolean(
    aggregateSummary && aggregateSummary.detailParts.length > 0
  )

  const phaseStartMs = resolvedActivity?.startedAtMs ?? phaseFallback.startedAtMs
  const phaseElapsedMs = Math.max(0, nowMs - phaseStartMs)

  const showCollapsedBody = isActive && (!open || !hasExpandableSteps)
  const rawLiveOpen =
    showCollapsedBody && showLiveActivity && resolvedActivity !== undefined

  // Latch the live activity line across brief (<1.4s) undefined gaps while active
  // (e.g. a momentary streaming narration block before the next tool call) so the
  // 20px row never pops out and back in, making subagent cards below twitch.
  const [latchedActivity, setLatchedActivity] = React.useState<
    WorkGroupActivity | undefined
  >(resolvedActivity)
  const [liveVisible, setLiveVisible] = React.useState<boolean>(rawLiveOpen)
  React.useEffect(() => {
    if (rawLiveOpen && resolvedActivity) {
      setLatchedActivity(resolvedActivity)
      setLiveVisible(true)
      return
    }
    if (!showCollapsedBody || !showLiveActivity) {
      setLiveVisible(false)
      return
    }
    const timer = window.setTimeout(() => setLiveVisible(false), 1400)
    return () => window.clearTimeout(timer)
  }, [rawLiveOpen, resolvedActivity, showCollapsedBody, showLiveActivity])

  const displayActivity = rawLiveOpen ? resolvedActivity : latchedActivity
  const showLiveLine = liveVisible && displayActivity !== undefined
  const showSummaryLine = showCollapsedBody && hasAggregateSummary

  // Keep summary & live line mounted briefly while collapsing so the 200ms
  // grid-row transition glides smoothly instead of snapping empty.
  const [summaryMounted, setSummaryMounted] = React.useState(showSummaryLine)
  React.useEffect(() => {
    if (showSummaryLine) {
      setSummaryMounted(true)
      return
    }
    if (!summaryMounted) return
    const timer = window.setTimeout(() => setSummaryMounted(false), 220)
    return () => window.clearTimeout(timer)
  }, [showSummaryLine, summaryMounted])

  const [liveMounted, setLiveMounted] = React.useState(showLiveLine)
  React.useEffect(() => {
    if (showLiveLine) {
      setLiveMounted(true)
      return
    }
    if (!liveMounted) return
    const timer = window.setTimeout(() => setLiveMounted(false), 220)
    return () => window.clearTimeout(timer)
  }, [showLiveLine, liveMounted])

  // One calm verb per thinking phase (Claude Code picks once per spinner), so the
  // line never swaps words mid-phase; successive phases rotate through the pool.
  const isFirstPhase = phaseStartMs - effectiveStartMs < 2000
  const thinkingLabel =
    displayActivity?.kind === "thinking"
      ? displayActivity.label.trim() ||
        (isFirstPhase
          ? "Thinking"
          : pickSpinnerVerb(`${verbSeed}:${phaseStartMs}`, THINKING_VERBS))
      : ""
  const showPhaseSeconds =
    displayActivity?.kind === "thinking" &&
    shouldShowPhaseSeconds(turnElapsedMs, phaseElapsedMs)

  return (
    <div data-slot="work-group" className={cn("flex flex-col", className)}>
      <CollapsiblePrimitive.Root
        open={open}
        onOpenChange={handleOpenChange}
        className="group/step flex flex-col"
      >
        <CollapsiblePrimitive.Trigger
          data-slot="work-group-trigger"
          disabled={!hasExpandableSteps}
          className={cn(
            "flex min-h-6 w-fit max-w-full items-center gap-1.5 rounded-sm py-0.5 text-left text-[13px] leading-[18px] outline-none select-none focus-visible:text-foreground",
            hasExpandableSteps ? "cursor-pointer" : "cursor-default"
          )}
        >
          <span
            data-slot="work-group-header"
            className="inline-flex min-w-0 items-baseline gap-1 truncate"
          >
            {isActive ? (
              <TextShimmer
                tone="secondary"
                active={!showLiveLine}
                className="font-medium"
              >
                Working
              </TextShimmer>
            ) : (
              <span className="font-medium text-muted-foreground-2 transition-colors group-hover/step:text-muted-foreground-1">
                Worked
              </span>
            )}
            {displayDurationMs !== undefined && (
              <span
                data-slot="work-group-duration"
                className="inline-flex shrink-0 items-baseline whitespace-pre text-muted-foreground-2 tabular-nums"
              >
                <span>{"for "}</span>
                <DurationRoll ms={displayDurationMs} />
              </span>
            )}
            {tokens !== undefined && (
              <span
                data-slot="work-group-tokens"
                className="inline-flex shrink-0 items-baseline whitespace-pre text-muted-foreground-3 tabular-nums"
              >
                <span aria-hidden="true">{"· ↓ "}</span>
                <NumberRoll
                  value={tokens}
                  format={formatCompactTokens}
                  className="font-sans"
                />
                <span>{" tokens"}</span>
              </span>
            )}
            {!isActive && lineStats && (lineStats.additions > 0 || lineStats.deletions > 0) && (
              <span className="inline-flex shrink-0 items-baseline whitespace-pre text-muted-foreground-3">
                <span aria-hidden="true">{"· "}</span>
                <WorkGroupLineStatsInline stats={lineStats} />
              </span>
            )}
          </span>

          {hasExpandableSteps && (
            <ChevronRight
              aria-hidden="true"
              className="glass-collapsible-chevron size-3.5 shrink-0 text-muted-foreground-2"
            />
          )}
        </CollapsiblePrimitive.Trigger>

        {hasExpandableSteps && (
          <CollapsiblePrimitive.Panel
            data-slot="work-group-panel"
            className="glass-collapsible-panel"
          >
            <div className="flex flex-col gap-1 pt-1 pb-1.5">{children}</div>
          </CollapsiblePrimitive.Panel>
        )}
      </CollapsiblePrimitive.Root>

      {summaryMounted && aggregateSummary && (
        <div
          data-open={showSummaryLine ? "true" : "false"}
          className={cn(
            "grid transition-[grid-template-rows,opacity] duration-200 ease-out",
            showSummaryLine ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0"
          )}
        >
          <div className="min-h-0 overflow-hidden">
            <div
              data-slot="work-group-summary"
              className="flex h-5 min-w-0 items-baseline gap-1 text-[13px] leading-5 text-muted-foreground-2"
            >
              <span className="shrink-0">{aggregateSummary.action}</span>
              <StepDetailPartsInline parts={aggregateSummary.detailParts} />
              {lineStats && <WorkGroupLineStatsInline stats={lineStats} className="ml-1" />}
            </div>
          </div>
        </div>
      )}

      {liveMounted && displayActivity && (
        <div
          data-open={showLiveLine ? "true" : "false"}
          className={cn(
            "grid transition-[grid-template-rows,opacity] duration-200 ease-out",
            showLiveLine ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0"
          )}
        >
          <div className="min-h-0 overflow-hidden">
            <div
              data-slot="work-group-live-activity"
              data-activity-kind={displayActivity.kind}
              className="flex h-5 min-w-0 items-center gap-1 text-[13px] leading-5"
            >
              {displayActivity.kind === "thinking" ? (
                <>
                  <TextRoll
                    text={thinkingLabel}
                    shimmer
                    shimmerTone="secondary"
                    minHoldMs={1200}
                    fadeRight={false}
                    className="max-w-[70%] shrink-0 font-medium"
                  />
                  {showPhaseSeconds && (
                    <span
                      data-slot="work-group-phase-duration"
                      className="inline-flex shrink-0 items-baseline whitespace-pre text-muted-foreground-3 tabular-nums"
                    >
                      <span>{"for "}</span>
                      <DurationRoll ms={phaseElapsedMs} />
                    </span>
                  )}
                </>
              ) : (
                <TextRoll
                  text={displayActivity.label}
                  shimmer
                  shimmerTone="secondary"
                  minHoldMs={1200}
                  className="min-w-0 flex-1"
                />
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
