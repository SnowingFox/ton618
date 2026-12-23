"use client"

import * as React from "react"
import { MOTION_SIZE_MS } from "../../lib/motion"
import { Cable } from "lucide-react"
import { cn } from "../../lib/utils"
import { useKeysAtMount } from "../../lib/use-presence"
import { CollapsibleStep } from "./collapsible-step"
import { NumberRoll } from "./number-roll"
import {
  isBareStepRun,
  resolveGroupHeader,
  shouldShowGroupPreview,
  type StepDetailPart,
  type ToolGroupProjection,
  type TranscriptStep,
} from "./step-grouping"

/**
 * Leading+trailing throttle hook (default 200ms) so fast tool bursts don't
 * cause jarring header label jitter while streaming.
 */
export function useThrottledValue<T>(value: T, intervalMs: number = 200): T {
  const [throttled, setThrottled] = React.useState<T>(value)
  const lastUpdatedRef = React.useRef<number>(Date.now())

  React.useEffect(() => {
    const now = Date.now()
    const elapsed = now - lastUpdatedRef.current
    if (elapsed >= intervalMs) {
      lastUpdatedRef.current = now
      setThrottled(value)
      return
    }

    const timer = window.setTimeout(() => {
      lastUpdatedRef.current = Date.now()
      setThrottled(value)
    }, intervalMs - elapsed)

    return () => window.clearTimeout(timer)
  }, [value, intervalMs])

  return throttled
}

export interface StepGroupSummaryProps<T extends TranscriptStep = TranscriptStep> {
  group: ToolGroupProjection<T>
  /**
   * True while this group is the newest work of a live turn: its step rows stay
   * listed between steps and the header keeps the present tense. Defaults to
   * `group.isStreaming`.
   */
  live?: boolean
  /** Render each step row (in the live list and in the expanded panel). */
  renderStep?: (step: T, index: number) => React.ReactNode
  /** Optional compact renderer for the rows of the collapsed live list. */
  renderPreviewItem?: (step: T, index: number) => React.ReactNode
  defaultOpen?: boolean
  throttleMs?: number
  className?: string
}

function DefaultStepRow({ step }: { step: TranscriptStep }): React.JSX.Element {
  const label =
    step.kind === "thinking"
      ? "Thought"
      : step.toolName ?? "Tool"
  const detail = step.title ?? (step.content ? step.content.slice(0, 90) : undefined)
  const isRunning = step.status === "running" || step.status === "pending"

  return (
    <CollapsibleStep
      action={label}
      details={detail}
      loading={isRunning}
      tone="tertiary"
      collapsible={false}
    />
  )
}

function getStableDetailPartKey(part: StepDetailPart, index: number): string {
  if (part.kind === "mcpTools") return "mcpTools"
  if (part.kind === "commands") return "commands"
  if (part.kind === "file") return "file"
  const suffix = part.unitSuffix?.trim().toLowerCase() ?? ""
  if (suffix.startsWith("dir")) return "directories"
  if (suffix.startsWith("search") || suffix.startsWith("quer")) return "searches"
  if (suffix.startsWith("page")) return "web"
  if (suffix.startsWith("subagent")) return "subagents"
  if (suffix.startsWith("file") && part.unitPrefix) return "edits"
  return `${part.kind}-${index}`
}

function renderDetailPartBody(part: StepDetailPart): React.ReactNode {
  if (part.count !== undefined) {
    return (
      <span className="inline-flex items-baseline whitespace-pre">
        {part.unitPrefix ? <span>{part.unitPrefix}</span> : null}
        <NumberRoll value={part.count} className="font-sans font-normal" />
        {part.unitSuffix ? <span>{part.unitSuffix}</span> : null}
      </span>
    )
  }
  return <span>{part.text}</span>
}

