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

export interface WorkGroupLatchState {
  summary: WorkGroupAggregateSummary | undefined
  activity: WorkGroupActivity | undefined
}

/**
 * Pure monotonic row latch for an active collapsed WorkGroup:
 * - Once a settled summary appears during an active turn, it stays latched so the
 *   20px summary row never flickers out and back in mid-turn.
 * - Once a live activity appears while active & collapsed, brief `undefined` gaps
 *   keep displaying the previous activity instead of collapsing/re-expanding the row.
 * - Resets cleanly when the turn finishes (`!isActive`).
 */
export function stepWorkGroupLatch(
  prev: WorkGroupLatchState,
  input: {
    isActive: boolean
    showCollapsedBody: boolean
    showLiveActivity: boolean
    aggregateSummary: WorkGroupAggregateSummary | undefined
    resolvedActivity: WorkGroupActivity | undefined
  }
): {
  next: WorkGroupLatchState
  displaySummary: WorkGroupAggregateSummary | undefined
  displayActivity: WorkGroupActivity | undefined
  showSummaryLine: boolean
  showLiveLine: boolean
} {
  if (!input.isActive) {
    return {
      next: { summary: undefined, activity: undefined },
      displaySummary: undefined,
      displayActivity: undefined,
      showSummaryLine: false,
      showLiveLine: false,
    }
  }

  const hasAggregateSummary = Boolean(
    input.aggregateSummary && input.aggregateSummary.detailParts.length > 0
  )
  const nextSummary = hasAggregateSummary
    ? input.aggregateSummary
    : prev.summary
  const nextActivity =
    input.resolvedActivity !== undefined
      ? input.resolvedActivity
      : prev.activity

  const displaySummary = input.showCollapsedBody ? nextSummary : undefined
  const displayActivity = input.showCollapsedBody ? nextActivity : undefined

  return {
    next: { summary: nextSummary, activity: nextActivity },
    displaySummary,
    displayActivity,
    showSummaryLine: input.showCollapsedBody && displaySummary !== undefined,
    showLiveLine:
      input.showCollapsedBody &&
      input.showLiveActivity &&
      displayActivity !== undefined,
  }
}

/**
 * The live header verb and the default thinking verb share one column width, so the live line's
 * "for 11s" starts exactly under the header's "for 38s" instead of a hair to the right ("Working"
 * and "Thinking" differ by about 2px, which reads as crooked). Longer rotating verbs simply run
 * past the column; the header never moves when they change.
 */
export const WORK_VERB_COLUMN = ["Working", "Thinking"] as const

export interface WorkGroupLiveActivityRowProps {
  activity: WorkGroupActivity
  thinkingLabel: string
  showPhaseSeconds: boolean
  phaseElapsedMs: number
}

/**
 * Single live-activity row inside a collapsed WorkGroup. Keeps ONE `<TextRoll>`
 * mounted at child index 0 across all activity kinds (`thinking`, `tool`,
 * `waiting`, `planning`) so transitions roll smoothly instead of remounting.
 */
