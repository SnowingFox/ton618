"use client"

import * as React from "react"
import { Cable } from "lucide-react"
import { cn } from "../../lib/utils"
import { CollapsibleStep } from "./collapsible-step"
import { NumberRoll } from "./number-roll"
import type {
  StepDetailPart,
  ToolGroupProjection,
  TranscriptStep,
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
  /** True while the parent turn is still running; prevents inter-tool flicker. */
  turnActive?: boolean
  /** Render each nested step inside the expanded panel (and live preview if `renderPreviewItem` is omitted). */
  renderStep?: (step: T, index: number) => React.ReactNode
  /** Optional compact renderer for the collapsed streaming live preview. */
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
 * Collapsible `StepGroupSummary`:
 * - Throttles header summary updates by 200ms (`useThrottledValue`).
 * - Renders structured `detailParts` with a subtle inline MCP icon before `N tools`.
 * - While collapsed & streaming, renders a `144px` max-height auto-scrolling live
 *   preview with a top fade mask.
 * - When expanded, renders all nested exploration/command steps as crisp 13px borderless lines.
 */
export function StepGroupSummary<T extends TranscriptStep = TranscriptStep>({
  group,
  turnActive,
  renderStep,
  renderPreviewItem,
  defaultOpen = false,
  throttleMs = 200,
  className,
}: StepGroupSummaryProps<T>): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultOpen)
  const previewRef = React.useRef<HTMLDivElement>(null)
  const parentLive = turnActive ?? group.isStreaming

  // Hysteresis for the live preview: keep it open across brief inter-tool gaps
  // (~1.4s) while the turn is active so it doesn't flash in and out between commands.
  const [previewLatched, setPreviewLatched] = React.useState(group.isStreaming)
  React.useEffect(() => {
    if (group.isStreaming) {
      setPreviewLatched(true)
      return
    }
    if (!parentLive || open) {
      setPreviewLatched(false)
      return
    }
    const timer = window.setTimeout(() => setPreviewLatched(false), 1400)
    return () => window.clearTimeout(timer)
  }, [group.isStreaming, parentLive, open])

  const previewOpen = !open && previewLatched && group.items.length > 0
  // Keep preview children mounted briefly while collapsing so the 200ms grid height
  // transition animates smoothly instead of snapping empty.
  const [previewMounted, setPreviewMounted] = React.useState(previewOpen)
  React.useEffect(() => {
    if (previewOpen) {
      setPreviewMounted(true)
      return
    }
    if (!previewMounted) return
    const timer = window.setTimeout(() => setPreviewMounted(false), 220)
    return () => window.clearTimeout(timer)
  }, [previewOpen, previewMounted])

  const summaryToken = React.useMemo(
    () => ({
      action: group.action,
      detailParts: group.detailParts,
      label: group.label,
    }),
    [group.action, group.detailParts, group.label]
  )
  const throttled = useThrottledValue(summaryToken, throttleMs)

  const [previewOverflowing, setPreviewOverflowing] = React.useState(false)

  // Keep the live streaming preview pinned to the latest step, and only fade the
  // top edge once rows actually scroll out of the 144px window (otherwise the
  // first row would look clipped under the header).
  React.useLayoutEffect(() => {
    const el = previewRef.current
    if (!previewOpen || !el) return
    el.scrollTop = el.scrollHeight
    setPreviewOverflowing(el.scrollHeight - el.clientHeight > 2)
  }, [previewOpen, group.items])

  const renderItem = (step: T, index: number) =>
    renderStep ? renderStep(step, index) : <DefaultStepRow step={step} />

  const renderPreview = (step: T, index: number) =>
    renderPreviewItem
      ? renderPreviewItem(step, index)
      : renderStep
        ? renderStep(step, index)
        : <DefaultStepRow step={step} />

  const hasDetailParts = throttled.detailParts.length > 0

  return (
    <div data-slot="step-group-summary" className={cn("flex flex-col", className)}>
      <CollapsibleStep
        action={hasDetailParts ? throttled.action : throttled.label}
        details={
          hasDetailParts ? (
            <StepDetailPartsInline parts={throttled.detailParts} />
          ) : undefined
        }
        loading={group.isStreaming}
        shimmerDetails={false}
        tone="secondary"
        open={open}
        onOpenChange={setOpen}
      >
        <div className="flex flex-col gap-0.5 border-l border-border-1/75 pl-3">
          {group.items.map((step, index) => (
            <React.Fragment key={step.id}>{renderItem(step, index)}</React.Fragment>
          ))}
        </div>
      </CollapsibleStep>

      {!open && group.items.length > 0 && (
        <div
          className="glass-preview-collapse"
          data-open={previewOpen ? "true" : "false"}
          aria-hidden={!previewOpen}
        >
          <div
            ref={previewRef}
            data-slot="step-group-live-preview"
            data-overflowing={previewOverflowing || undefined}
            className={cn(
              "no-scrollbar flex max-h-[144px] flex-col gap-0.5 overflow-y-auto border-l border-border-1/75 pl-3",
              previewOpen && "mt-1",
              previewOverflowing && "glass-step-preview-mask"
            )}
          >
            {previewMounted &&
              group.items.map((step, index) => (
                <div key={step.id} className="sd-block-in">
                  {renderPreview(step, index)}
                </div>
              ))}
          </div>
        </div>
      )}
    </div>
  )
}