export function StepDetailPartsInline({
  parts,
  className,
}: {
  parts: readonly StepDetailPart[]
  className?: string
}): React.JSX.Element | null {
  if (parts.length === 0) return null
  return (
    <span
      className={cn(
        "inline-flex min-w-0 items-baseline gap-0 truncate",
        className
      )}
    >
      {parts.map((part, index) => (
        <React.Fragment key={getStableDetailPartKey(part, index)}>
          {index > 0 && <span className="whitespace-pre">, </span>}
          {part.kind === "mcpTools" ? (
            <span className="inline-flex items-baseline gap-1">
              <Cable
                aria-hidden="true"
                className="inline-block size-3 shrink-0 translate-y-[1px] text-muted-foreground-3"
              />
              {renderDetailPartBody(part)}
            </span>
          ) : (
            renderDetailPartBody(part)
          )}
        </React.Fragment>
      ))}
    </span>
  )
}

/**
 * One step group in a transcript, kept as a single element with a single list of
 * step rows for its whole life, so rows on screen never remount or jump:
 * - A thinking-only run or a lone shell command shows just its rows, with no
 *   header (`isBareStepRun`). When a tool joins, the header opens above the same
 *   rows (height + fade) and the rows indent under it.
 * - Collapsed while live, the header ("Exploring 2 files, running 3 commands",
 *   200ms throttle, rolling counts, present tense for as long as the group is the
 *   newest work) sits above the step rows. A running step shows once, as its own
 *   row ("Running git show …"), and settles in place to "Ran …". The rows stay
 *   listed between steps and fold away (height + fade) once newer work follows or
 *   the turn ends.
 * - Expanded, the full list shows in the collapsible panel.
 */