export function WorkGroupLiveActivityRow({
  activity,
  thinkingLabel,
  showPhaseSeconds,
  phaseElapsedMs,
}: WorkGroupLiveActivityRowProps): React.JSX.Element {
  const isThinking = activity.kind === "thinking"
  const liveText = isThinking
    ? thinkingLabel
    : activity.label.trim() || "Working"

  return (
    <div
      data-slot="work-group-live-activity"
      data-activity-kind={activity.kind}
      className="flex h-5 shrink-0 min-w-0 items-center overflow-hidden text-[13px] leading-5"
    >
      <TextRoll
        text={liveText}
        shimmer
        shimmerTone="secondary"
        minHoldMs={1200}
        fadeRight={!isThinking}
        minWidthText={isThinking ? WORK_VERB_COLUMN : undefined}
        className={
          isThinking
            ? cn(
                showPhaseSeconds ? "max-w-[70%]" : "max-w-full",
                "min-w-0 shrink-0 font-medium"
              )
            : "min-w-0 flex-1"
        }
      />
      <span
        data-slot="work-group-phase-duration"
        data-visible={showPhaseSeconds ? "true" : "false"}
        aria-hidden={!showPhaseSeconds || undefined}
        className={cn(
          "inline-flex shrink-0 items-baseline overflow-hidden whitespace-pre text-muted-foreground-3 tabular-nums transition-opacity duration-150",
          showPhaseSeconds
            ? "ml-1 opacity-100"
            : "pointer-events-none w-0 opacity-0"
        )}
      >
        {showPhaseSeconds && (
          <>
            <span>{"for "}</span>
            <DurationRoll ms={phaseElapsedMs} />
          </>
        )}
      </span>
    </div>
  )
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

  const showCollapsedBody = isActive && (!open || !hasExpandableSteps)

  // Monotonic per-active-turn latch for collapsed summary & live rows:
  // Once shown while active, neither row collapses back out during mid-turn gaps,
  // avoiding repeated 20px ResizeObserver callbacks inside the virtualized list.
  const latchRef = React.useRef<WorkGroupLatchState>({
    summary: undefined,
    activity: undefined,
  })
  const latched = stepWorkGroupLatch(latchRef.current, {
    isActive,
    showCollapsedBody,
    showLiveActivity,
    aggregateSummary,
    resolvedActivity,
  })
  latchRef.current = latched.next

  const {
    displaySummary,
    displayActivity,
    showSummaryLine,
    showLiveLine,
  } = latched

  // Local fallback start for the current phase when the caller has no timestamp.
  // Stored in a ref updated synchronously on read — never calls setState during render.
  // Keyed on `displayActivity` (post-latch) so brief undefined gaps never reset the phase clock.
  const activitySignature = displayActivity
    ? `${displayActivity.kind}:${displayActivity.kind === "thinking" ? "" : displayActivity.label}`
    : ""
  const phaseFallbackRef = React.useRef<{
    signature: string
    startedAtMs: number
  }>({ signature: activitySignature, startedAtMs: Date.now() })
  if (phaseFallbackRef.current.signature !== activitySignature) {
    phaseFallbackRef.current = {
      signature: activitySignature,
      startedAtMs: Date.now(),
    }
  }

  const phaseStartMs =
    displayActivity?.startedAtMs ?? phaseFallbackRef.current.startedAtMs
  const phaseElapsedMs = Math.max(0, nowMs - phaseStartMs)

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
            "flex h-6 w-fit max-w-full items-center gap-1.5 rounded-sm text-left text-[13px] leading-[18px] outline-none select-none focus-visible:text-foreground",
            hasExpandableSteps ? "cursor-pointer" : "cursor-default"
          )}
        >
          <span
            data-slot="work-group-header"
            className="inline-flex h-[22px] min-w-0 items-baseline gap-1 overflow-hidden truncate py-0.5 leading-[18px]"
          >
            {isActive ? (
              <span
                data-slot="work-group-verb"
                className="inline-grid shrink-0 items-baseline font-medium"
              >
                {WORK_VERB_COLUMN.map((word) => (
                  <span
                    key={word}
                    aria-hidden="true"
                    className="invisible col-start-1 row-start-1 whitespace-nowrap"
                  >
                    {word}
                  </span>
                ))}
                <TextShimmer
                  tone="secondary"
                  active={!showLiveLine}
                  className="col-start-1 row-start-1"
                >
                  Working
                </TextShimmer>
              </span>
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

      {(showSummaryLine || showLiveLine) && (
        <div
          data-slot="work-group-collapsed-body"
          style={{ contain: "layout style" }}
          className="flex flex-col overflow-hidden"
        >
          {showSummaryLine && displaySummary && (
            <div
              data-slot="work-group-summary"
              className="flex h-5 shrink-0 min-w-0 items-baseline gap-1 overflow-hidden text-[13px] leading-5 text-muted-foreground-2"
            >
              <span className="shrink-0">{displaySummary.action}</span>
              <StepDetailPartsInline parts={displaySummary.detailParts} />
              {lineStats && (
                <WorkGroupLineStatsInline stats={lineStats} className="ml-1" />
              )}
            </div>
          )}

          {showLiveLine && displayActivity && (
            <WorkGroupLiveActivityRow
              activity={displayActivity}
              thinkingLabel={thinkingLabel}
              showPhaseSeconds={showPhaseSeconds}
              phaseElapsedMs={phaseElapsedMs}
            />
          )}
        </div>
      )}
    </div>
  )
}