export function StepGroupSummary<T extends TranscriptStep = TranscriptStep>({
  group,
  live: liveProp,
  renderStep,
  renderPreviewItem,
  defaultOpen = false,
  throttleMs = 200,
  className,
}: StepGroupSummaryProps<T>): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen)
  const listRef = React.useRef<HTMLDivElement>(null)
  const live = liveProp ?? group.isStreaming
  const bare = isBareStepRun(group)
  const expanded = open && !bare

  const previewOpen = shouldShowGroupPreview({
    isStreaming: group.isStreaming,
    live,
    expanded,
    itemCount: group.items.length,
  })
  const listOpen = !expanded && (bare || previewOpen)
  // Keep the rows mounted while the list folds away so the 200ms height
  // transition animates instead of snapping empty.
  const [listMounted, setListMounted] = React.useState(listOpen)
  React.useEffect(() => {
    if (listOpen) {
      setListMounted(true)
      return
    }
    if (!listMounted) return
    const timer = window.setTimeout(() => setListMounted(false), MOTION_SIZE_MS + 40)
    return () => window.clearTimeout(timer)
  }, [listOpen, listMounted])

  // The expanded panel's rows mount on open and stay through the close transition.
  const [panelRowsMounted, setPanelRowsMounted] = React.useState(expanded)
  if (expanded && !panelRowsMounted) setPanelRowsMounted(true)
  React.useEffect(() => {
    if (expanded || !panelRowsMounted) return
    const timer = window.setTimeout(() => setPanelRowsMounted(false), MOTION_SIZE_MS + 40)
    return () => window.clearTimeout(timer)
  }, [expanded, panelRowsMounted])

  // A bare run's (hidden) header already counts, so it opens on "Running 2 commands"
  // rather than flashing the lone command's name first.
  const header = resolveGroupHeader(group, { live, previewShowing: listOpen })
  // Re-key only when the label changes (it covers every visible part of the header)
  const headerLabel = header.label
  const headerRef = React.useRef(header)
  if (headerRef.current.label !== headerLabel) headerRef.current = header
  const throttled = useThrottledValue(headerRef.current, throttleMs)

  const [listOverflowing, setListOverflowing] = React.useState(false)
  // Follow the newest step only while the reader is at the bottom; scrolling up
  // to read an earlier row (or an expanded command) stops the auto-pin.
  const stickToBottomRef = React.useRef(true)
  const handleListScroll = React.useCallback(() => {
    const el = listRef.current
    if (!el) return
    stickToBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 8
  }, [])

  // Keep the live list pinned to the newest step, and only fade the top edge once
  // rows actually scroll out of the 144px window (otherwise the first row would
  // look clipped under the header).
  React.useLayoutEffect(() => {
    const el = listRef.current
    if (!listOpen || bare || !el) {
      setListOverflowing(false)
      stickToBottomRef.current = true
      return
    }
    if (stickToBottomRef.current) el.scrollTop = el.scrollHeight
    setListOverflowing(el.scrollHeight - el.clientHeight > 2)
  }, [listOpen, bare, group.items])

  // Rows added while the list is open slide in; rows there on first paint don't.
  const keysAtMount = useKeysAtMount(group.items.map((step) => step.id))

  const renderItem = (step: T, index: number) =>
    renderStep ? renderStep(step, index) : <DefaultStepRow step={step} />

  const renderListItem = (step: T, index: number) =>
    renderPreviewItem
      ? renderPreviewItem(step, index)
      : renderStep
        ? renderStep(step, index)
        : <DefaultStepRow step={step} />

  const hasDetailParts = throttled.detailParts.length > 0

  return (
    <div
      data-slot="step-group-summary"
      data-bare={bare || undefined}
      className={cn("flex flex-col", className)}
    >
      <div
        className="glass-preview-collapse"
        data-open={bare ? "false" : "true"}
        aria-hidden={bare || undefined}
        inert={bare || undefined}
      >
        <div>
          <CollapsibleStep
            action={hasDetailParts ? throttled.action : throttled.label}
            details={
              hasDetailParts ? (
                <StepDetailPartsInline
                  parts={throttled.detailParts}
                  className="text-muted-foreground-3"
                />
              ) : undefined
            }
            loading={group.isStreaming || live}
            shimmerDetails={false}
            tone="tertiary"
            open={expanded}
            onOpenChange={setOpen}
          >
            {/* The rows are only built while the panel can show (opening, open or closing):
                a closed panel renders nothing, but the element tree for every row of every
                group was still built on each render of the turn (TON-147). */}
            {panelRowsMounted ? (
              <div className="flex flex-col gap-0.5 border-l border-border-1/75 pl-3">
                {group.items.map((step, index) => (
                  <React.Fragment key={step.id}>{renderItem(step, index)}</React.Fragment>
                ))}
              </div>
            ) : (
              <span hidden />
            )}
          </CollapsibleStep>
        </div>
      </div>

      {!expanded && group.items.length > 0 && (
        <div
          className="glass-preview-collapse"
          data-open={listOpen ? "true" : "false"}
          aria-hidden={!listOpen}
        >
          {/* The collapse clips this wrapper; the list inside owns the scroll
              (`.glass-preview-collapse > *` forces overflow: hidden on its child). */}
          <div>
            <div
              ref={listRef}
              data-slot="step-group-live-preview"
              data-overflowing={listOverflowing || undefined}
              onScroll={bare ? undefined : handleListScroll}
              className={cn(
                "no-scrollbar flex flex-col gap-0.5 overscroll-contain transition-[padding,margin,border-width] duration-200 ease-[var(--motion-ease-quint)] motion-reduce:transition-none",
                bare
                  ? "border-l-0 pl-0"
                  : "max-h-[144px] overflow-y-auto border-l border-border-1/75 pl-3 has-[[data-open]]:max-h-none has-[[data-open]]:overflow-visible has-[[data-open]]:[mask-image:none] has-[[data-open]]:[-webkit-mask-image:none]",
                !bare && listOpen && "mt-1",
                listOverflowing && "glass-step-preview-mask"
              )}
            >
              {listMounted &&
                group.items.map((step, index) => (
                  <div
                    key={step.id}
                    className={cn(!keysAtMount.has(step.id) && "sd-block-in")}
                  >
                    {renderListItem(step, index)}
                  </div>
                ))}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
